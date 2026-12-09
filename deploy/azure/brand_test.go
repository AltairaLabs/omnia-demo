package azure

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

// rawBase is where a Workspace's logo URLs point: the public repo on main.
const rawBase = "https://raw.githubusercontent.com/AltairaLabs/omnia-demo/main/"

// brandYq runs a yq expression over a file from the repo root.
func brandYq(t *testing.T, expr, file string) string {
	t.Helper()
	_, out, err := scripttest.Run(t, `yq e '`+expr+`' '`+file+`'`, nil, nil)
	if err != nil {
		t.Fatal(err, out)
	}
	return strings.TrimSpace(out)
}

// brandFiles lists profiles/*.yaml and brands/*.yaml (the latter may not exist).
func brandFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, dir := range []string{"profiles", "brands"} {
		m, err := filepath.Glob(filepath.Join("..", "..", dir, "*.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	return files
}

func TestBrandLogosExist(t *testing.T) {
	for _, f := range brandFiles(t) {
		out := brandYq(t, `[.. | select(tag == "!!str") | select(test("^`+rawBase+`"))] | .[]`, f)
		for _, url := range strings.Fields(out) {
			rel := strings.TrimPrefix(url, rawBase)
			if _, err := os.Stat(filepath.Join("..", "..", rel)); err != nil {
				t.Errorf("%s: %s points at %s, which is missing: %v", f, url, rel, err)
			}
		}
	}
}

func TestBrandedProfilesSetAllLogos(t *testing.T) {
	var branded []string
	fields := []string{"productName", "logoDarkUrl", "logoLightUrl", "logoWordmarkDarkUrl", "logoWordmarkLightUrl", "faviconUrl"}
	m, err := filepath.Glob(filepath.Join("..", "..", "profiles", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range m {
		if brandYq(t, `.workspace.branding | tag`, f) == "!!null" {
			continue
		}
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		branded = append(branded, name)
		for _, k := range fields {
			v := brandYq(t, `.workspace.branding.`+k+` // ""`, f)
			if v == "" {
				t.Errorf("%s: workspace.branding.%s is empty", name, k)
			}
		}
	}
	sort.Strings(branded)
	want := "halvern-partners,larkmere-mutual,wrenmoor-energy"
	if got := strings.Join(branded, ","); got != want {
		t.Errorf("branded profiles: got %s want %s", got, want)
	}
}
