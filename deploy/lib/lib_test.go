// Package lib tests deploy/lib/lib.sh, the helpers every cloud's deploy
// scripts share, and the scripttest harness they are tested with. Nothing here
// touches a cluster or a cloud account.
package lib

import (
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

const libScript = `export SITE="$PWD/testdata/${SITEFILE}"; source ./lib.sh
`

func siteEnv(file string) map[string]string { return map[string]string{"SITEFILE": file} }

// siteScript writes site as $SITE, then sources lib.sh and runs script.
func siteScript(site, script string) string {
	return `d="$(mktemp -d)"; cat > "$d/site.yaml" <<'EOF'
` + site + `
EOF
export SITE="$d/site.yaml"; source ./lib.sh
` + script
}

func TestLibReadsTopLevelKubeContext(t *testing.T) {
	_, out, err := scripttest.Run(t, siteScript("cloud: azure\nkubeContext: ctx-a", `echo "${KUBECTL[*]}"`), nil, nil)
	if err != nil {
		t.Fatal(err, out)
	}
	if strings.TrimSpace(out) != "kubectl --context ctx-a" {
		t.Errorf("got %q", out)
	}
}

func TestLibRequiresCloud(t *testing.T) {
	_, out, err := scripttest.Run(t, siteScript("kubeContext: ctx-a", `echo sourced`), nil, nil)
	if err == nil || !strings.Contains(out, "site.yaml: cloud is required") {
		t.Errorf("want an error naming cloud, got %v %q", err, out)
	}
	if strings.Contains(out, "sourced") {
		t.Errorf("sourcing must stop without cloud: %q", out)
	}
}

func TestLibRequiresKubeContext(t *testing.T) {
	_, out, err := scripttest.Run(t, siteScript("cloud: azure", `echo sourced`), nil, nil)
	if err == nil || !strings.Contains(out, "site.yaml: kubeContext is required") {
		t.Errorf("want an error naming kubeContext, got %v %q", err, out)
	}
}

func TestLibSetsCloud(t *testing.T) {
	_, out, err := scripttest.Run(t, siteScript("cloud: gcp\nkubeContext: ctx-a", `echo "[$CLOUD]"`), nil, nil)
	if err != nil || strings.TrimSpace(out) != "[gcp]" {
		t.Errorf("got %q, %v", out, err)
	}
}

// SITE unset takes the default: deploy/site.yaml, beside deploy/lib, whatever
// the current directory is.
func TestLibDefaultSiteIsDeploySiteYaml(t *testing.T) {
	_, out, err := scripttest.Run(t, `d="$(mktemp -d)"; mkdir -p "$d/deploy/lib"
cp lib.sh "$d/deploy/lib/"
printf 'cloud: other\nkubeContext: ctx-default\n' > "$d/deploy/site.yaml"
cd "$(mktemp -d)"; source "$d/deploy/lib/lib.sh"; echo "${HELM[*]}"`, nil, nil)
	if err != nil || strings.TrimSpace(out) != "helm --kube-context ctx-default" {
		t.Errorf("got %q, %v", out, err)
	}
}

func TestSiteReqMissingFieldNamesIt(t *testing.T) {
	_, out, err := scripttest.Run(t, libScript+`site_req postgres.host`, siteEnv("site-min.yaml"), nil)
	if scripttest.ExitCode(err) != 1 {
		t.Fatalf("want exit 1, got %v (%s)", err, out)
	}
	if !strings.Contains(out, "site.yaml: postgres.host is required") {
		t.Errorf("message missing: %q", out)
	}
}

func TestSiteReqPrintsValue(t *testing.T) {
	_, out, err := scripttest.Run(t, libScript+`site_req postgres.host`, siteEnv("site-full.yaml"), nil)
	if err != nil || strings.TrimSpace(out) != "pg.example.com" {
		t.Errorf("got %q, %v", out, err)
	}
}

func TestSiteGetAbsentIsEmpty(t *testing.T) {
	_, out, err := scripttest.Run(t, libScript+`echo "[$(site_get guardrail.key)]"`, siteEnv("site-min.yaml"), nil)
	if err != nil || strings.TrimSpace(out) != "[]" {
		t.Errorf("got %q, %v", out, err)
	}
}

func TestSiteGetHyphenatedKey(t *testing.T) {
	_, out, err := scripttest.Run(t, libScript+`site_get poppy.companies.larkmere-mutual.clientID`, siteEnv("site-full.yaml"), nil)
	if err != nil || strings.TrimSpace(out) != "client-larkmere" {
		t.Errorf("got %q, %v", out, err)
	}
}

func TestSiteHasOptional(t *testing.T) {
	_, out, err := scripttest.Run(t, libScript+`site_has guardrail`, siteEnv("site-min.yaml"), nil)
	if scripttest.ExitCode(err) != 1 {
		t.Errorf("site_has guardrail on site-min: want exit 1, got %v", err)
	}
	if strings.Contains(out, "is required") {
		t.Errorf("site_has must not complain: %q", out)
	}
	_, out, err = scripttest.Run(t, libScript+`site_has guardrail`, siteEnv("site-full.yaml"), nil)
	if err != nil {
		t.Errorf("site_has guardrail should be true on site-full: %v %s", err, out)
	}
}

func TestDryRunPrintsWrites(t *testing.T) {
	log, out, err := scripttest.Run(t, libScript+`DRY_RUN=1 run az identity create x`, siteEnv("site-min.yaml"), nil)
	if err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out, "DRY_RUN: az identity create x") {
		t.Errorf("out: %q", out)
	}
	if len(log) != 0 {
		t.Errorf("fake called: %v", log)
	}
}

