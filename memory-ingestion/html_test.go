// Copyright 2026 Altaira Labs.
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"strings"
	"testing"
)

func extractHTML(t *testing.T, url, body string) (string, string) {
	t.Helper()
	title, text, err := htmlExtractor{}.Extract(Fetched{URL: url, ContentType: "text/html", Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	return title, text
}

func TestHTMLExtractKeepsMainDropsChrome(t *testing.T) {
	title, text := extractHTML(t, "https://x/docs/p", `<html><head><title>Tab</title></head><body>
<header>SITEHEADER</header><nav>NAVTEXT</nav>
<main><h1>Refund policy</h1><p>We refund within 14 days.</p><ul><li>Item one</li><li>Item two</li></ul>
<aside>ASIDETEXT</aside><script>var x=1;</script><form>FORMTEXT</form></main>
<footer>FOOTERTEXT</footer></body></html>`)
	if title != "Refund policy" {
		t.Errorf("title = %q", title)
	}
	for _, want := range []string{"Refund policy", "We refund within 14 days.", "Item one", "Item two"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}
	if !strings.Contains(text, "- Item one") && !strings.Contains(text, "* Item one") {
		t.Errorf("list not Markdown: %q", text)
	}
	for _, bad := range []string{"NAVTEXT", "FOOTERTEXT", "SITEHEADER", "ASIDETEXT", "FORMTEXT", "var x"} {
		if strings.Contains(text, bad) {
			t.Errorf("found %q in %q", bad, text)
		}
	}
}

func TestHTMLExtractFallsBackToArticleThenBody(t *testing.T) {
	_, text := extractHTML(t, "https://x/a", `<body><nav>NAV</nav><article><h1>Art</h1><p>inside</p></article><p>outside</p></body>`)
	if !strings.Contains(text, "inside") || strings.Contains(text, "outside") || strings.Contains(text, "NAV") {
		t.Errorf("article: %q", text)
	}
	title, text := extractHTML(t, "https://x/a", `<html><head><title>Doc title</title></head><body><nav>NAV</nav><p>plain body</p></body></html>`)
	if !strings.Contains(text, "plain body") || strings.Contains(text, "NAV") {
		t.Errorf("body: %q", text)
	}
	if title != "Doc title" {
		t.Errorf("title = %q", title)
	}
	title, _ = extractHTML(t, "https://x/docs/last-seg", `<body><p>no titles</p></body>`)
	if title != "last-seg" {
		t.Errorf("title = %q", title)
	}
}
