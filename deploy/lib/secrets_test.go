package lib

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

// secretsRun runs secrets.sh for larkmere-mutual (sign-in and gateway on in its
// profile) with envFile as the .env file's content ("" for no file).
func secretsRun(edit, envFile string) string {
	write := `rm -f "$d/.env"`
	if envFile != "" {
		write = `printf '%s\n' '` + envFile + `' > "$d/.env"`
	}
	return inTree(edit, write+`; export ENV_FILE="$d/.env" PROFILE_DIR=../../profiles
bash ./secrets.sh larkmere-mutual`)
}

const notFound = `Error from server (NotFound): secrets "x" not found`

// applied returns the manifests piped to kubectl apply that name secret.
func applied(r scripttest.Result, secret string) []string {
	var out []string
	for i, l := range r.Log {
		if strings.Contains(l, "apply -f -") && strings.Contains(r.Stdin[i], "name: "+secret+"\n") {
			out = append(out, r.Stdin[i])
		}
	}
	return out
}

// A value in .env is written to the site's Secret name, every run, and never
// appears on a command line.
func TestSecretsUpstreamFromEnv(t *testing.T) {
	r := scripttest.RunFull(t, secretsRun(".", `LARKMERE_MUTUAL_GATEWAY_CLIENT_SECRET="s3cr=t"`), nil, nil)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	m := applied(r, "larkmere-upstream")
	if len(m) != 1 {
		t.Fatalf("want one apply of larkmere-upstream, got %v", r.Log)
	}
	want := base64.StdEncoding.EncodeToString([]byte("s3cr=t"))
	if !strings.Contains(m[0], "clientSecret: "+want) || !strings.Contains(m[0], "namespace: larkmere-mutual") {
		t.Errorf("manifest: %s", m[0])
	}
	if strings.Contains(m[0], "token-exchange") {
		t.Errorf("the upstream Secret takes no exchange label: %s", m[0])
	}
	for _, l := range r.Log {
		if strings.Contains(l, "s3cr") {
			t.Errorf("value on a command line: %q", l)
		}
	}
}

// With nothing in .env, an existing Secret is kept and a missing one warns
// without failing the deploy.
func TestSecretsUpstreamUnset(t *testing.T) {
	r := scripttest.RunFull(t, secretsRun(".", "# empty\nLARKMERE_MUTUAL_GATEWAY_CLIENT_SECRET="), nil, nil)
	if r.Err != nil || len(applied(r, "larkmere-upstream")) != 0 || !strings.Contains(r.Out, "kept") {
		t.Errorf("want the existing Secret kept: %v %q %v", r.Err, r.Out, r.Log)
	}

	env := map[string]string{"FAKE_FAIL": "kubectl * get secret larkmere-upstream *", "FAKE_FAIL_MSG": notFound}
	r = scripttest.RunFull(t, secretsRun(".", ""), env, nil)
	if r.Err != nil || len(applied(r, "larkmere-upstream")) != 0 ||
		!strings.Contains(r.Out, "set LARKMERE_MUTUAL_GATEWAY_CLIENT_SECRET in .env") {
		t.Errorf("want a warning naming the variable: %v %q", r.Err, r.Out)
	}
}

// A failure other than "not found" stops rather than guessing.
func TestSecretsLookupFailureStops(t *testing.T) {
	env := map[string]string{"FAKE_FAIL": "kubectl * get secret *", "FAKE_FAIL_MSG": "Forbidden"}
	r := scripttest.RunFull(t, secretsRun(".", ""), env, nil)
	if r.Err == nil || len(applied(r, "larkmere-exchange-client")) != 0 {
		t.Errorf("want a stop, got %v %q", r.Err, r.Out)
	}
}

// The exchange client's Secret is made once, random and labelled, and an
// existing one is never replaced.
func TestSecretsExchangeClient(t *testing.T) {
	r := scripttest.RunFull(t, secretsRun(".", ""), nil, nil)
	if r.Err != nil || len(applied(r, "larkmere-exchange-client")) != 0 {
		t.Errorf("an existing exchange Secret must be kept: %v %v", r.Err, r.Log)
	}

	env := map[string]string{"FAKE_FAIL": "kubectl * get secret larkmere-exchange-client *", "FAKE_FAIL_MSG": notFound}
	r = scripttest.RunFull(t, secretsRun(".", ""), env, nil)
	m := applied(r, "larkmere-exchange-client")
	if r.Err != nil || len(m) != 1 {
		t.Fatalf("want one apply, got %v %v", r.Err, r.Log)
	}
	if !strings.Contains(m[0], `omnia.altairalabs.ai/token-exchange-client-secret: "true"`) {
		t.Errorf("missing label: %s", m[0])
	}
	_, enc, _ := strings.Cut(m[0], "clientSecret: ")
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(enc))
	if err != nil || len(raw) < 32 {
		t.Errorf("want at least 32 random bytes, got %d (%v)", len(raw), err)
	}
}

// With sign-in off in the site's profile, nothing is read or written.
func TestSecretsSignInOff(t *testing.T) {
	script := inTree(".", `p="$(mktemp -d)"; cp ../../profiles/*.yaml "$p/"
yq -i '.poppy.auth.enabled = false' "$p/larkmere-mutual.yaml"
export PROFILE_DIR="$p" ENV_FILE=/nonexistent; bash ./secrets.sh larkmere-mutual`)
	r := scripttest.RunFull(t, script, nil, nil)
	if r.Err != nil || len(r.Log) != 0 {
		t.Errorf("want no calls, got %v %v %q", r.Err, r.Log, r.Out)
	}
}

// demos.sh makes the Secrets after the tenant step and before the chart.
func TestDemosSecretsBeforeChart(t *testing.T) {
	r := scripttest.RunFull(t, inTree(".", `export ENV_FILE=/nonexistent; `+demosRun), nil, nil)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	tenantAt := indexOf(r.Log, "tenant.sh larkmere-mutual")
	secretAt := indexOf(r.Log, "get secret larkmere-exchange-client")
	helmAt := indexOf(r.Log, "helm", "upgrade --install larkmere-mutual")
	if tenantAt < 0 || secretAt < tenantAt || helmAt < secretAt {
		t.Errorf("want tenant step, Secrets, chart; got %d %d %d in %v", tenantAt, secretAt, helmAt, r.Log)
	}
}
