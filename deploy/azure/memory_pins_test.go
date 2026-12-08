package azure

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A memory tenant rendered with the profiles' pins alone (make demos without
// IMAGE_REGISTRY/IMAGE_TAG) runs the ingest and the intranet it crawls from
// one explicit build: both images carry the same tag, and it is not the
// chart's appVersion, which does not exist until a release.
func TestMemoryTenantPinsIngestAndIntranetTogether(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	root, _ := filepath.Abs("../..")
	chart, err := os.ReadFile(filepath.Join(demoChart, "Chart.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^appVersion:\s*"?([^"\s]+)"?`).FindSubmatch(chart)
	if m == nil {
		t.Fatal("Chart.yaml has no appVersion")
	}
	appVersion := string(m[1])
	tagOf := func(image string) string {
		i := strings.LastIndex(image, ":")
		if i < 0 {
			return ""
		}
		return image[i+1:]
	}
	memoryTenants := 0
	for _, tenant := range demoTenants {
		d := decodeDocs(t, lintRender(t, root, tenant))
		cj := d["CronJob/memory-ingest"]
		if cj == nil {
			continue
		}
		memoryTenants++
		ingest, _ := at(cj, "spec", "jobTemplate", "spec", "template", "spec", "containers", 0, "image").(string)
		intranet, _ := at(d["Deployment/intranet"], "spec", "template", "spec", "containers", 0, "image").(string)
		it, nt := tagOf(ingest), tagOf(intranet)
		if it == "" || nt == "" || it != nt {
			t.Errorf("%s: ingest %q and intranet %q must carry the same explicit tag", tenant, ingest, intranet)
		}
		if it == appVersion {
			t.Errorf("%s: ingest tag %q is the chart's appVersion, not a published build", tenant, it)
		}
	}
	if memoryTenants == 0 {
		t.Fatal("no tenant renders memory-ingest: the test checks nothing")
	}
}
