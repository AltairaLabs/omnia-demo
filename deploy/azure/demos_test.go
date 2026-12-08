package azure

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"

	"gopkg.in/yaml.v3"
)

var demoTenants = []string{"larkmere-mutual", "wrenmoor-energy", "ellens-assistant", "halvern-partners", "halvern-research"}

// siteValues runs deploy/lib/site-values.sh, with Azure's hooks, for a tenant
// against a site file and returns its stdout, or its stderr with the error.
func siteValues(t *testing.T, siteFile, tenant string) (string, error) {
	t.Helper()
	abs, err := filepath.Abs(siteFile)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "../lib/site-values.sh", tenant)
	cmd.Env = append(os.Environ(), "SITE="+abs)
	var out bytes.Buffer
	cmd.Stdout = &out
	var errb bytes.Buffer
	cmd.Stderr = &errb
	runErr := cmd.Run()
	if runErr != nil {
		return errb.String(), runErr
	}
	return out.String(), nil
}

// The values this repository must not carry. Built from pieces so this file
// does not match its own search.
func forbiddenValues() string {
	return strings.Join([]string{
		"0ad6" + "a315",
		"kv-omnia-demo-p-" + "gotzfbhj",
		"azure\\." + "altairalabs\\.ai",
		"dev-kvf5kf" + "vufbv6y3p6",
		"4uxuGZw33S2pR6p940" + "BENb6TCkot1lUx",
		"aEXiTb7YZgIJfxayMw" + "dP11kU52ye8ltE",
		"acromnia" + "demo",
	}, "|")
}

func TestSiteValuesHasNoCommittedTenant(t *testing.T) {
	cmd := exec.Command("git", "-C", "../..", "grep", "-n", "-E", forbiddenValues(), "--",
		"profiles", "charts", "Makefile", "deploy")
	out, err := cmd.CombinedOutput()
	if scripttest.ExitCode(err) == 1 {
		return // no match
	}
	t.Errorf("committed tenant values (git grep exit %d):\n%s", scripttest.ExitCode(err), out)
}

func demosFixtures() map[string]string {
	fx := map[string]string{}
	for k, v := range identityFixtures("", "") {
		fx[k] = v
	}
	for k, v := range tenantExistingFixtures {
		fx[k] = v
	}
	fx["*cloudIdentity*"] = "azure:\n  clientID: cid-1\n  tenantID: tenant-1\n"
	fx["*nativeIdentity*"] = "podLabels:\n  azure.workload.identity/use: \"true\"\nserviceAccountAnnotations:\n" +
		"  azure.workload.identity/client-id: cid-1\n  azure.workload.identity/tenant-id: tenant-1\n"
	return fx
}

const demosScript = `export SITE="$PWD/testdata/${SITEFILE}"; export CHART=../../charts/omnia-demo PROFILE_DIR=../../profiles
bash ../lib/demos.sh ${TENANT}
`

// deploy/lib/demos.sh on Azure: the workspace's identity in the cloud first
// (tenant.sh), its federation (identity.sh, cloud_before_chart), then the chart, which moves the agents onto the Workspace
// cloud identity; only the prune of the old trust (cloud_after_chart) runs
// after it.
func TestDemosAzureOrder(t *testing.T) {
	log, out, err := scripttest.Run(t, demosScript, tenantEnv("site-full.yaml", nil), demosFixtures())
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	idx := func(parts ...string) int {
		for i, l := range log {
			if count([]string{l}, parts...) == 1 {
				return i
			}
		}
		return -1
	}
	tenantAt := idx("helm", "upgrade --install workspace-larkmere-mutual")
	cmAt := idx("kubectl", "get configmap omnia-workspace", "cloudIdentity")
	idAt := idx("federated-credential create")
	demoAt := idx("helm", "upgrade --install larkmere-mutual ", "-n larkmere-mutual")
	if tenantAt < 0 || cmAt < 0 || demoAt < 0 || idAt < 0 || !(tenantAt < cmAt && cmAt < idAt && idAt < demoAt) {
		t.Fatalf("order tenant=%d configmap=%d identity=%d demo=%d: %v", tenantAt, cmAt, idAt, demoAt, log)
	}
	// After the chart: the prune, then (memory tenant) the first crawl, the
	// only thing created.
	after := log[demoAt+1:]
	if count(after, "helm") != 0 || count(after, "create") != 1 ||
		!strings.Contains(after[len(after)-1], "-n larkmere-mutual create job memory-ingest-deploy-") {
		t.Errorf("only the prune and the first crawl run after the chart: %v", after)
	}
	for _, s := range []string{"profiles/common.yaml", "profiles/larkmere-mutual.yaml",
		"--set namespace=larkmere-mutual", "--wait --timeout 10m"} {
		if !strings.Contains(log[demoAt], s) {
			t.Errorf("demo install lacks %q: %s", s, log[demoAt])
		}
	}
	if strings.Contains(log[demoAt], "runtimeIdentity") {
		t.Errorf("agents keep native identity: %s", log[demoAt])
	}
	// common, tenant, the site's overlay, and cloud_tenant_values's identity
	// values (TestTenantValuesFromConfigMap holds what they are).
	if n := strings.Count(log[demoAt], " -f "); n != 4 {
		t.Errorf("want 4 -f (common, tenant, site overlay, tenant values), got %d: %s", n, log[demoAt])
	}
}

