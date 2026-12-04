package azure

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// go test ./deploy/azure -run Golden -update rewrites testdata/golden.
var update = flag.Bool("update", false, "rewrite the golden renders in testdata/golden")

// goldenSite is the site every golden render is built from: the one CI lints.
const goldenSite = "testdata/site-full.yaml"

// profileDir is where the tenant profiles live, from the repo root.
const profileDir = "profiles"

// lintIdentitySets are the identity values `make lint` passes, in the shape
// demos.sh passes them from the omnia-workspace ConfigMap: the Workspace cloud
// identity's ids, and the native identity privacy-api and the ingest CronJob
// keep.
var lintIdentitySets = []string{
	"workspace.cloudIdentity.azure.tenantID=lint",
	"workspace.cloudIdentity.azure.clientID=lint",
	`workspace.privacyIdentity.serviceAccountAnnotations.azure\.workload\.identity/client-id=lint`,
	`workspace.privacyIdentity.serviceAccountAnnotations.azure\.workload\.identity/tenant-id=lint`,
	`workspace.privacyIdentity.podLabels.azure\.workload\.identity/use=true`,
	`memory.serviceAccountAnnotations.azure\.workload\.identity/client-id=lint`,
	`memory.serviceAccountAnnotations.azure\.workload\.identity/tenant-id=lint`,
	`memory.podLabels.azure\.workload\.identity/use=true`,
}

// TestLintPassesTheSameIdentity holds the Makefile's lint to the same values.
func TestLintPassesTheSameIdentity(t *testing.T) {
	mk, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range lintIdentitySets {
		if !strings.Contains(string(mk), `--set-string "`+s+`"`) {
			t.Errorf("make lint does not pass %q", s)
		}
	}
	if strings.Contains(string(mk), "runtimeIdentity") {
		t.Error("make lint still passes runtimeIdentity")
	}
}

// lintRender renders a tenant exactly as `make lint` does: the demo chart with
// the common profile, the tenant's profile, site-values.sh's overlay and the
// same --set flags.
func lintRender(t *testing.T, root, tenant string) string {
	t.Helper()
	ov, err := siteValues(t, goldenSite, tenant)
	if err != nil {
		t.Fatal(err, ov)
	}
	f := filepath.Join(t.TempDir(), "overlay.yaml")
	if err := os.WriteFile(f, []byte(ov), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"template", tenant, filepath.Join(root, "charts/omnia-demo"),
		"-f", filepath.Join(root, profileDir, "common.yaml"),
		"-f", filepath.Join(root, profileDir, tenant+".yaml"),
		"-f", f,
		"--set", "namespace=" + tenant}
	for _, s := range lintIdentitySets {
		args = append(args, "--set-string", s)
	}
	out, err := exec.Command("helm", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template %s: %v\n%s", tenant, err, out)
	}
	return string(out)
}

// workspaceRender renders the omnia-workspace chart for a tenant with the
// values tenant.sh --values produces from the golden site.
func workspaceRender(t *testing.T, root, tenant string) string {
	t.Helper()
	site, err := filepath.Abs(goldenSite)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "./tenant.sh", "--values", tenant, "cid-1", "tenant-1")
	cmd.Env = append(os.Environ(), "SITE="+site)
	vals, err := cmd.Output()
	if err != nil {
		t.Fatalf("tenant.sh --values %s: %v", tenant, err)
	}
	f := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(f, vals, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("helm", "template", "workspace-"+tenant, filepath.Join(root, "charts/omnia-workspace"),
		"--namespace", "omnia", "-f", f).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template workspace-%s: %v\n%s", tenant, err, out)
	}
	return maskRedisPassword(string(out))
}

// The chart generates the workspace Redis password on first install (it keeps
// the live one through lookup), so a render carries a fresh one every time.
var (
	redisPasswordRE = regexp.MustCompile(`(password: )"[A-Za-z0-9]+"`)
	redisURLRE      = regexp.MustCompile(`redis://:[A-Za-z0-9]+@`)
	redisSumRE      = regexp.MustCompile(`(checksum/password: )[0-9a-f]+`)
)

func maskRedisPassword(s string) string {
	s = redisPasswordRE.ReplaceAllString(s, `${1}"<generated>"`)
	s = redisURLRE.ReplaceAllString(s, "redis://:<generated>@")
	return redisSumRE.ReplaceAllString(s, "${1}<generated>")
}

// TestRenderedTenantsGolden holds every tenant's render, and its workspace
// chart's render, to the committed files in testdata/golden. A change to a
// chart, a profile or the deploy scripts that moves a render shows up here as
// a diff to review; -update rewrites the files once it is intended.
func TestRenderedTenantsGolden(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, tenant := range demoTenants {
		t.Run(tenant, func(t *testing.T) {
			checkGolden(t, tenant+".yaml", lintRender(t, root, tenant))
			checkGolden(t, "workspace-"+tenant+".yaml", workspaceRender(t, root, tenant))
		})
	}
}

func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata/golden", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (go test -run Golden -update writes it)", err)
	}
	if string(want) == got {
		return
	}
	gf := filepath.Join(t.TempDir(), "got")
	_ = os.WriteFile(gf, []byte(got), 0o644)
	d, _ := exec.Command("diff", "-u", path, gf).CombinedOutput()
	t.Errorf("%s differs from the render (go test -run Golden -update rewrites it):\n%s", path, d)
}
