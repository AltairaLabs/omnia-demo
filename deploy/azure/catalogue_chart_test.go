package azure

import (
	"strings"
	"testing"
)

// catalogueFiles renders the chart with the catalogue on and returns the
// ConfigMap's index.html and brand.css.
func catalogueFiles(t *testing.T, sets ...string) (index, css string, docs map[string]map[string]any) {
	t.Helper()
	docs, _ = renderDemoChart(t, append([]string{"catalogue.enabled=true"}, sets...)...)
	cm := docs["ConfigMap/demo-catalogue"]
	if cm == nil {
		t.Fatal("no ConfigMap/demo-catalogue in the render")
	}
	data, _ := cm["data"].(map[string]any)
	index, _ = data["index.html"].(string)
	css, _ = data["brand.css"].(string)
	return index, css, docs
}

var halvernBrand = []string{
	"catalogue.brand.productName=Halvern Cloud",
	"catalogue.brand.logoWordmarkLightUrl=https://x/l.svg",
	"catalogue.brand.logoWordmarkDarkUrl=https://x/d.svg",
	"catalogue.brand.faviconUrl=https://x/f.svg",
	"catalogue.brand.colors.primary=#1F2A44",
	"catalogue.brand.colorsDark.background=#0B1120",
}

// The install brand reaches the page: its colours in brand.css (dark ones
// only inside the dark-scheme block), its name in the title, its lockups and
// its favicon in the HTML.
func TestCatalogueBrandRendered(t *testing.T) {
	index, css, _ := catalogueFiles(t, halvernBrand...)
	if !strings.Contains(css, "--brand-primary: #1F2A44") {
		t.Errorf("brand.css lacks the primary colour:\n%s", css)
	}
	light, dark, ok := strings.Cut(css, "prefers-color-scheme: dark")
	if !ok || !strings.Contains(dark, "--brand-bg: #0B1120") {
		t.Errorf("brand.css lacks the dark background in its dark block:\n%s", css)
	}
	if strings.Contains(light, "#0B1120") {
		t.Errorf("a dark colour leaked into the light scheme:\n%s", css)
	}
	for _, want := range []string{
		"<title>Halvern Cloud demo catalogue</title>",
		`srcset="https://x/d.svg"`,
		`src="https://x/l.svg"`,
		`rel="icon" href="https://x/f.svg"`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
	if strings.Contains(index, "__BRAND_") || strings.Contains(index, "<!--BRAND_LOCKUP-->") {
		t.Error("a brand placeholder survived the render")
	}
}

// With no brand the page is Omnia's: no placeholder left, a text wordmark,
// no favicon link, and a brand.css that sets nothing.
func TestCatalogueNoBrand(t *testing.T) {
	index, css, _ := catalogueFiles(t)
	if strings.Contains(index, "__BRAND_") || strings.Contains(index, "<!--BRAND_LOCKUP-->") {
		t.Error("a brand placeholder survived the render")
	}
	if !strings.Contains(index, "<title>Omnia demo catalogue</title>") {
		t.Error("want the Omnia title with no brand")
	}
	if !strings.Contains(index, `<span class="wordmark">Omnia</span>`) {
		t.Error("want a text wordmark with no brand")
	}
	if strings.Contains(index, `rel="icon"`) {
		t.Error("want no favicon link with no brand")
	}
	if strings.Contains(css, "--brand-") {
		t.Errorf("brand.css sets variables with no brand:\n%s", css)
	}
}

// A brand URL can't break out of its attribute.
func TestCatalogueBrandURLEscaped(t *testing.T) {
	index, _, _ := catalogueFiles(t, `catalogue.brand.faviconUrl=https://x/f.svg?a=1&b="2"`)
	if !strings.Contains(index, `href="https://x/f.svg?a=1&amp;b=&#34;2&#34;"`) {
		t.Errorf("favicon URL not escaped:\n%s", index[:min(len(index), 600)])
	}
}

// The runbooks' shell must reach the page literally: the page is not run
// through tpl.
func TestCatalogueRunbookShellUntouched(t *testing.T) {
	index, _, _ := catalogueFiles(t, halvernBrand...)
	if !strings.Contains(index, `${KUBE_CONTEXT:?set KUBE_CONTEXT to your cluster's context}`) {
		t.Error("runbook shell changed by the render")
	}
}

// nginx serves brand.css beside the page.
func TestCatalogueBrandCSSMounted(t *testing.T) {
	_, out := renderDemoChart(t, "catalogue.enabled=true")
	if !strings.Contains(out, "mountPath: /usr/share/nginx/html/brand.css, subPath: brand.css") {
		t.Errorf("brand.css not mounted")
	}
}
