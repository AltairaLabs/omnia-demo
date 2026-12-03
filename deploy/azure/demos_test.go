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

// siteValues runs site-values.sh for a tenant against a site file and returns
// its stdout and the combined output with the exit error.
func siteValues(t *testing.T, siteFile, tenant string) (string, error) {
	t.Helper()
	abs, err := filepath.Abs(siteFile)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "./site-values.sh", tenant)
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

func TestSiteValuesLarkmere(t *testing.T) {
	out, err := siteValues(t, "testdata/site-full.yaml", "larkmere-mutual")
	if err != nil {
		t.Fatal(err, out)
	}
	for _, want := range []string{
		"00000000-0000-0000-0000-000000000001",
		"role: owner",
		"domain: larkmere.demo.example.com",
		"https://assistant.demo.example.com/agent.json",
		"issuer: https://auth.larkmere.demo.example.com",
		"issuer: https://idp.example.com/",
		"clientID: client-larkmere",
		"https://larkmere.demo.example.com",
		"audience: https://larkmere.demo.example.com/api",
		"vaultURL: https://kv-demo.vault.azure.net/",
		"gatewayName: omnia",
		"gatewayNamespace: omnia",
		"gatewaySectionName: https",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("overlay lacks %q:\n%s", want, out)
		}
	}
}

func TestSiteValuesEllensAndHalvern(t *testing.T) {
	out, err := siteValues(t, "testdata/site-full.yaml", "ellens-assistant")
	if err != nil {
		t.Fatal(err, out)
	}
	for _, want := range []string{"host: assistant.demo.example.com", "larkmere.demo.example.com", "wrenmoor.demo.example.com"} {
		if !strings.Contains(out, want) {
			t.Errorf("ellens overlay lacks %q:\n%s", want, out)
		}
	}
	out, err = siteValues(t, "testdata/site-full.yaml", "halvern-partners")
	if err != nil {
		t.Fatal(err, out)
	}
	for _, want := range []string{"name: omnia", "namespace: omnia", "dashboard.demo.example.com"} {
		if !strings.Contains(out, want) {
			t.Errorf("halvern overlay lacks %q:\n%s", want, out)
		}
	}
	out, err = siteValues(t, "testdata/site-full.yaml", "halvern-research")
	if err != nil {
		t.Fatal(err, out)
	}
	if strings.Contains(out, "poppy") || strings.Contains(out, "catalogue") {
		t.Errorf("research gets only the owners:\n%s", out)
	}
}

func TestSiteValuesMissingFieldNamesIt(t *testing.T) {
	for _, c := range []struct{ del, tenant, field string }{
		{"del(.ownerGroups)", "halvern-research", "ownerGroups"},
		{"del(.dns.zone)", "larkmere-mutual", "dns.zone"},
		{"del(.azure.keyVault.name)", "larkmere-mutual", "azure.keyVault.name"},
		{"del(.poppy.upstream.issuer)", "larkmere-mutual", "poppy.upstream.issuer"},
		{"del(.poppy.companies.larkmere-mutual.clientID)", "larkmere-mutual", "poppy.companies.larkmere-mutual.clientID"},
		{"del(.dashboardHost)", "halvern-partners", "dashboardHost"},
		{"del(.gateway.name)", "halvern-partners", "gateway.name"},
	} {
		_, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e '`+c.del+`' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ./site-values.sh `+c.tenant, nil, nil)
		if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: "+c.field+" is required") {
			t.Errorf("%s: want exit 1 naming %s, got %v %q", c.del, c.field, err, out)
		}
	}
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

const builderScript = `export SITE="$PWD/testdata/${SITEFILE}"; bash ./builder.sh larkmere-mutual azure-gpt
`

// A legacy facade credential and memory-api with native identity: the builder
// federates only, so neither is touched.
func builderFixtures() map[string]string {
	return identityFixtures(creds("a-facade"), nativeSA)
}

func TestBuilderUsesSiteChart(t *testing.T) {
	log, out, err := scripttest.Run(t, builderScript, siteEnv("site-full.yaml"), builderFixtures())
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	helmAt := -1
	for i, l := range log {
		if strings.HasPrefix(l, "helm ") {
			if helmAt != -1 {
				t.Errorf("more than one helm call: %v", log)
			}
			helmAt = i
		}
	}
	if helmAt != 0 {
		t.Fatalf("helm call should be first: %v", log)
	}
	want := "helm --kube-context kind-demo upgrade --install arena-builder oci://registry.example.com/charts/omnia-arena-builder --version 0.0.0 "
	if !strings.HasPrefix(log[0], want) {
		t.Errorf("helm call = %q, want prefix %q", log[0], want)
	}
	for _, s := range []string{"-n larkmere-mutual", "--set provider.name=azure-gpt",
		"--set sandbox.image.repository=registry.example.com/sandbox",
		"--set-string sandbox.image.tag=dev", "--set-string sandbox.image.digest=sha256:abc"} {
		if !strings.Contains(log[0], s) {
			t.Errorf("helm call lacks %q: %s", s, log[0])
		}
	}
	// identity.sh follows: the builder's agent runs on the workspace's cloud
	// identity, so it is the one subject federated, and no facade.
	if count(log[1:], "federated-credential create", "--subject system:serviceaccount:larkmere-mutual:omnia-identity-models ") != 1 ||
		count(log, "federated-credential create", "facade") != 0 {
		t.Errorf("identity did not run after the install: %v", log)
	}
	if count(log, "delete") != 0 || count(log, "annotate") != 0 {
		t.Errorf("the builder pruned: %v", log)
	}
}

func TestBuilderWithoutSandboxImage(t *testing.T) {
	log, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e 'del(.builder.sandboxImage)' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ./builder.sh larkmere-mutual azure-gpt`, nil, builderFixtures())
	if err != nil {
		t.Fatal(err, out)
	}
	if strings.Contains(log[0], "sandbox") {
		t.Errorf("no sandboxImage, no sandbox flags: %s", log[0])
	}
}

