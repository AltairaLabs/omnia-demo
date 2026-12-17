package azure

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

var actionsService = []string{
	"catalogue.enabled=true",
	"catalogue.authURL=http://mgmt:8080",
	"actions.service.enabled=true",
	"actions.service.namespaces={larkmere-mutual,wrenmoor-energy}",
}

// The service runs in the catalogue's release with the tenants it may act in
// and the sign-in check, under its own ServiceAccount.
func TestActionsServiceRendered(t *testing.T) {
	docs, _ := renderDemoChart(t, actionsService...)
	d := docs["Deployment/demo-actions"]
	if d == nil {
		t.Fatal("no Deployment/demo-actions")
	}
	spec := d["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	if spec["serviceAccountName"] != "demo-actions" {
		t.Errorf("serviceAccountName %v", spec["serviceAccountName"])
	}
	args := strings.Join(toStrings(spec["containers"].([]any)[0].(map[string]any)["args"]), " ")
	for _, want := range []string{"--namespaces=larkmere-mutual,wrenmoor-energy", "--auth-url=http://mgmt:8080"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	for _, k := range []string{"ServiceAccount/demo-actions", "Service/demo-actions"} {
		if docs[k] == nil {
			t.Errorf("no %s", k)
		}
	}
}

// <catalogue>/run/ goes to the service, behind the same sign-in.
func TestActionsRouteBehindSignIn(t *testing.T) {
	docs, _ := renderDemoChart(t, actionsService...)
	conf := docs["ConfigMap/demo-catalogue"]["data"].(map[string]any)["default.conf"].(string)
	at := strings.Index(conf, "location /demo-catalog/run/ {")
	if at < 0 {
		t.Fatalf("no run location:\n%s", conf)
	}
	block, _, _ := strings.Cut(conf[at:], "\n      }")
	for _, want := range []string{"auth_request /_omnia_auth;", "proxy_pass http://demo-actions.memtest.svc.cluster.local:8080/;", "proxy_redirect / /demo-catalog/run/;"} {
		if !strings.Contains(block, want) {
			t.Errorf("run location lacks %q:\n%s", want, block)
		}
	}
}

// A tenant release declares its actions in a labelled ConfigMap and grants
// the service's ServiceAccount a Role in its own namespace.
func TestActionsTenantConfigMapAndRole(t *testing.T) {
	docs, _ := renderDemoChart(t,
		"actions.items.reset=echo reset",
		"actions.timeouts.reset=25m",
		"actions.files.x\\.yaml=kind: X",
		"actions.serviceAccount.namespace=halvern-partners",
	)
	cm := docs["ConfigMap/demo-actions"]
	if cm == nil {
		t.Fatal("no ConfigMap/demo-actions")
	}
	data := cm["data"].(map[string]any)
	for k, v := range map[string]string{"action.reset": "echo reset", "timeout.reset": "25m", "file.x.yaml": "kind: X"} {
		if strings.TrimSpace(data[k].(string)) != v {
			t.Errorf("%s = %q", k, data[k])
		}
	}
	// The tenant's rights go to its own runner, in its own namespace.
	if docs["ServiceAccount/demo-actions-runner"] == nil {
		t.Fatal("no ServiceAccount/demo-actions-runner")
	}
	rb := docs["RoleBinding/demo-actions"]
	if rb == nil || docs["Role/demo-actions"] == nil {
		t.Fatal("no Role/RoleBinding demo-actions")
	}
	sub := rb["subjects"].([]any)[0].(map[string]any)
	if sub["name"] != "demo-actions-runner" || sub["namespace"] != "memtest" || sub["kind"] != "ServiceAccount" {
		t.Errorf("runner subject %v", sub)
	}
	// The service may only read this ConfigMap and act as the runner.
	srb := docs["RoleBinding/demo-actions-service"]
	if srb == nil {
		t.Fatal("no RoleBinding/demo-actions-service")
	}
	ssub := srb["subjects"].([]any)[0].(map[string]any)
	if ssub["name"] != "demo-actions" || ssub["namespace"] != "halvern-partners" {
		t.Errorf("service subject %v", ssub)
	}
	rules := docs["Role/demo-actions-service"]["rules"].([]any)
	if len(rules) != 2 {
		t.Fatalf("service rules %v", rules)
	}
	want := map[string]string{"configmaps": "get|demo-actions", "serviceaccounts": "impersonate|demo-actions-runner"}
	for _, r := range rules {
		m := r.(map[string]any)
		res := toStrings(m["resources"])[0]
		got := strings.Join(toStrings(m["verbs"]), ",") + "|" + strings.Join(toStrings(m["resourceNames"]), ",")
		if want[res] != got {
			t.Errorf("service rule on %s: %s, want %s", res, got, want[res])
		}
	}
}

// Extra rules a tenant's actions need are appended to the base ones.
func TestActionsTenantExtraRules(t *testing.T) {
	docs, _ := renderDemoChart(t,
		"actions.items.r=true",
		"actions.serviceAccount.namespace=hp",
		"actions.rules[0].apiGroups[0]=omnia.altairalabs.ai",
		"actions.rules[0].resources[0]=scheduledfunctions",
		"actions.rules[0].verbs={get,patch}",
	)
	rules := docs["Role/demo-actions"]["rules"].([]any)
	last := rules[len(rules)-1].(map[string]any)
	if toStrings(last["resources"])[0] != "scheduledfunctions" {
		t.Errorf("last rule %v", last)
	}
}

// Nothing cluster-scoped, ever.
func TestActionsNoClusterScope(t *testing.T) {
	docs, _ := renderDemoChart(t, append(actionsService, "actions.items.r=true", "actions.serviceAccount.namespace=hp")...)
	for k := range docs {
		if strings.HasPrefix(k, "ClusterRole") {
			t.Errorf("cluster-scoped %s", k)
		}
	}
}

func TestActionsOffRendersNothing(t *testing.T) {
	docs, _ := renderDemoChart(t, "catalogue.enabled=true")
	for k := range docs {
		if strings.HasSuffix(k, "/demo-actions") {
			t.Errorf("rendered %s with actions off", k)
		}
	}
}

// A tenant with actions but no serviceAccount.namespace can't bind anyone.
func TestActionsTenantNeedsServiceAccountNamespace(t *testing.T) {
	if _, err := renderDemoChartErr(t, "actions.items.r=true"); err == nil || !strings.Contains(err.Error(), "actions.serviceAccount.namespace") {
		t.Errorf("want an error naming actions.serviceAccount.namespace, got %v", err)
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// renderDemoChartErr renders like renderDemoChart but returns helm's failure.
func renderDemoChartErr(t *testing.T, sets ...string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	args := []string{"template", "memtest", demoChart, "--set-string", "namespace=memtest"}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	out, err := exec.Command("helm", args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%v: %s", err, out)
	}
	return string(out), nil
}
