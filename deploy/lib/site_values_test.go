package lib

import (
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

// siteValues runs site-values.sh for tenant on the fake cloud, with the site
// edited by edit ("." for none). It returns the combined output.
func siteValues(t *testing.T, edit, tenant string) (log []string, out string, err error) {
	t.Helper()
	return scripttest.Run(t, inTree(edit, `bash ./site-values.sh `+tenant), nil, nil)
}

func mustSiteValues(t *testing.T, tenant string) string {
	t.Helper()
	_, out, err := siteValues(t, ".", tenant)
	if err != nil {
		t.Fatal(err, out)
	}
	return out
}

func TestSiteValuesLarkmere(t *testing.T) {
	out := mustSiteValues(t, "larkmere-mutual")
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
		"gatewayName: omnia",
		"gatewayNamespace: omnia",
		"gatewaySectionName: https",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("overlay lacks %q:\n%s", want, out)
		}
	}
}

// A Poppy Company's KMS values are the cloud's (cloud_kms_values), merged into
// its poppy block: one poppy key, the account's audience beside the key's URL.
func TestSiteValuesKMSFromTheCloud(t *testing.T) {
	for _, tenant := range []string{"larkmere-mutual", "wrenmoor-energy"} {
		log, out, err := siteValues(t, ".", tenant)
		if err != nil {
			t.Fatal(err, out)
		}
		if indexOf(log, "hook cloud_kms_values "+tenant) < 0 {
			t.Errorf("%s: cloud_kms_values not called: %v", tenant, log)
		}
		if strings.Count(out, "\npoppy:") != 1 || !strings.Contains(out, "account:\n    audience: ") ||
			!strings.Contains(out, "encryption:\n      vaultURL: https://kms.example.com/") {
			t.Errorf("%s: want one poppy block with the cloud's vaultURL:\n%s", tenant, out)
		}
	}
	for _, tenant := range []string{"ellens-assistant", "halvern-partners", "halvern-research"} {
		log, out, err := siteValues(t, ".", tenant)
		if err != nil || indexOf(log, "cloud_kms_values") >= 0 || strings.Contains(out, "vaultURL") {
			t.Errorf("%s is no Poppy Company, so no KMS: %v %v\n%s", tenant, err, log, out)
		}
	}
}

// A failing KMS hook (a missing site field) stops the script before it prints.
func TestSiteValuesKMSFailureStops(t *testing.T) {
	_, out, err := scripttest.Run(t, inTree(".", `bash ./site-values.sh larkmere-mutual`), map[string]string{"FAKE_HOOK_FAIL": "cloud_kms_values"}, nil)
	if scripttest.ExitCode(err) != 1 || strings.Contains(out, "roleBindings") {
		t.Errorf("want exit 1 and nothing printed, got %v %q", err, out)
	}
}

func TestSiteValuesEllensAndHalvern(t *testing.T) {
	out := mustSiteValues(t, "ellens-assistant")
	for _, want := range []string{"host: assistant.demo.example.com", "larkmere.demo.example.com", "wrenmoor.demo.example.com"} {
		if !strings.Contains(out, want) {
			t.Errorf("ellens overlay lacks %q:\n%s", want, out)
		}
	}
	out = mustSiteValues(t, "halvern-partners")
	for _, want := range []string{"name: omnia", "namespace: omnia", "dashboard.demo.example.com"} {
		if !strings.Contains(out, want) {
			t.Errorf("halvern overlay lacks %q:\n%s", want, out)
		}
	}
	out = mustSiteValues(t, "halvern-research")
	if strings.Contains(out, "poppy") || strings.Contains(out, "catalogue") {
		t.Errorf("research gets only the owners:\n%s", out)
	}
}

func TestSiteValuesMissingFieldNamesIt(t *testing.T) {
	for _, c := range []struct{ del, tenant, field string }{
		{"del(.ownerGroups)", "halvern-research", "ownerGroups"},
		{"del(.dns.zone)", "larkmere-mutual", "dns.zone"},
		{"del(.poppy.upstream.issuer)", "larkmere-mutual", "poppy.upstream.issuer"},
		{"del(.poppy.companies.larkmere-mutual.clientID)", "larkmere-mutual", "poppy.companies.larkmere-mutual.clientID"},
		{"del(.dashboardHost)", "halvern-partners", "dashboardHost"},
		{"del(.gateway.name)", "halvern-partners", "gateway.name"},
	} {
		_, out, err := siteValues(t, c.del, c.tenant)
		if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: "+c.field+" is required") {
			t.Errorf("%s: want exit 1 naming %s, got %v %q", c.del, c.field, err, out)
		}
	}
}

