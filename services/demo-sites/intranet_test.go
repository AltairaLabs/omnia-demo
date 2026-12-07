package main

import (
	"io/fs"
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
	if rec := doReq(h, "PUT", "/docs/a/b", "# T\n\n<script>alert(1)</script>\n"); rec.Code != http.StatusCreated {
		t.Fatalf("PUT: %d, want 201", rec.Code)
	}
	rec := doReq(h, "GET", "/docs/a/b", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET: %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<script>alert") {
		t.Fatalf("raw script rendered:\n%s", body)
	}
}

// A published page the store cannot remove (any error but "not there") is a
// server error, not "no such page": the publish script would otherwise report
// it forgotten while the page and its memory remain.
func TestIntranetDeleteRemoveFailureIs500(t *testing.T) {
	h := newTestIntranet(t, t.TempDir())
	if rec := doReq(h, "PUT", "/docs/a/b", "# B\n"); rec.Code != http.StatusCreated {
		t.Fatalf("PUT: %d", rec.Code)
	}
	h.(*intranet).remove = func(string) error { return fs.ErrPermission }
	if rec := doReq(h, "DELETE", "/docs/a/b", ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("DELETE with an unremovable file: %d, want 500", rec.Code)
	}
	// A seed path whose published copy cannot be removed is not "a seed": 500.
	if rec := doReq(h, "DELETE", "/docs/handbook/claims-handling", ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("DELETE of a seed path with an unremovable file: %d, want 500", rec.Code)
	}
	if rec := doReq(h, "GET", "/docs/a/b", ""); rec.Code != http.StatusOK {
		t.Fatalf("the page must still be there: %d", rec.Code)
	}
}

// A store that cannot be read gives a listing without the published pages;
// served as complete, the crawl would forget them. The index and the folder
// index answer 500 instead, so the crawl stops. A store not made yet is empty.
func TestIntranetUnreadableStoreFailsIndexes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory without read permission")
	}
	store := t.TempDir()
	h := newTestIntranet(t, store)
	if rec := doReq(h, "PUT", "/docs/handbook/flood", "# Flood\n"); rec.Code != http.StatusCreated {
		t.Fatalf("PUT: %d", rec.Code)
	}
	dir := filepath.Join(store, "handbook")
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	for _, p := range []string{"/docs/", "/docs/handbook/"} {
		if rec := doReq(h, "GET", p, ""); rec.Code != http.StatusInternalServerError {
			t.Errorf("GET %s with an unreadable store: %d, want 500", p, rec.Code)
		}
	}
	if err := os.Chmod(store, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(store, 0o755) })
	if rec := doReq(h, "GET", "/docs/", ""); rec.Code != http.StatusInternalServerError {
		t.Errorf("GET /docs/ with an unreadable store root: %d, want 500", rec.Code)
	}

	missing := newTestIntranet(t, filepath.Join(t.TempDir(), "not-yet"))
	if rec := doReq(missing, "GET", "/docs/", ""); rec.Code != http.StatusOK {
		t.Errorf("GET /docs/ with no store yet: %d, want 200", rec.Code)
	}
}

func TestIntranetPublishedAcrossRestart(t *testing.T) {
	store := t.TempDir()
	doReq(newTestIntranet(t, store), "PUT", "/docs/a/b", "# Kept\n")
	mustContain(t, doReq(newTestIntranet(t, store), "GET", "/docs/a/b", "").Body.String(), "Kept")
}
