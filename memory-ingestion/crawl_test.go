// Copyright 2026 Altaira Labs.
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
)

// site serves pages from a map and records every path requested.
func site(t *testing.T, pages map[string]string, status map[string]int) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path)
		mu.Unlock()
		if code, ok := status[r.URL.Path]; ok {
			w.WriteHeader(code)
			return
		}
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Last-Modified", "Mon, 02 Jan 2026 03:04:05 GMT")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func page(links ...string) string {
	var b strings.Builder
	b.WriteString("<html><body>")
	for _, l := range links {
		b.WriteString(`<a href="` + l + `">x</a>`)
	}
	return b.String() + "</body></html>"
}

func urls(fs []Fetched) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.URL)
	}
	sort.Strings(out)
	return out
}

func TestCrawlFollowsIndexesAndKeysDocumentsByURL(t *testing.T) {
	pages := map[string]string{
		"/docs/":                  page("member-guidance/", "https://other.example/x", "/admin", "/docs/"),
		"/docs/member-guidance/":  page("a", "b#frag", "a?q=1", "../", "/docs/b"),
		"/docs/member-guidance/a": page(),
		"/docs/member-guidance/b": page(),
		"/docs/b":                 page(),
	}
	srv, seen := site(t, pages, nil)
	c, err := newCrawler(srv.URL+"/docs/", 100, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if c.Site() != srv.URL {
		t.Errorf("Site = %q, want %q", c.Site(), srv.URL)
	}
	got, err := c.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{srv.URL + "/docs/b", srv.URL + "/docs/member-guidance/a", srv.URL + "/docs/member-guidance/b"}
	if strings.Join(urls(got), ",") != strings.Join(want, ",") {
		t.Errorf("documents = %v, want %v", urls(got), want)
	}
	for _, f := range got {
		if f.ContentType != "text/html; charset=utf-8" || f.ModifiedAt.IsZero() || f.Err != nil {
			t.Errorf("bad fetched %+v", f)
		}
	}
	counts := map[string]int{}
	for _, p := range *seen {
		counts[p]++
		if p == "/admin" {
			t.Error("fetched off-prefix /admin")
		}
	}
	for p, n := range counts {
		if n > 1 {
			t.Errorf("%s fetched %d times", p, n)
		}
	}
}

func TestCrawlStartFailureIsAListingError(t *testing.T) {
	srv, _ := site(t, nil, map[string]int{"/docs/": 500})
	c, _ := newCrawler(srv.URL+"/docs/", 10, srv.Client())
	if _, err := c.Fetch(context.Background()); err == nil {
		t.Fatal("want error")
	}
	c, _ = newCrawler("http://127.0.0.1:1/docs/", 10, srv.Client())
	if _, err := c.Fetch(context.Background()); err == nil {
		t.Fatal("want error for unreachable start")
	}
}

func TestCrawlLinkedPageErrorStaysInManifest(t *testing.T) {
	srv, _ := site(t, map[string]string{"/docs/": page("a", "b"), "/docs/a": page()}, map[string]int{"/docs/b": 500})
	c, _ := newCrawler(srv.URL+"/docs/", 10, srv.Client())
	got, err := c.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %v", urls(got))
	}
	var failed int
	for _, f := range got {
		if f.Err != nil {
			failed++
			if f.URL != srv.URL+"/docs/b" {
				t.Errorf("wrong failure %s", f.URL)
			}
		}
	}
	if failed != 1 {
		t.Errorf("failed = %d", failed)
	}
}

func TestCrawlLinked404IsGone(t *testing.T) {
	srv, _ := site(t, map[string]string{"/docs/": page("a", "gone"), "/docs/a": page()}, nil)
	c, _ := newCrawler(srv.URL+"/docs/", 10, srv.Client())
	got, err := c.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].URL != srv.URL+"/docs/a" {
		t.Errorf("got %v", urls(got))
	}
}

func TestCrawlStopsAtMaxPages(t *testing.T) {
	srv, seen := site(t, map[string]string{"/docs/": page("a", "b", "c", "d"), "/docs/a": page(), "/docs/b": page(), "/docs/c": page(), "/docs/d": page()}, nil)
	c, _ := newCrawler(srv.URL+"/docs/", 3, srv.Client())
	got, err := c.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(*seen) != 3 {
		t.Errorf("requests = %d, want 3 (%v)", len(*seen), *seen)
	}
	if len(got) != 2 {
		t.Errorf("documents = %d, want 2", len(got))
	}
}