func TestBuilderNeedsChart(t *testing.T) {
	log, out, err := scripttest.Run(t, `export SITE="$PWD/testdata/site-min.yaml"; bash ./builder.sh larkmere-mutual azure-gpt`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: builder.chart is required") {
		t.Errorf("want exit 1 naming builder.chart, got %v %q", err, out)
	}
	if len(log) != 0 {
		t.Errorf("nothing runs before the field is checked: %v", log)
	}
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
bash ./demos.sh ${TENANT}
`

// The workspace's identity in the cloud first (tenant.sh), its federation
// (identity.sh), then the chart, which moves the agents onto the Workspace
// cloud identity; only the prune of the old trust runs after it.
func TestDemosOrder(t *testing.T) {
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
	if count(log[demoAt+1:], "helm") != 0 || count(log[demoAt+1:], "create") != 0 {
		t.Errorf("only the prune runs after the chart: %v", log[demoAt+1:])
	}
	for _, s := range append([]string{"profiles/common.yaml", "profiles/larkmere-mutual.yaml",
		"--set namespace=larkmere-mutual", "--wait --timeout 10m"}, demosIdentitySets...) {
		if !strings.Contains(log[demoAt], s) {
			t.Errorf("demo install lacks %q: %s", s, log[demoAt])
		}
	}
	if strings.Contains(log[demoAt], "runtimeIdentity") {
		t.Errorf("agents keep native identity: %s", log[demoAt])
	}
	if n := strings.Count(log[demoAt], " -f "); n != 3 {
		t.Errorf("want 3 -f (common, tenant, site overlay), got %d: %s", n, log[demoAt])
	}
}

// What demos.sh passes from the ConfigMap: the cloud identity's ids, and the
// native identity of the two pods that keep it (privacy-api for the Key Vault
// key, the ingest CronJob for Blob).
var demosIdentitySets = []string{
	"--set-string workspace.cloudIdentity.azure.tenantID=tenant-1",
	"--set-string workspace.cloudIdentity.azure.clientID=cid-1",
	`--set-string workspace.privacyIdentity.serviceAccountAnnotations.azure\.workload\.identity/client-id=cid-1`,
	`--set-string workspace.privacyIdentity.serviceAccountAnnotations.azure\.workload\.identity/tenant-id=tenant-1`,
	`--set-string workspace.privacyIdentity.podLabels.azure\.workload\.identity/use=true`,
	`--set-string memory.serviceAccountAnnotations.azure\.workload\.identity/client-id=cid-1`,
	`--set-string memory.serviceAccountAnnotations.azure\.workload\.identity/tenant-id=tenant-1`,
	`--set-string memory.podLabels.azure\.workload\.identity/use=true`,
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
	native := map[string]bool{"ServiceAccount/privacy-identity": true, "ServiceAccount/memory-ingest": true, "CronJob/memory-ingest": true}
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

func TestDemosUsesImagesEnv(t *testing.T) {
	log, out, err := scripttest.Run(t, `printf 'IMAGE_REGISTRY := r.example.com\nIMAGE_TAG := dev-1\n' > "$PWD/../../.images.test.env"; trap 'rm -f "$PWD/../../.images.test.env"' EXIT
export IMAGE_ENV="$PWD/../../.images.test.env"
`+demosScript, tenantEnv("site-full.yaml", nil), demosFixtures())
	if err != nil {
		t.Fatal(err, out)
	}
	found := false
	for _, l := range log {
		if strings.Contains(l, "upgrade --install larkmere-mutual ") {
			found = strings.Contains(l, "--set-string images.registry=r.example.com --set-string images.tag=dev-1")
		}
	}
	if !found {
		t.Errorf("images from .images.env not passed: %v", log)
	}
}

func TestImagesReadsSite(t *testing.T) {
	log, out, err := scripttest.Run(t, `export IMAGE_ENV="$(mktemp -d)/images.env"; export SITE="$PWD/testdata/site-full.yaml"
bash ./images.sh a,ctx-a,a/Dockerfile b,.,b/Dockerfile
cat "$IMAGE_ENV"`, nil, nil)
	if err != nil {
		t.Fatal(err, out)
	}
	if count(log, "az acr build", "--subscription "+testSub, "--registry demoreg", "--image a:dev-") != 1 ||
		count(log, "az acr build", "--registry demoreg", "--image b:dev-") != 1 {
		t.Errorf("builds: %v", log)
	}
	if !strings.Contains(out, "IMAGE_REGISTRY := demoreg.azurecr.io") || !strings.Contains(out, "IMAGE_TAG := dev-") {
		t.Errorf("env file: %q", out)
	}
}

func TestImagesNeedsRegistry(t *testing.T) {
	log, out, err := scripttest.Run(t, `export SITE="$PWD/testdata/site-min.yaml"; bash ./images.sh a,.,a/Dockerfile`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: images.registry is required") {
		t.Errorf("want exit 1 naming images.registry, got %v %q", err, out)
	}
	if len(log) != 0 {
		t.Errorf("no build without a registry: %v", log)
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
