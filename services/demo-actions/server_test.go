package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type stubLookup struct {
	actions map[string]Action
	calls   int
}

func (s *stubLookup) lookup(_ context.Context, ns, name string) (Action, error) {
	s.calls++
	a, ok := s.actions[ns+"/"+name]
	if !ok {
		return Action{}, ErrNoAction
	}
	return a, nil
}

func newTestServer(actions map[string]Action) (*Server, *stubLookup) {
	st := &stubLookup{actions: actions}
	return NewServer(NewRunner(), st.lookup, []string{"larkmere-mutual"}), st
}

func post(s *Server, path, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.Host = "h"
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func get(s *Server, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

var reset = map[string]Action{"larkmere-mutual/reset-claims": {Script: "echo '<b>x</b>'; sleep 0.3", Timeout: time.Minute}}

func TestPostStartsAndRedirects(t *testing.T) {
	s, _ := newTestServer(reset)
	w := post(s, "/larkmere-mutual/reset-claims", "https://h")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/larkmere-mutual/reset-claims/latest" {
		t.Errorf("%d %q", w.Code, w.Header().Get("Location"))
	}
}

func TestPostWithoutOriginIsForbidden(t *testing.T) {
	s, st := newTestServer(reset)
	if w := post(s, "/larkmere-mutual/reset-claims", ""); w.Code != http.StatusForbidden {
		t.Errorf("%d", w.Code)
	}
	if st.calls != 0 {
		t.Error("looked up an action for a refused request")
	}
}

func TestPostCrossOriginIsForbidden(t *testing.T) {
	s, _ := newTestServer(reset)
	if w := post(s, "/larkmere-mutual/reset-claims", "https://evil"); w.Code != http.StatusForbidden {
		t.Errorf("%d", w.Code)
	}
}

func TestPostUnknownActionIs404(t *testing.T) {
	s, _ := newTestServer(reset)
	w := post(s, "/larkmere-mutual/nope", "https://h")
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "has no action") {
		t.Errorf("%d %q", w.Code, w.Body.String())
	}
}

func TestPostBadIdIs404(t *testing.T) {
	s, st := newTestServer(reset)
	for _, p := range []string{"/Larkmere/x", "/larkmere-mutual/b;rm", "/wrenmoor-energy/reset", "/larkmere-mutual/-x"} {
		if w := post(s, p, "https://h"); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if st.calls != 0 {
		t.Errorf("lookup called %d times for bad ids", st.calls)
	}
}

func TestLatestPageRefreshesWhileRunning(t *testing.T) {
	s, _ := newTestServer(reset)
	post(s, "/larkmere-mutual/reset-claims", "https://h")
	w := get(s, "/larkmere-mutual/reset-claims/latest")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `<meta http-equiv="refresh"`) {
		t.Errorf("%d %q", w.Code, w.Body.String())
	}
}

func TestLatestPageEscapesOutput(t *testing.T) {
	s, _ := newTestServer(reset)
	post(s, "/larkmere-mutual/reset-claims", "https://h")
	r, _ := s.runner.Latest("larkmere-mutual/reset-claims")
	waitDone(t, r, 5*time.Second)
	body := get(s, "/larkmere-mutual/reset-claims/latest").Body.String()
	if !strings.Contains(body, "&lt;b&gt;x&lt;/b&gt;") || strings.Contains(body, "<b>x</b>") {
		t.Errorf("output not escaped: %q", body)
	}
	if strings.Contains(body, `http-equiv="refresh"`) {
		t.Error("a finished run still refreshes")
	}
}

func TestLatestPageNoRunYetIs404(t *testing.T) {
	s, _ := newTestServer(reset)
	if w := get(s, "/larkmere-mutual/reset-claims/latest"); w.Code != http.StatusNotFound {
		t.Errorf("%d", w.Code)
	}
}

func TestHealthz(t *testing.T) {
	s, _ := newTestServer(reset)
	if w := get(s, "/healthz"); w.Code != 200 || w.Body.String() != "ok\n" {
		t.Errorf("%d %q", w.Code, w.Body.String())
	}
}

// The workspace's isolation policy admits every pod in the namespace, so the
// sign-in check nginx makes is repeated here: a direct caller without a
// dashboard session is refused before anything is looked up.
func authStub(t *testing.T) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/me" || r.Header.Get("Cookie") != "session=good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"user":"x"}`))
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func postWithCookie(s *Server, path, cookie string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.Host = "h"
	req.Header.Set("Origin", "https://h")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func TestPostWithoutSessionIsRefused(t *testing.T) {
	s, st := newTestServer(reset)
	s.AuthURL = authStub(t)
	for _, c := range []string{"", "session=bad"} {
		if w := postWithCookie(s, "/larkmere-mutual/reset-claims", c); w.Code != http.StatusUnauthorized {
			t.Errorf("cookie %q: %d", c, w.Code)
		}
	}
	if st.calls != 0 {
		t.Error("looked up an action without a session")
	}
}

func TestPostWithSessionRuns(t *testing.T) {
	s, _ := newTestServer(reset)
	s.AuthURL = authStub(t)
	if w := postWithCookie(s, "/larkmere-mutual/reset-claims", "session=good"); w.Code != http.StatusSeeOther {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestLatestWithoutSessionIsRefused(t *testing.T) {
	s, _ := newTestServer(reset)
	s.AuthURL = authStub(t)
	req := httptest.NewRequest(http.MethodGet, "/larkmere-mutual/reset-claims/latest", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("%d", w.Code)
	}
}
