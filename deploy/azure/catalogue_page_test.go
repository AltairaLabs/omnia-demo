package azure

import (
	"os"
	"regexp"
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