func TestRunExecutesWithoutDryRun(t *testing.T) {
	log, _, err := scripttest.Run(t, libScript+`run "${KUBECTL[@]}" create ns x`, siteEnv("site-min.yaml"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 1 || log[0] != "kubectl --context kind-demo create ns x" {
		t.Errorf("log: %v", log)
	}
}

// A function given to run prints, under DRY_RUN, the command it would run
// (RUN_PRINT=1), not its own name.
func TestDryRunPrintsWhatAFunctionWouldRun(t *testing.T) {
	log, out, err := scripttest.Run(t, libScript+`wrap() { if [ "${RUN_PRINT:-0}" = 1 ]; then echo inner "$@"; else inner "$@"; fi; }
DRY_RUN=1 run wrap a b`, siteEnv("site-min.yaml"), nil)
	if err != nil {
		t.Fatal(err, out)
	}
	if strings.TrimSpace(out) != "DRY_RUN: inner a b" || len(log) != 0 {
		t.Errorf("out %q log %v", out, log)
	}
}

func TestToolArraysCarryContext(t *testing.T) {
	log, _, err := scripttest.Run(t, libScript+`
"${KUBECTL[@]}" get ns
"${HELM[@]}" list`, siteEnv("site-min.yaml"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0] != "kubectl --context kind-demo get ns" || log[1] != "helm --kube-context kind-demo list" {
		t.Errorf("log: %v", log)
	}
}

// The real az rejects a global argument before the command group; the fake
// must too, or a wrong argument order passes every test.
func TestFakeAzRejectsLeadingGlobalArgument(t *testing.T) {
	_, out, err := scripttest.Run(t, `az --subscription x identity show`, nil, nil)
	if scripttest.ExitCode(err) != 2 || !strings.Contains(out, "'--subscription' is misspelled or not recognized") {
		t.Errorf("want exit 2 and the az error, got %v %q", err, out)
	}
	_, out, err = scripttest.Run(t, `az identity show -n y --subscription x`, nil, nil)
	if err != nil {
		t.Errorf("trailing --subscription must be accepted: %v %q", err, out)
	}
}

func TestFakeFixtureByKeyAndGlob(t *testing.T) {
	_, out, err := scripttest.Run(t, `az identity show -n x
az group show -n rg`, nil, map[string]string{
		"identity_show_-n_x": `{"clientId":"abc"}`,
		"*group_show*":       `{"name":"rg"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"clientId":"abc"`) || !strings.Contains(out, `"name":"rg"`) {
		t.Errorf("out: %q", out)
	}
}

func TestFakeFailExits3(t *testing.T) {
	log, _, err := scripttest.Run(t, `az identity show -n x`, map[string]string{"FAKE_FAIL": "az identity show*"}, nil)
	if scripttest.ExitCode(err) != 3 {
		t.Errorf("want exit 3, got %v", err)
	}
	if len(log) != 1 {
		t.Errorf("failed call still logged: %v", log)
	}
}

func TestFakeCapturesStdin(t *testing.T) {
	r := scripttest.RunFull(t, `kubectl get ns
kubectl apply -f - <<'EOF'
kind: ConfigMap
EOF
helm template x`, nil, nil)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	if len(r.Log) != 3 || r.Log[1] != "kubectl apply -f -" {
		t.Fatalf("log: %v", r.Log)
	}
	if got := r.Stdin[1]; got != "kind: ConfigMap\n" {
		t.Errorf("stdin of call 1 = %q", got)
	}
	if _, ok := r.Stdin[0]; ok {
		t.Error("call 0 had no stdin")
	}
	if _, ok := r.Stdin[2]; ok {
		t.Error("call 2 had no stdin")
	}
}

func TestRunScriptScrubsInheritedEnv(t *testing.T) {
	t.Setenv("DRY_RUN", "1")
	t.Setenv("FAKE_FAIL", "*")
	t.Setenv("SITE", "/nonexistent")
	log, out, err := scripttest.Run(t, `az group show
echo "[${DRY_RUN:-}][${SITE:-}]"`, nil, nil)
	if err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out, "[][]") || len(log) != 1 {
		t.Errorf("env leaked: out=%q log=%v", out, log)
	}
}
