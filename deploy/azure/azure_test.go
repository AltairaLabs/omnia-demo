// Package azure tests the deploy/azure scripts against fake az, kubectl and
// helm binaries (deploy/scripttest). Nothing here touches a cluster or a
// subscription.
package azure

import (
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

// flagValue returns the token after flag in a logged call, or "".
func flagValue(call, flag string) string {
	f := strings.Fields(call)
	for i, w := range f {
		if w == flag && i+1 < len(f) {
			return f[i+1]
		}
	}
	return ""
}

// contextProblems reports each call that does not name its target, or names
// the wrong one: kubectl needs --context kubeContext, helm --kube-context
// kubeContext, az --subscription one of subscriptions.
func contextProblems(log []string, kubeContext string, subscriptions []string) []string {
	var bad []string
	for _, l := range log {
		tool, _, _ := strings.Cut(l, " ")
		switch tool {
		case "kubectl":
			if flagValue(l, "--context") != kubeContext {
				bad = append(bad, l)
			}
		case "helm":
			if flagValue(l, "--kube-context") != kubeContext {
				bad = append(bad, l)
			}
		case "az":
			ok := false
			for _, s := range subscriptions {
				if flagValue(l, "--subscription") == s {
					ok = true
				}
			}
			if !ok {
				bad = append(bad, l)
			}
		}
	}
	return bad
}

// assertContexts fails when a call does not name its target with the expected
// value. Pass every subscription the script may legitimately use (the main
// one, and dns.subscription when it differs).
func assertContexts(t *testing.T, log []string, kubeContext string, subscriptions ...string) {
	t.Helper()
	for _, l := range contextProblems(log, kubeContext, subscriptions) {
		t.Errorf("call without the expected context/subscription: %s", l)
	}
}

var writeVerbs = map[string]bool{
	"create": true, "delete": true, "update": true, "set": true, "add": true,
	"assign": true, "apply": true, "patch": true, "annotate": true, "label": true,
	"replace": true, "install": true, "upgrade": true, "uninstall": true,
	"rollout": true, "scale": true, "put": true, "post": true,
}

// writesIn returns the logged calls that write. A call writes when:
//   - any token is a write verb (create, delete, apply, install, ...);
//   - any token has an add- or set- prefix (add-record, set-record, ...);
//   - it is `az rest` and its --method is anything but get.
func writesIn(log []string) []string {
	var w []string
	for _, l := range log {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		hit := false
		isRest := false
		for _, tok := range f[1:] {
			tok = strings.ToLower(tok)
			if writeVerbs[tok] || strings.HasPrefix(tok, "add-") || strings.HasPrefix(tok, "set-") {
				hit = true
			}
			if tok == "rest" {
				isRest = true
			}
		}
		if f[0] == "az" && isRest {
			if m := strings.ToLower(flagValue(l, "--method")); m != "" && m != "get" {
				hit = true
			}
		}
		if hit {
			w = append(w, l)
		}
	}
	return w
}

// assertNoWrites fails when any logged call is a write (DRY_RUN must not
// execute them; reads may still run).
func assertNoWrites(t *testing.T, log []string) {
	t.Helper()
	for _, l := range writesIn(log) {
		t.Errorf("write executed: %s", l)
	}
}

const libScript = `export SITE="$PWD/testdata/${SITEFILE}"; source ../lib/lib.sh; source ./az.sh
`

func siteEnv(file string) map[string]string { return map[string]string{"SITEFILE": file} }

const (
	testSub = "00000000-0000-0000-0000-000000000000"
	testCtx = "kind-demo"
)

// azm runs az in azure.subscription, --subscription last.
func TestAzmPinsSubscription(t *testing.T) {
	log, _, err := scripttest.Run(t, libScript+`run azm identity create x
azm group show -n rg`, siteEnv("site-min.yaml"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0] != "az identity create x --subscription "+testSub {
		t.Errorf("log: %v", log)
	}
	assertContexts(t, log, testCtx, testSub)
}

// DRY_RUN prints the az command exactly as it would run, --subscription last.
func TestDryRunPrintsAzWithSubscriptionLast(t *testing.T) {
	log, out, err := scripttest.Run(t, libScript+`DRY_RUN=1 run azm identity create x
DRY_RUN=1 run az_in other-sub group delete -n rg`, siteEnv("site-min.yaml"), nil)
	if err != nil {
		t.Fatal(err, out)
	}
	for _, want := range []string{
		"DRY_RUN: az identity create x --subscription " + testSub + "\n",
		"DRY_RUN: az group delete -n rg --subscription other-sub\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("out lacks %q: %q", want, out)
		}
	}
	if len(log) != 0 {
		t.Errorf("fake called: %v", log)
	}
}

func TestAzRequiresSubscription(t *testing.T) {
	_, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e 'del(.azure.subscription)' "$PWD/testdata/site-min.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; source ../lib/lib.sh; source ./az.sh; echo sourced`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: azure.subscription is required") || strings.Contains(out, "sourced") {
		t.Errorf("want exit 1 naming azure.subscription, got %v %q", err, out)
	}
}

func TestContextProblemsFlagsWrongValues(t *testing.T) {
	log := []string{
		"kubectl --context kind-demo get ns",
		"kubectl --context other get ns",
		"kubectl get ns",
		"helm --kube-context other list",
		"az --subscription " + testSub + " group show",
		"az --subscription dns-sub group show",
		"az --subscription nope group show",
		"az group show",
	}
	bad := contextProblems(log, testCtx, []string{testSub, "dns-sub"})
	want := []string{log[1], log[2], log[3], log[6], log[7]}
	if strings.Join(bad, "|") != strings.Join(want, "|") {
		t.Errorf("got %v want %v", bad, want)
	}
}

func TestWritesInFlagsEveryWriteShape(t *testing.T) {
	writes := []string{
		"az --subscription s rest --method put --url https://x",
		"az --subscription s rest --method POST --url https://x",
		"az --subscription s rest --method delete --url https://x",
		"az --subscription s network dns record-set a add-record -g rg",
		"az --subscription s network dns record-set a set-record -g rg",
		"az --subscription s identity create -n x",
		"kubectl --context c apply -f -",
		"helm --kube-context c upgrade --install r chart",
	}
	reads := []string{
		"az --subscription s rest --method get --url https://x",
		"az --subscription s rest --url https://x",
		"az --subscription s identity show -n x",
		"az --subscription s network dns record-set a show -g rg",
		"kubectl --context c get ns",
		"helm --kube-context c list",
	}
	got := writesIn(append(append([]string{}, writes...), reads...))
	if strings.Join(got, "|") != strings.Join(writes, "|") {
		t.Errorf("writes = %v\nwant %v", got, writes)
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
