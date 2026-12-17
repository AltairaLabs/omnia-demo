package azure

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

// Deploys run every demo image from the one tag pinned in profiles/common.yaml
// (demoImageTag), not a global IMAGE_TAG: a new image is then one more pin,
// and an install never runs an image from a different build than its
// neighbours by accident. Every omnia-demo image every tenant renders carries
// that tag.
func TestEveryDemoImagePinnedToOneTag(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	root, _ := filepath.Abs("../..")
	common, err := os.ReadFile(filepath.Join(root, profileDir, "common.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^demoImageTag: &demoImageTag (sha-[0-9a-f]{7})$`).FindSubmatch(common)
	if m == nil {
		t.Fatal("profiles/common.yaml has no `demoImageTag: &demoImageTag sha-<7 hex>` line")
	}
	pin := string(m[1])
	img := regexp.MustCompile(`image: "?(ghcr\.io/altairalabs/omnia-demo-[a-z-]+):([^"\s]+)`)
	for _, tenant := range demoTenants {
		for _, im := range img.FindAllStringSubmatch(lintRender(t, root, tenant), -1) {
			if im[2] != pin {
				t.Errorf("%s runs %s:%s, not the pinned %s", tenant, im[1], im[2], pin)
			}
		}
	}
}