// Isolation is on by default (charts/omnia-demo/values.yaml), and the chart
// refuses an isolated workspace without postgres.cidr. site-values.sh says so
// first, before any hook runs, so demos.sh stops before its first write.
func TestSiteValuesPostgresCIDRRequiredWhenIsolated(t *testing.T) {
	for _, tenant := range []string{"larkmere-mutual", "halvern-research"} {
		log, out, err := siteValues(t, `del(.postgres)`, tenant)
		if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: postgres.cidr is required") ||
			strings.Contains(out, "roleBindings") {
			t.Errorf("%s: want exit 1 naming postgres.cidr, got %v %q", tenant, err, out)
		}
		if len(log) != 0 {
			t.Errorf("%s: nothing runs before the check: %v", tenant, log)
		}
	}
	if out := mustSiteValues(t, "larkmere-mutual"); !strings.Contains(out, "postgresCIDR: 10.0.4.0/28") {
		t.Errorf("postgres.cidr not wired:\n%s", out)
	}
}

// A tenant whose profile turns isolation off does not need the subnet.
func TestSiteValuesPostgresCIDROptionalWhenNotIsolated(t *testing.T) {
	_, out, err := scripttest.Run(t, inTree(`del(.postgres)`,
		`p="$(mktemp -d)"; cp ../../profiles/*.yaml "$p/"; printf 'workspace:\n  networkPolicy:\n    isolate: false\n' >> "$p/halvern-research.yaml"
PROFILE_DIR="$p" bash ./site-values.sh halvern-research`), nil, nil)
	if err != nil || strings.Contains(out, "postgresCIDR") {
		t.Errorf("not isolated, no subnet needed: %v\n%s", err, out)
	}
}

func TestSiteValuesNeedsCloudHooks(t *testing.T) {
	_, out, err := scripttest.Run(t, `export SITE="$PWD/testdata/site-min.yaml"; bash ./site-values.sh halvern-research`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "cloud other has no deploy/other/hooks.sh") || strings.Contains(out, "roleBindings") {
		t.Errorf("want exit 1 naming deploy/other/hooks.sh, got %v %q", err, out)
	}
}

// --- guardrail, client Secret names, gateway section -----------------------

func TestSiteValuesGuardrailFromSite(t *testing.T) {
	edit := `.guardrail = {"clusterSecretStore": "store-x", "key": "gw-key"}`
	_, out, err := siteValues(t, edit, "larkmere-mutual")
	if err != nil {
		t.Fatal(err, out)
	}
	for _, want := range []string{"guardrail:", "enabled: true", "clusterSecretStore: store-x", "keyVaultSecret: gw-key"} {
		if !strings.Contains(out, want) {
			t.Errorf("overlay lacks %q:\n%s", want, out)
		}
	}
	// Only the member assistant's tenant has the guardrail.
	_, out, err = siteValues(t, edit, "wrenmoor-energy")
	if err != nil || strings.Contains(out, "guardrail") {
		t.Errorf("wrenmoor must not get the guardrail: %v\n%s", err, out)
	}
}

func TestSiteValuesNoGuardrailBlockNoGuardrail(t *testing.T) {
	_, out, err := siteValues(t, `del(.guardrail)`, "larkmere-mutual")
	if err != nil {
		t.Fatal(err, out)
	}
	if strings.Contains(out, "guardrail") {
		t.Errorf("no guardrail block, no guardrail:\n%s", out)
	}
}

func TestSiteValuesGuardrailNeedsItsFields(t *testing.T) {
	_, out, err := siteValues(t, `.guardrail = {"clusterSecretStore": "store-x"}`, "larkmere-mutual")
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: guardrail.key is required") {
		t.Errorf("want exit 1 naming guardrail.key, got %v %q", err, out)
	}
}