// Omnia's migration order: the old trust (a facade credential, memory-api's
// native annotations) is removed only after the chart has applied the
// Workspace; a failed install leaves it in place.
func TestIdentityPruneAfterChart(t *testing.T) {
	fx := demosFixtures()
	fx[allCredsQuery] = creds("a-facade")
	fx[memorySAQuery] = nativeSA
	log, out, err := scripttest.Run(t, demosScript, tenantEnv("site-full.yaml", nil), fx)
	if err != nil {
		t.Fatal(err, out)
	}
	idx := func(parts ...string) int {
		for i, l := range log {
			if count([]string{l}, parts...) == 1 {
				return i
			}
		}
		return -1
	}
	tenantAt := idx("helm", "upgrade --install workspace-larkmere-mutual")
	createAt := idx("federated-credential create")
	demoAt := idx("helm", "upgrade --install larkmere-mutual ")
	annotateAt := idx("annotate sa memory-larkmere-mutual-default")
	pruneAt := idx("federated-credential delete", "--name cred-a-facade ")
	if tenantAt < 0 || createAt < 0 || demoAt < 0 || annotateAt < 0 || pruneAt < 0 ||
		!(tenantAt < createAt && createAt < demoAt && demoAt < annotateAt && annotateAt < pruneAt) {
		t.Fatalf("order tenant=%d federate=%d chart=%d strip=%d prune=%d: %v", tenantAt, createAt, demoAt, annotateAt, pruneAt, log)
	}

	fx[workspaceQuery] = ""
	log, out, err = scripttest.Run(t, demosScript, tenantEnv("site-full.yaml", map[string]string{
		"FAKE_FAIL": "helm * upgrade --install larkmere-mutual *",
	}), fx)
	if err == nil {
		t.Fatalf("want the failed install to fail demos.sh: %s", out)
	}
	if count(log, "federated-credential delete") != 0 || count(log, "annotate") != 0 {
		t.Errorf("old trust removed after a failed install: %v", log)
	}
}

// The ingest crawls the in-cluster intranet and needs no cloud identity, so
// memory-ingest is not a wanted credential: a live one from before is legacy,
// and prune removes it, but only once the chart has applied.
func TestPruneRemovesLegacyMemoryIngestCredential(t *testing.T) {
	fx := demosFixtures()
	fx[allCredsQuery] = creds("memory-ingest")
	log, out, err := scripttest.Run(t, demosScript, tenantEnv("site-full.yaml", nil), fx)
	if err != nil {
		t.Fatal(err, out)
	}
	demoAt, deleteAt := -1, -1
	for i, l := range log {
		if demoAt < 0 && count([]string{l}, "helm", "upgrade --install larkmere-mutual ") == 1 {
			demoAt = i
		}
		if count([]string{l}, "federated-credential delete", "--name cred-memory-ingest ") == 1 {
			deleteAt = i
		}
	}
	if demoAt < 0 || deleteAt < 0 || deleteAt < demoAt {
		t.Fatalf("want the memory-ingest credential deleted after the chart (chart=%d delete=%d): %v", demoAt, deleteAt, log)
	}
	if count(log, "federated-credential create", "memory-ingest") != 0 {
		t.Errorf("federated memory-ingest again: %v", log)
	}

	fx[workspaceQuery] = ""
	log, out, err = scripttest.Run(t, demosScript, tenantEnv("site-full.yaml", map[string]string{
		"FAKE_FAIL": "helm * upgrade --install larkmere-mutual *",
	}), fx)
	if err == nil {
		t.Fatalf("want the failed install to fail demos.sh: %s", out)
	}
	if count(log, "federated-credential delete") != 0 {
		t.Errorf("memory-ingest credential removed after a failed install: %v", log)
	}
}

