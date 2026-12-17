package azure

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The actions each tenant declares: the catalogue's buttons name exactly these.
var tenantActions = map[string][]string{
	"larkmere-mutual": {
		"reset-claims", "proof-500-limit", "proof-bank-statements", "reset-member-assistant",
		"canary-start-2-1", "canary-start-2-0", "canary-status", "canary-reset",
		"flood-rule-on", "publish-flood-page", "flood-reset",
	},
	"wrenmoor-energy": {
		"reset-wren-account", "reset-ops", "proof-irreversible-refusal", "proof-ops-untouched",
		"publish-manual-update", "remove-manual-update",
	},
	"halvern-partners": {"build-loop-reset"},
	"halvern-research": {"research-start", "research-stop"},
}

// actionsData renders a tenant as make lint does and returns its demo-actions
// ConfigMap's data.
func actionsData(t *testing.T, tenant string) map[string]string {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	root, _ := filepath.Abs("../..")
	docs := decodeDocs(t, lintRender(t, root, tenant))
	cm := docs["ConfigMap/demo-actions"]
	if cm == nil {
		t.Fatalf("%s: no ConfigMap/demo-actions", tenant)
	}
	out := map[string]string{}
	for k, v := range cm["data"].(map[string]any) {
		out[k] = v.(string)
	}
	return out
}

func TestTenantActionsDeclared(t *testing.T) {
	for tenant, names := range tenantActions {
		data := actionsData(t, tenant)
		for _, n := range names {
			if strings.TrimSpace(data["action."+n]) == "" {
				t.Errorf("%s declares no action %s", tenant, n)
			}
		}
	}
}

// Snippets run with the pod's in-cluster config: a context would point at a
// kubeconfig the pod doesn't have.
func TestTenantActionsUseNoContext(t *testing.T) {
	for tenant := range tenantActions {
		for k, v := range actionsData(t, tenant) {
			if strings.HasPrefix(k, "action.") && (strings.Contains(v, "--context") || strings.Contains(v, "KUBE_CONTEXT")) {
				t.Errorf("%s %s names a context:\n%s", tenant, k, v)
			}
		}
	}
}

// The flood rule's two variants are merge patches of the ToolPolicy's spec
// only, so Helm's ownership metadata stays and the next upgrade resets it.
func TestFloodRuleVariants(t *testing.T) {
	data := actionsData(t, "larkmere-mutual")
	for file, wantFlood := range map[string]bool{"file.flood-rule-on.json": true, "file.flood-rule-off.json": false} {
		var p map[string]map[string]any
		if err := json.Unmarshal([]byte(data[file]), &p); err != nil {
			t.Fatalf("%s: %v\n%s", file, err, data[file])
		}
		if len(p) != 1 || p["spec"] == nil {
			t.Errorf("%s patches more than spec: %v", file, p)
		}
		policy, _ := p["spec"]["policy"].(string)
		if strings.Contains(policy, "deny-flood-settlement") != wantFlood {
			t.Errorf("%s: flood rule present = %v", file, !wantFlood)
		}
		if !strings.Contains(policy, "deny-settlement-above-delegated-authority") && !strings.Contains(policy, "refer-settlement-above-delegated-authority") {
			t.Errorf("%s lost the £500 rule", file)
		}
	}
	if !strings.Contains(data["action.flood-rule-on"], "patch toolpolicy claims-triage-policy --type merge --patch-file") {
		t.Errorf("flood-rule-on: %s", data["action.flood-rule-on"])
	}
}

// The pages the publish actions put up: Larkmere's flood page is the demo's
// own file, and Wrenmoor's manual is the seed with the runbook's one step.
func TestActionPagesMatchSources(t *testing.T) {
	root, _ := filepath.Abs("../..")
	read := func(p string) string {
		b, err := os.ReadFile(filepath.Join(root, p))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if read("charts/omnia-demo/files/actions/flood-claims.md") != read("demos/claims-triage/flood-claims.md") {
		t.Error("files/actions/flood-claims.md differs from demos/claims-triage/flood-claims.md")
	}
	seed := read("services/demo-sites/intranet/wrenmoor-energy/field-manuals/isolation-and-safety.md")
	got := read("charts/omnia-demo/files/actions/isolation-and-safety.md")
	step := "Photograph the indicator showing dead and attach the photo to the job in FieldDesk before you apply any earths."
	if !strings.Contains(got, step) {
		t.Error("the updated manual lacks the photo step")
	}
	if strings.Count(got, "\n")-strings.Count(seed, "\n") > 2 {
		t.Error("the updated manual changes more than the one step")
	}
	data := actionsData(t, "wrenmoor-energy")
	if data["file.isolation-and-safety.md"] != got {
		t.Error("wrenmoor's actions don't ship the updated manual")
	}
}

// Every snippet is valid bash as rendered.
func TestTenantActionsParse(t *testing.T) {
	for tenant := range tenantActions {
		for k, v := range actionsData(t, tenant) {
			if !strings.HasPrefix(k, "action.") {
				continue
			}
			cmd := exec.Command("bash", "-n")
			cmd.Stdin = strings.NewReader(v)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s %s: %v\n%s\n%s", tenant, k, err, out, v)
			}
		}
	}
}
