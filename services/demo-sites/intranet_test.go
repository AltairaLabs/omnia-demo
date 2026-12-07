package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestIntranet(t *testing.T, store string) http.Handler {
	t.Helper()
	h, err := newIntranet("larkmere-mutual", store)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func doReq(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func mustContain(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("missing %q in:\n%s", want, got)
	}
}

func TestIntranetUnknownCompany(t *testing.T) {
	for _, c := range []string{"halvern-partners", "ellens-assistant", "nope"} {
		if _, err := newIntranet(c, ""); err == nil {
			t.Errorf("%s: want startup error", c)
		}
	}
	if _, err := newIntranet("wrenmoor-energy", ""); err != nil {
		t.Fatal(err)
	}
}

func TestIntranetHealthz(t *testing.T) {
	if rec := doReq(newTestIntranet(t, ""), "GET", "/healthz", ""); rec.Code != 200 {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestIntranetIndexListsSeedPages(t *testing.T) {
	rec := doReq(newTestIntranet(t, ""), "GET", "/docs/", "")
	if rec.Code != 200 {
		t.Fatalf("got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("content type %q", ct)
	}
	body := rec.Body.String()
	mustContain(t, body, `href="/docs/handbook/"`)
	mustContain(t, body, `href="/docs/handbook/claims-handling"`)
	mustContain(t, body, `href="/docs/handbook/member-services"`)
	mustContain(t, body, `href="/docs/handbook/operating-guide"`)
}

func TestIntranetFolderIndex(t *testing.T) {
	h := newTestIntranet(t, "")
	rec := doReq(h, "GET", "/docs/handbook/", "")
	if rec.Code != 200 {
		t.Fatalf("got %d", rec.Code)
	}
	mustContain(t, rec.Body.String(), `href="/docs/handbook/claims-handling"`)
	if rec := doReq(h, "GET", "/docs/nofolder/", ""); rec.Code != 404 {
		t.Errorf("missing folder: got %d", rec.Code)
	}
}

func TestIntranetPage(t *testing.T) {
	rec := doReq(newTestIntranet(t, ""), "GET", "/docs/handbook/claims-handling", "")
	if rec.Code != 200 {
		t.Fatalf("got %d", rec.Code)
	}
	body := rec.Body.String()
	mustContain(t, body, "<header")
	mustContain(t, body, "Larkmere Mutual")
	mustContain(t, body, "<nav")
	mustContain(t, body, "<footer")
	mustContain(t, body, "Internal — Larkmere Mutual staff only")
	i, j := strings.Index(body, "<main"), strings.Index(body, "</main>")
	if i < 0 || j < i {
		t.Fatalf("no main:\n%s", body)
	}
	mustContain(t, body[i:j], "<h1")
	mustContain(t, body[i:j], "Claims handling guide")
	if strings.Contains(body[i:j], "<nav") || strings.Contains(body[i:j], "<footer") {
		t.Error("chrome inside main")
	}
	if rec := doReq(newTestIntranet(t, ""), "GET", "/docs/handbook/absent", ""); rec.Code != 404 {
		t.Errorf("absent: %d", rec.Code)
	}
}

func TestIntranetPutGetDelete(t *testing.T) {
	store := t.TempDir()
	h := newTestIntranet(t, store)
	const md = "# Travel policy\n\nBook early.\n"

	if rec := doReq(h, "PUT", "/docs/policies/travel", md); rec.Code != 201 {
		t.Fatalf("create: %d", rec.Code)
	}
	if b, err := os.ReadFile(filepath.Join(store, "policies", "travel.md")); err != nil || string(b) != md {
		t.Fatalf("stored: %q %v", b, err)
	}
	if rec := doReq(h, "PUT", "/docs/policies/travel", md); rec.Code != 200 {
		t.Fatalf("identical: %d", rec.Code)
	}
	rec := doReq(h, "GET", "/docs/policies/travel", "")
	if rec.Code != 200 {
		t.Fatalf("get: %d", rec.Code)
	}
	mustContain(t, rec.Body.String(), "Travel policy")
	if rec.Header().Get("Last-Modified") == "" {
		t.Error("published page lacks Last-Modified")
	}
	mustContain(t, doReq(h, "GET", "/docs/", "").Body.String(), `href="/docs/policies/travel"`)
	mustContain(t, doReq(h, "GET", "/docs/policies/", "").Body.String(), `href="/docs/policies/travel"`)

	if rec := doReq(h, "PUT", "/docs/policies/travel", "# Travel policy\n\nBook late.\n"); rec.Code != 204 {
		t.Fatalf("replace: %d", rec.Code)
	}
	mustContain(t, doReq(h, "GET", "/docs/policies/travel", "").Body.String(), "Book late")

	if rec := doReq(h, "DELETE", "/docs/policies/travel", ""); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := doReq(h, "GET", "/docs/policies/travel", ""); rec.Code != 404 {
		t.Fatalf("after delete: %d", rec.Code)
	}
	if rec := doReq(h, "DELETE", "/docs/policies/travel", ""); rec.Code != 404 {
		t.Fatalf("delete again: %d", rec.Code)
	}
	if strings.Contains(doReq(h, "GET", "/docs/", "").Body.String(), "/docs/policies/") {
		t.Error("empty folder still listed")
	}
}

func TestIntranetPublishedShadowsSeed(t *testing.T) {
	h := newTestIntranet(t, t.TempDir())
	p := "/docs/handbook/claims-handling"
	if rec := doReq(h, "PUT", p, "# Replaced\n"); rec.Code != 201 {
		t.Fatalf("put: %d", rec.Code)
	}
	mustContain(t, doReq(h, "GET", p, "").Body.String(), "Replaced")
	if rec := doReq(h, "DELETE", p, ""); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	mustContain(t, doReq(h, "GET", p, "").Body.String(), "Claims handling guide")
}

func TestIntranetDeleteSeedConflicts(t *testing.T) {
	h := newTestIntranet(t, t.TempDir())
	if rec := doReq(h, "DELETE", "/docs/handbook/claims-handling", ""); rec.Code != 409 {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestIntranetRejectsBadInput(t *testing.T) {
	h := newTestIntranet(t, t.TempDir())
	for _, p := range []string{"/docs/handbook/UPPER", "/docs/UPPER/x", "/docs/a/..%2Fx", "/docs/../x/y", "/docs/-a/b", "/docs/a/b.md"} {
		for _, m := range []string{"PUT", "DELETE", "GET"} {
			rec := doReq(h, m, p, "# x")
			if rec.Code != 400 && rec.Code != 404 && rec.Code != 301 && rec.Code != 307 {
				t.Errorf("%s %s: %d", m, p, rec.Code)
			}
			if m == "PUT" && rec.Code != 400 {
				t.Errorf("PUT %s: want 400, got %d", p, rec.Code)
			}
		}
	}
	if rec := doReq(h, "PUT", "/docs/a/b", strings.Repeat("x", 2<<20)); rec.Code != 413 {
		t.Errorf("oversize: %d", rec.Code)
	}
	if rec := doReq(h, "PUT", "/docs/a/b", strings.Repeat("x", 1<<20)); rec.Code != 201 {
		t.Errorf("exactly 1 MiB: %d", rec.Code)
	}
	if rec := doReq(h, "POST", "/docs/a/b", "x"); rec.Code != 405 {
		t.Errorf("POST: %d", rec.Code)
	}
}

func TestIntranetPublishingOff(t *testing.T) {
	h := newTestIntranet(t, "")
	for _, m := range []string{"PUT", "DELETE"} {
		if rec := doReq(h, m, "/docs/a/b", "# x"); rec.Code != 405 {
			t.Errorf("%s: %d", m, rec.Code)
		}
	}
}

func TestIntranetNoRawHTML(t *testing.T) {
	h := newTestIntranet(t, t.TempDir())
	doReq(h, "PUT", "/docs/a/b", "# T\n\n<script>alert(1)</script>\n")
	body := doReq(h, "GET", "/docs/a/b", "").Body.String()
	if strings.Contains(body, "<script>alert") {
		t.Fatalf("raw script rendered:\n%s", body)
	}
}

func TestIntranetPublishedAcrossRestart(t *testing.T) {
	store := t.TempDir()
	doReq(newTestIntranet(t, store), "PUT", "/docs/a/b", "# Kept\n")
	mustContain(t, doReq(newTestIntranet(t, store), "GET", "/docs/a/b", "").Body.String(), "Kept")
}