func TestDemosNeedsCloudIdentity(t *testing.T) {
	fx := demosFixtures()
	fx["*cloudIdentity*"] = ""
	log, out, err := scripttest.Run(t, demosScript, tenantEnv("site-full.yaml", nil), fx)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "cloudIdentity") {
		t.Errorf("want exit 1 naming cloudIdentity, got %v %q", err, out)
	}
	if count(log, "federated-credential") != 0 || count(log, "upgrade --install larkmere-mutual ") != 0 {
		t.Errorf("federated or installed without the ids: %v", log)
	}
}

// Every tenant's agents, arena workers, eval worker and memory-api run on the
// Workspace cloud identity `models`: the Workspace declares it as the default,
// and nothing in the render but the privacy-api override and the ingest
// CronJob carries native workload identity (Omnia refuses a cloud identity to
// a workload that has native identity on the same cloud).
func TestEveryTenantDeclaresModelsIdentity(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	root, _ := filepath.Abs("../..")
	native := map[string]bool{"ServiceAccount/privacy-identity": true}
	for _, tenant := range demoTenants {
		d := decodeDocs(t, lintRender(t, root, tenant))
		ws := d["Workspace/"+tenant]
		if ws == nil {
			t.Fatalf("%s: no Workspace; got %v", tenant, keysOf(d))
		}
		ids, _ := at(ws, "spec", "cloudIdentities").([]any)
		if len(ids) != 1 || at(ids, 0, "name") != "models" ||
			at(ids, 0, "azure", "tenantID") != "lint" || at(ids, 0, "azure", "clientID") != "lint" {
			t.Errorf("%s: cloudIdentities = %v", tenant, ids)
		}
		if got := at(ws, "spec", "defaultCloudIdentity"); got != "models" {
			t.Errorf("%s: defaultCloudIdentity = %v", tenant, got)
		}
		if rt, _ := yaml.Marshal(at(ws, "spec", "runtime")); strings.Contains(string(rt), "azure.workload.identity") {
			t.Errorf("%s: spec.runtime has native identity:\n%s", tenant, rt)
		}
		if pv, ok := at(ws, "spec", "privacy").(map[string]any); ok {
			delete(pv, "podOverrides")
		}
		for key, doc := range d {
			if native[key] {
				continue
			}
			if b, _ := yaml.Marshal(doc); strings.Contains(string(b), "azure.workload.identity") {
				t.Errorf("%s: %s carries native workload identity:\n%s", tenant, key, b)
			}
		}
	}
}

// privacy-api keeps native identity for the Key Vault key (Omnia #4466) where
// the tenant seals tokens under it, and only there.
func TestPrivacyKeepsNativeIdentity(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	root, _ := filepath.Abs("../..")
	d := decodeDocs(t, lintRender(t, root, "larkmere-mutual"))
	po := at(d["Workspace/larkmere-mutual"], "spec", "privacy", "podOverrides")
	if at(po, "serviceAccountName") != "privacy-identity" || at(po, "labels", "azure.workload.identity/use") != "true" {
		t.Errorf("privacy podOverrides = %v", po)
	}
	sa := d["ServiceAccount/privacy-identity"]
	if at(sa, "metadata", "annotations", "azure.workload.identity/client-id") != "lint" ||
		at(sa, "metadata", "annotations", "azure.workload.identity/tenant-id") != "lint" {
		t.Errorf("privacy-identity SA = %v", sa)
	}
	d = decodeDocs(t, lintRender(t, root, "halvern-research"))
	if po := at(d["Workspace/halvern-research"], "spec", "privacy", "podOverrides"); po != nil {
		t.Errorf("halvern-research has no Key Vault key, yet privacy podOverrides = %v", po)
	}
	if _, ok := d["ServiceAccount/privacy-identity"]; ok {
		t.Error("halvern-research renders privacy-identity")
	}
}

// With personalAgent on, the chart names the Companies by their hosts in
// knownCompanies and refuses to render without them.
func TestAssistantNeedsKnownCompanies(t *testing.T) {
	root, _ := filepath.Abs("../..")
	out, err := exec.Command("helm", "template", "x", filepath.Join(root, "charts/omnia-demo"),
		"--set", "namespace=x", "--set", "personalAgent.enabled=true", "--set", "personalAgent.host=a.example.com",
		"--set", "personalAgent.knownCompanies={other.example.com}").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "personalAgent.knownCompanies has no larkmere. host") {
		t.Errorf("want a render failure naming knownCompanies, got %v\n%s", err, out)
	}
}
