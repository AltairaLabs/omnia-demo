package azure

import (
	"html"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const cataloguePage = "../../charts/omnia-demo/files/catalogue/index.html"

var matrixColumns = []string{
	"Policy &amp; guardrails", "Identity &amp; consent", "Privacy &amp; data rights",
	"Memory &amp; knowledge", "Evaluation &amp; rollout", "Cost control",
	"Agents &amp; integration", "Build &amp; ship",
}

func readCataloguePage(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(cataloguePage)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Every demo card has exactly one matrix row pointing at it, and every row
// points at a card: a demo can't be added to one and forgotten in the other.
func TestCatalogueMatrixMatchesCards(t *testing.T) {
	page := readCataloguePage(t)
	start := strings.Index(page, `<section id="matrix"`)
	if start < 0 {
		t.Fatal("no matrix section")
	}
	matrix, _, _ := strings.Cut(page[start:], "</section>")

	cards := map[string]int{}
	for _, m := range regexp.MustCompile(`<article class="demo[^"]*" id="(demo-[a-z0-9-]+)"`).FindAllStringSubmatch(page, -1) {
		cards[m[1]]++
	}
	rows := map[string]int{}
	for _, m := range regexp.MustCompile(`href="#(demo-[a-z0-9-]+)"`).FindAllStringSubmatch(matrix, -1) {
		rows[m[1]]++
	}
	if len(cards) != 20 {
		t.Errorf("want 20 demo cards, got %d", len(cards))
	}
	for id, n := range cards {
		if n != 1 {
			t.Errorf("card id %s appears %d times", id, n)
		}
		if rows[id] != 1 {
			t.Errorf("card %s has %d matrix rows, want 1", id, rows[id])
		}
	}
	for id := range rows {
		if cards[id] == 0 {
			t.Errorf("matrix row %s has no card", id)
		}
	}
}

// The matrix's columns, in the spec's order.
func TestCatalogueMatrixColumns(t *testing.T) {
	page := readCataloguePage(t)
	head := page[strings.Index(page, `<section id="matrix"`):]
	head = head[:strings.Index(head, "</thead>")]
	at := 0
	for _, col := range matrixColumns {
		i := strings.Index(head[at:], col)
		if i < 0 {
			t.Fatalf("matrix header lacks %q after position %d", col, at)
		}
		at += i + len(col)
	}
}

// Static, public-safe and with the deep links people already have.
func TestCataloguePageRules(t *testing.T) {
	page := readCataloguePage(t)
	if strings.Contains(page, "<script") {
		t.Error("the page must stay static: no <script>")
	}
	if strings.Contains(strings.ToLower(page), "freshfood") {
		t.Error("a prospect's name is on the page")
	}
	for _, id := range []string{"larkmere-mutual", "wrenmoor-energy", "halvern-partners", "ellens-assistant", "before-you-start"} {
		if !strings.Contains(page, `id="`+id+`"`) {
			t.Errorf("deep link #%s is gone", id)
		}
	}
	for _, marker := range []string{"__BRAND_NAME__", "<!--BRAND_LOCKUP-->", `<link rel="icon" href="__BRAND_FAVICON__">`, `href="brand.css"`} {
		if !strings.Contains(page, marker) {
			t.Errorf("brand marker %q is gone", marker)
		}
	}
}

var tenantIDs = []string{"larkmere-mutual", "wrenmoor-energy", "halvern-partners", "ellens-assistant"}

// The tenants sit behind tabs, one per tenant in page order, each tab showing
// the tenant's mark and each tenant's heading its logo. The tabs are links to
// the tenant sections, so they work without script and old #tenant links
// still open the right tab.
func TestCatalogueTenantTabs(t *testing.T) {
	page := readCataloguePage(t)
	start := strings.Index(page, `<nav class="tabs"`)
	if start < 0 {
		t.Fatal("no tenant tab bar")
	}
	nav, _, _ := strings.Cut(page[start:], "</nav>")
	tabs := regexp.MustCompile(`<a class="tab" href="#([a-z-]+)">`).FindAllStringSubmatch(nav, -1)
	if len(tabs) != len(tenantIDs) {
		t.Fatalf("want %d tabs, got %d", len(tenantIDs), len(tabs))
	}
	for i, id := range tenantIDs {
		if tabs[i][1] != id {
			t.Errorf("tab %d is #%s, want #%s", i, tabs[i][1], id)
		}
	}
	if strings.Count(nav, "<svg") != len(tenantIDs) {
		t.Errorf("every tab carries its tenant's mark: %d marks", strings.Count(nav, "<svg"))
	}
	for _, id := range tenantIDs {
		at := strings.Index(page, `<section class="tenant" id="`+id+`"`)
		if at < 0 {
			t.Fatalf("no section for %s", id)
		}
		head, _, _ := strings.Cut(page[at:], "</h2>")
		if !strings.Contains(head, "<svg") {
			t.Errorf("%s's heading has no logo", id)
		}
	}
	if strings.Contains(page, "c2pa") {
		t.Error("inlined logos still carry their provenance metadata")
	}
}

var buttonRe = regexp.MustCompile(`<form class="act" method="post"(?: target="demo-run")? action="run/([a-z0-9-]+)/([a-z0-9-]+)">`)

// Every button runs an action a tenant declares, and every declared action
// has a button.
func TestCatalogueButtonsHaveActions(t *testing.T) {
	page := readCataloguePage(t)
	pressed := map[string]bool{}
	for _, m := range buttonRe.FindAllStringSubmatch(page, -1) {
		names, ok := tenantActions[m[1]]
		if !ok || !slices.Contains(names, m[2]) {
			t.Errorf("button run/%s/%s names no declared action", m[1], m[2])
		}
		pressed[m[1]+"/"+m[2]] = true
	}
	for ns, names := range tenantActions {
		for _, n := range names {
			if !pressed[ns+"/"+n] {
				t.Errorf("action %s/%s has no button", ns, n)
			}
		}
	}
}

// A presenter never has to type a command: every command left on the page is
// folded under "What this runs", beside the button that runs it, or under the
// installer's part of Before you start.
func TestCatalogueNoBareCommands(t *testing.T) {
	page := readCataloguePage(t)
	cmd := regexp.MustCompile(`(^|\n)\s*(kubectl|helm|make|hack/|curl)\b`)
	folded := regexp.MustCompile(`(?s)<details class="(runs|install)">.*?</details>`)
	rest := folded.ReplaceAllString(page, "")
	for _, m := range regexp.MustCompile(`(?s)<pre>(.*?)</pre>`).FindAllStringSubmatch(rest, -1) {
		if cmd.MatchString(html.UnescapeString(m[1])) {
			t.Errorf("a bare command on the page:\n%s", m[1])
		}
	}
	if strings.Contains(page, "localhost:") {
		t.Error("the page still points at a localhost port-forward")
	}
}

// A presenter follows the steps on this page while working in Omnia and the
// customer sites, so every link that leaves the page opens in its own tab:
// one tab for the dashboard, one per customer site, one for the buttons'
// runs, and a new one for anything outside the install. Jumps within the
// page stay put.
func TestCatalogueLinksOpenInTheirOwnTab(t *testing.T) {
	page := readCataloguePage(t)
	body := page[strings.Index(page, "<body"):]
	for _, m := range regexp.MustCompile(`<a [^>]*href="([^"]*)"[^>]*>`).FindAllStringSubmatch(body, -1) {
		tag, href := m[0], m[1]
		target := regexp.MustCompile(`target="([^"]*)"`).FindStringSubmatch(tag)
		switch {
		case strings.HasPrefix(href, "#"):
			if target != nil {
				t.Errorf("an in-page jump opens a tab: %s", tag)
			}
		case strings.HasPrefix(href, "http"):
			if target == nil || target[1] != "_blank" || !strings.Contains(tag, `rel="noopener"`) {
				t.Errorf("an outside link doesn't open a new tab: %s", tag)
			}
		case regexp.MustCompile(`^/(larkmere-mutual|wrenmoor-energy|halvern-partners|ellens-assistant)/`).MatchString(href):
			site := strings.Split(href, "/")[1]
			if target == nil || target[1] != site {
				t.Errorf("a %s link doesn't open the %s tab: %s", site, site, tag)
			}
		default:
			if target == nil || target[1] != "omnia" {
				t.Errorf("a dashboard link doesn't open the Omnia tab: %s", tag)
			}
		}
	}
	if n, m := strings.Count(page, `<form class="act"`), strings.Count(page, `<form class="act" method="post" target="demo-run"`); n != m {
		t.Errorf("%d of %d buttons don't run in the demo-run tab", n-m, n)
	}
}
