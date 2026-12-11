package lib

import (
	"os/exec"
	"testing"
)

// The operator demo's prep and reset exist.
func TestOperatorDemoMakeTargetsExist(t *testing.T) {
	for _, target := range []string{"operator-demo-prep", "operator-demo-reset"} {
		out, err := exec.Command("make", "-n", "-C", "../..", "SITE=deploy/azure/testdata/site-full.yaml", target).CombinedOutput()
		if err != nil {
			t.Errorf("make %s: %v\n%s", target, err, out)
		}
	}
}

// The Azure Blob memory path is gone, with no aliases: the intranet and its
// ingest come with `make demos`, so there is nothing to run for memory.
func TestRemovedMemoryTargetsAreUnknown(t *testing.T) {
	for _, target := range []string{"memory", "storage", "azure-storage"} {
		out, err := exec.Command("make", "-n", "-C", "../..", target).CombinedOutput()
		if err == nil {
			t.Errorf("make %s still exists:\n%s", target, out)
		}
	}
}
