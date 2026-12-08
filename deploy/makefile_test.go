// Package deploy tests the repository Makefile: how it reads the site file and
// dispatches a cloud step to deploy/<cloud>/<step>.sh. Nothing here touches a
// cluster or a cloud account: the targets run with `make -n`, or fail before
// they run anything.
package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runMake runs make in dir with args and returns its combined output.
func runMake(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("make", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestMakeOldSiteSaysMove(t *testing.T) {
	// make cannot cope with a space in a path, so build the root under testdata.
	root, err := os.MkdirTemp("testdata", "oldsite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	mk, err := os.ReadFile("../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Makefile"), mk, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "deploy", "azure"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "deploy", "azure", "site.yaml"), []byte("kubeContext: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runMake(t, root, "-n", "tenant", "WS=x")
	if err == nil || !strings.Contains(out, "move deploy/azure/site.yaml to deploy/site.yaml") {
		t.Errorf("want a move message, got %v %q", err, out)
	}
}

func TestMakeUnknownCloudStepFails(t *testing.T) {
	site := "deploy/testdata/site-aws.yaml"
	out, err := runMake(t, "..", "tenant", "WS=x", "SITE="+site)
	if err == nil || !strings.Contains(out, "tenant is not available on cloud aws (no deploy/aws/tenant.sh)") {
		t.Errorf("want the missing-script error, got %v %q", err, out)
	}
}

func TestMakeTenantDispatches(t *testing.T) {
	site := "deploy/testdata/site-azure.yaml"
	out, err := runMake(t, "..", "-n", "tenant", "WS=larkmere-mutual", "SITE="+site)
	if err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out, "deploy/azure/tenant.sh larkmere-mutual") {
		t.Errorf("tenant did not dispatch to deploy/azure: %q", out)
	}
	out, err = runMake(t, "..", "-n", "tenant-remove", "WS=larkmere-mutual", "SITE="+site)
	if err != nil || !strings.Contains(out, "deploy/azure/tenant.sh --remove larkmere-mutual") {
		t.Errorf("tenant-remove: %v %q", err, out)
	}
}

func TestMakeNeutralTargetsNeedNoCloudBlock(t *testing.T) {
	site := "deploy/testdata/site-aws.yaml" // only cloud, kubeContext, dashboardHost
	for _, target := range []string{"canary-status", "smoke"} {
		out, err := runMake(t, "..", "-n", target, "SITE="+site)
		if err != nil {
			t.Fatalf("%s: %v %q", target, err, out)
		}
		if !strings.Contains(out, "--context ctx-a") && !strings.Contains(out, "KUBE_CONTEXT=ctx-a") {
			t.Errorf("%s does not name the site's context: %q", target, out)
		}
	}
}

// The agents run on the Workspace cloud identity, so a deleted agent leaves no
// cloud trust behind: build-loop-reset is cluster work only, on any cloud.
func TestMakeBuildLoopResetHasNoIdentityStep(t *testing.T) {
	out, err := runMake(t, "..", "-n", "build-loop-reset", "SITE=deploy/testdata/site-aws.yaml")
	if err != nil {
		t.Fatal(err, out)
	}
	if strings.Contains(out, "identity") {
		t.Errorf("build-loop-reset still runs an identity step: %q", out)
	}
	if !strings.Contains(out, "--context ctx-a") || !strings.Contains(out, "delete agentruntime") {
		t.Errorf("build-loop-reset recipe: %q", out)
	}
}

// The tenant install, the builder and the Omnia values are the same scripts on
// every cloud (deploy/lib), answered by the cloud's hooks.sh; a cloud without
// one fails naming it.
func TestMakeNeutralStepsNeedHooks(t *testing.T) {
	site := "deploy/testdata/site-aws.yaml"
	for _, target := range []string{"demos", "builder", "omnia-values", "lint"} {
		out, err := runMake(t, "..", target, "SITE="+site)
		if err == nil || !strings.Contains(out, "cloud aws has no deploy/aws/hooks.sh") {
			t.Errorf("%s: want the missing-hooks error, got %v %q", target, err, out)
		}
	}
}

func TestMakeNeutralStepsRunLib(t *testing.T) {
	site := "deploy/testdata/site-azure.yaml"
	for target, want := range map[string]string{
		"demos":        "deploy/lib/demos.sh",
		"builder":      "deploy/lib/builder.sh halvern-partners llm-mini",
		"omnia-values": "deploy/lib/omnia-values.sh",
		"lint":         "deploy/lib/site-values.sh",
	} {
		out, err := runMake(t, "..", "-n", target, "SITE="+site)
		if err != nil {
			t.Fatalf("%s: %v %q", target, err, out)
		}
		if !strings.Contains(out, want) || strings.Contains(out, "deploy/azure/"+strings.TrimPrefix(want, "deploy/lib/")) {
			t.Errorf("%s does not run %s: %q", target, want, out)
		}
	}
}

// IMAGE_REGISTRY and IMAGE_TAG reach demos.sh, which turns them into
// --set-string for helm (tested in deploy/lib); `make images` is gone.
func TestMakeDemosPassesImageOverride(t *testing.T) {
	out, err := runMake(t, "..", "-n", "demos", "SITE=deploy/testdata/site-azure.yaml",
		"IMAGE_REGISTRY=r.example.com", "IMAGE_TAG=dev-1")
	if err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out, "IMAGE_REGISTRY=r.example.com IMAGE_TAG=dev-1 deploy/lib/demos.sh") {
		t.Errorf("override not passed to demos.sh: %q", out)
	}
	if _, err := runMake(t, "..", "-n", "images", "SITE=deploy/testdata/site-azure.yaml"); err == nil {
		t.Error("make images should no longer exist")
	}
}
