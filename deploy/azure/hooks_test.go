package azure

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

// hooksScript sources lib.sh and Azure's hooks.sh against a site fixture.
const hooksScript = `export SITE="$PWD/testdata/${SITEFILE}"; source ../lib/lib.sh; source_cloud_hooks
`

// cloud_kms_values: the Poppy account tools' key is in the site's Key Vault.
func TestHooksKMSVaultURL(t *testing.T) {
	_, out, err := scripttest.Run(t, hooksScript+`cloud_kms_values larkmere-mutual`, siteEnv("site-full.yaml"), nil)
	if err != nil {
		t.Fatal(err, out)
	}
	if out != "poppy:\n  account:\n    encryption:\n      vaultURL: https://kv-demo.vault.azure.net/\n" {
		t.Errorf("cloud_kms_values = %q", out)
	}
	// Through site-values.sh, inside the Company's one poppy block.
	ov, err := siteValues(t, "testdata/site-full.yaml", "larkmere-mutual")
	if err != nil || !strings.Contains(ov, "vaultURL: https://kv-demo.vault.azure.net/") || strings.Count(ov, "\npoppy:") != 1 {
		t.Errorf("overlay: %v\n%s", err, ov)
	}
}

func TestHooksKMSNeedsKeyVault(t *testing.T) {
	_, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e 'del(.azure.keyVault.name)' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ../lib/site-values.sh larkmere-mutual`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: azure.keyVault.name is required") || strings.Contains(out, "roleBindings") {
		t.Errorf("want exit 1 naming azure.keyVault.name before any output, got %v %q", err, out)
	}
}

// wantTenantValues is cloud_tenant_values for demosFixtures' ConfigMap: the
// cloud identity's ids, and the native identity of the two pods that keep it
// (privacy-api for the Key Vault key, the ingest CronJob for Blob).
const wantTenantValues = `workspace:
  cloudIdentity:
    azure:
      tenantID: "tenant-1"
      clientID: "cid-1"
  privacyIdentity:
    serviceAccountAnnotations:
      azure.workload.identity/client-id: "cid-1"
      azure.workload.identity/tenant-id: "tenant-1"
    podLabels:
      azure.workload.identity/use: "true"
memory:
  serviceAccountAnnotations:
    azure.workload.identity/client-id: "cid-1"
    azure.workload.identity/tenant-id: "tenant-1"
  podLabels:
    azure.workload.identity/use: "true"
`

func TestTenantValuesFromConfigMap(t *testing.T) {
	log, out, err := scripttest.Run(t, hooksScript+`cloud_tenant_values larkmere-mutual`, siteEnv("site-full.yaml"), demosFixtures())
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	assertNoWrites(t, log)
	if out != wantTenantValues {
		t.Errorf("cloud_tenant_values =\n%s\nwant\n%s", out, wantTenantValues)
	}
}

// In a dry run tenant.sh wrote no ConfigMap, so placeholders stand in.
func TestTenantValuesDryRun(t *testing.T) {
	log, out, err := scripttest.Run(t, hooksScript+`cloud_tenant_values larkmere-mutual`, map[string]string{
		"SITEFILE": "site-full.yaml", "DRY_RUN": "1",
	}, nil)
	if err != nil {
		t.Fatal(err, out)
	}
	if len(log) != 0 || !strings.Contains(out, `clientID: "<client-id>"`) || !strings.Contains(out, `azure.workload.identity/use: "true"`) {
		t.Errorf("dry run: log %v out %q", log, out)
	}
}

func TestTenantValuesNeedNativeIdentity(t *testing.T) {
	fx := demosFixtures()
	fx["*nativeIdentity*"] = ""
	_, out, err := scripttest.Run(t, hooksScript+`cloud_tenant_values larkmere-mutual`, siteEnv("site-full.yaml"), fx)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "nativeIdentity") {
		t.Errorf("want exit 1 naming nativeIdentity, got %v %q", err, out)
	}
}

// The values demos.sh passes with -f (cloud_tenant_values) render the tenant
// exactly as make lint's --set-string identity does: with the lint ids, the
// golden render.
func TestTenantValuesRenderAsLint(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	root, _ := filepath.Abs("../..")
	for _, tenant := range []string{"larkmere-mutual", "halvern-research"} {
		fx := demosFixtures()
		fx["*cloudIdentity*"] = "azure:\n  clientID: lint\n  tenantID: lint\n"
		fx["*nativeIdentity*"] = "podLabels:\n  azure.workload.identity/use: \"true\"\nserviceAccountAnnotations:\n" +
			"  azure.workload.identity/client-id: lint\n  azure.workload.identity/tenant-id: lint\n"
		_, vals, err := scripttest.Run(t, hooksScript+`cloud_tenant_values `+tenant, siteEnv("site-full.yaml"), fx)
		if err != nil {
			t.Fatal(err, vals)
		}
		ov, err := siteValues(t, goldenSite, tenant)
		if err != nil {
			t.Fatal(err, ov)
		}
		dir := t.TempDir()
		ovf, vf := filepath.Join(dir, "overlay.yaml"), filepath.Join(dir, "tenant.yaml")
		if err := os.WriteFile(ovf, []byte(ov), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(vf, []byte(vals), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := exec.Command("helm", "template", tenant, filepath.Join(root, "charts/omnia-demo"),
			"-f", filepath.Join(root, profileDir, "common.yaml"),
			"-f", filepath.Join(root, profileDir, tenant+".yaml"),
			"-f", ovf, "--set", "namespace="+tenant, "-f", vf).CombinedOutput()
		if err != nil {
			t.Fatalf("helm template %s: %v\n%s", tenant, err, got)
		}
		checkGolden(t, tenant+".yaml", string(got))
	}
}

// The builder's chart, then Azure's cloud_before_chart: identity.sh federates
// the workspace's cloud identity, and nothing is pruned.
func TestBuilderFederatesOnly(t *testing.T) {
	log, out, err := scripttest.Run(t, `export SITE="$PWD/testdata/site-full.yaml"; bash ../lib/builder.sh larkmere-mutual llm-mini`,
		nil, identityFixtures(creds("a-facade"), nativeSA))
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	if len(log) == 0 || !strings.HasPrefix(log[0], "helm --kube-context kind-demo upgrade --install arena-builder ") {
		t.Fatalf("helm call should be first: %v", log)
	}
	if count(log[1:], "federated-credential create", "--subject system:serviceaccount:larkmere-mutual:omnia-identity-models ") != 1 ||
		count(log, "federated-credential create", "facade") != 0 {
		t.Errorf("identity did not run after the install: %v", log)
	}
	if count(log, "delete") != 0 || count(log, "annotate") != 0 {
		t.Errorf("the builder pruned: %v", log)
	}
}