func TestSiteValuesClientSecretNameFromSite(t *testing.T) {
	if out := mustSiteValues(t, "larkmere-mutual"); !strings.Contains(out, "clientSecretRef: larkmere-upstream") {
		t.Errorf("clientSecretName not wired:\n%s", out)
	}
	if out := mustSiteValues(t, "wrenmoor-energy"); !strings.Contains(out, "clientSecretRef: wrenmoor-upstream") {
		t.Errorf("wrenmoor:\n%s", out)
	}
	// Unset, the profile's own name stands: nothing is emitted.
	_, out, err := siteValues(t, `del(.poppy.companies.larkmere-mutual.clientSecretName)`, "larkmere-mutual")
	if err != nil || strings.Contains(out, "clientSecretRef") {
		t.Errorf("no site value, nothing emitted: %v\n%s", err, out)
	}
}

func TestSiteValuesNeedsGatewaySectionName(t *testing.T) {
	for _, tenant := range []string{"larkmere-mutual", "wrenmoor-energy", "ellens-assistant", "halvern-partners"} {
		_, out, err := siteValues(t, `del(.gateway.sectionName)`, tenant)
		if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: gateway.sectionName is required") {
			t.Errorf("%s: want exit 1 naming gateway.sectionName, got %v %q", tenant, err, out)
		}
	}
}

// --- memory: nothing from the site or the cloud ----------------------------

// memory.enabled comes from the tenant's profile alone: the chart crawls an
// in-cluster intranet and needs nothing from the site or the cloud for it.
func TestSiteValuesEmitsNothingForMemory(t *testing.T) {
	for _, tenant := range []string{"larkmere-mutual", "wrenmoor-energy"} {
		log, out, err := siteValues(t, ".", tenant)
		if err != nil {
			t.Fatal(err, out)
		}
		if indexOf(log, "cloud_memory_values") >= 0 {
			t.Errorf("%s: a memory hook was called: %v", tenant, log)
		}
		if strings.Contains(out, "memory") || strings.Contains(out, "blob") || strings.Contains(out, "accountURL") {
			t.Errorf("%s: the overlay carries memory or Blob keys:\n%s", tenant, out)
		}
	}
}

func TestSiteValuesMemoryUntouchedForTenantsWithoutMemory(t *testing.T) {
	for _, tenant := range []string{"ellens-assistant", "halvern-partners", "halvern-research"} {
		log, out, err := siteValues(t, ".", tenant)
		if err != nil {
			t.Fatal(err, out)
		}
		if strings.Contains(out, "memory") || indexOf(log, "cloud_memory_values") >= 0 {
			t.Errorf("%s has no memory in its profile, so none in its overlay:\n%s", tenant, out)
		}
	}
}

// The catalogue follows the install brand: site.yaml's installBrand file's
// dashboard.branding reaches the halvern-partners release as catalogue.brand.
func TestSiteValuesCatalogueBrand(t *testing.T) {
	_, out, err := siteValues(t, `.installBrand = "brands/halvern-cloud.yaml"`, "halvern-partners")
	if err != nil {
		t.Fatal(err, out)
	}
	for _, want := range []string{"catalogue:", "  brand:", `productName: "Halvern Cloud"`, "halvern-cloud-lockup.svg", `primary: "#1F2A44"`} {
		if !strings.Contains(out, want) {
			t.Errorf("overlay lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "links:") {
		t.Errorf("the page uses no links; want them dropped:\n%s", out)
	}
	_, out, err = siteValues(t, `.installBrand = "brands/halvern-cloud.yaml"`, "larkmere-mutual")
	if err != nil || strings.Contains(out, "catalogue") {
		t.Errorf("only the catalogue's tenant gets the brand: %v\n%s", err, out)
	}
}

func TestSiteValuesCatalogueNoBrand(t *testing.T) {
	if out := mustSiteValues(t, "halvern-partners"); strings.Contains(out, "brand:") {
		t.Errorf("no installBrand, no catalogue brand:\n%s", out)
	}
}

func TestSiteValuesCatalogueBrandMissing(t *testing.T) {
	_, out, err := siteValues(t, `.installBrand = "brands/nope.yaml"`, "halvern-partners")
	if err == nil || !strings.Contains(out, "installBrand brands/nope.yaml does not exist") {
		t.Errorf("want a missing brand file refused, got %v:\n%s", err, out)
	}
}
