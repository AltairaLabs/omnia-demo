// Copyright 2026 Altaira Labs.
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeSource struct {
	docs []Fetched
	err  error
}

func (f fakeSource) Site() string { return "https://intranet.test" }
func (f fakeSource) Fetch(context.Context) ([]Fetched, error) {
	return f.docs, f.err
}

type failingExtractor struct{ bad string }

func (e failingExtractor) Extract(f Fetched) (string, string, error) {
	if f.URL == e.bad {
		return "", "", errors.New("cannot parse")
	}
	return passthrough{}.Extract(f)
}

type recorder struct {
	mu   sync.Mutex
	reqs []batchRequest
	srv  *httptest.Server
}

func newRecorder(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var br batchRequest
		if err := json.NewDecoder(req.Body).Decode(&br); err != nil {
			t.Errorf("decode: %v", err)
		}
		r.mu.Lock()
		r.reqs = append(r.reqs, br)
		r.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"accepted":1,"skipped":0,"forgotten":0,"rejected":[]}`)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func textDoc(url string) Fetched {
	return Fetched{URL: url, ContentType: "text/plain", Body: []byte("body of " + url), ModifiedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func TestRunPostsManifestOfEveryFetchedURL(t *testing.T) {
	rec := newRecorder(t)
	src := fakeSource{docs: []Fetched{
		textDoc("https://intranet.test/a.txt"),
		{URL: "https://intranet.test/b.txt", Err: errors.New("timeout")},
		textDoc("https://intranet.test/c.txt"),
	}}
	cfg := config{memoryURL: rec.srv.URL, workspace: "ws", source: "intranet"}
	if err := run(context.Background(), src, passthrough{}, cfg, rec.srv.Client(), quietLog()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rec.reqs) != 1 {
		t.Fatalf("posts = %d, want 1", len(rec.reqs))
	}
	got := rec.reqs[0]
	if len(got.Documents) != 2 {
		t.Errorf("documents = %d, want 2", len(got.Documents))
	}
	if got.Present == nil || len(got.Present.Keys) != 3 || got.Present.Kind != "document" {
		t.Errorf("manifest = %+v, want 3 document keys", got.Present)
	}
	if d := got.Documents[0]; d.Site != "https://intranet.test" || d.Title != "a.txt" || d.ModifiedAt != "2026-01-02T03:04:05Z" || !strings.HasPrefix(d.ContentHash, "sha256:") {
		t.Errorf("document = %+v", d)
	}
}

func TestRunListingErrorPostsNothing(t *testing.T) {
	rec := newRecorder(t)
	cfg := config{memoryURL: rec.srv.URL, workspace: "ws", source: "intranet"}
	err := run(context.Background(), fakeSource{err: errors.New("down")}, passthrough{}, cfg, rec.srv.Client(), quietLog())
	if err == nil {
		t.Fatal("a listing failure should fail the run")
	}
	if len(rec.reqs) != 0 {
		t.Errorf("requests = %d, want 0", len(rec.reqs))
	}
}

func TestRunExtractErrorKeepsURLInManifest(t *testing.T) {
	rec := newRecorder(t)
	src := fakeSource{docs: []Fetched{textDoc("https://intranet.test/a.txt"), textDoc("https://intranet.test/bad.txt")}}
	cfg := config{memoryURL: rec.srv.URL, workspace: "ws", source: "intranet"}
	if err := run(context.Background(), src, failingExtractor{bad: "https://intranet.test/bad.txt"}, cfg, rec.srv.Client(), quietLog()); err != nil {
		t.Fatalf("run: %v", err)
	}
	got := rec.reqs[0]
	if len(got.Documents) != 1 {
		t.Errorf("documents = %d, want 1", len(got.Documents))
	}
	if len(got.Present.Keys) != 2 {
		t.Errorf("manifest keys = %v, want both URLs", got.Present.Keys)
	}
}

type tagExtractor string

func (t tagExtractor) Extract(Fetched) (string, string, error) { return string(t), string(t), nil }

func TestByTypeChoosesOnMediaTypeIgnoringParams(t *testing.T) {
	ex := byType{"text/html": tagExtractor("html"), "": tagExtractor("default")}
	title, _, err := ex.Extract(Fetched{ContentType: "text/html; charset=utf-8"})
	if err != nil || title != "html" {
		t.Errorf("html: title %q err %v", title, err)
	}
	title, _, _ = ex.Extract(Fetched{ContentType: "text/plain"})
	if title != "default" {
		t.Errorf("plain: title %q, want default", title)
	}
	if _, _, err := (byType{}).Extract(Fetched{ContentType: "image/png"}); err == nil {
		t.Error("no extractor and no default should be an error")
	}
}

func TestForgetSendsEmptyManifestForNamedSourceOnly(t *testing.T) {
	rec := newRecorder(t)
	cfg := config{memoryURL: rec.srv.URL, workspace: "ws", source: "intranet", forgetSource: "wrenmoor-field-procedures"}
	if err := forget(context.Background(), cfg, rec.srv.Client(), quietLog()); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if len(rec.reqs) != 1 {
		t.Fatalf("posts = %d, want 1", len(rec.reqs))
	}
	req := rec.reqs[0]
	if req.Source != "wrenmoor-field-procedures" || req.WorkspaceID != "ws" {
		t.Errorf("source %q workspace %q", req.Source, req.WorkspaceID)
	}
	if req.Documents == nil || len(req.Documents) != 0 {
		t.Errorf("documents = %v, want an empty array", req.Documents)
	}
	if req.Present == nil || req.Present.Kind != "document" || req.Present.Keys == nil || len(req.Present.Keys) != 0 {
		t.Errorf("present = %+v, want kind document with empty keys", req.Present)
	}
}

type fixedTitle struct{ title string }

func (e fixedTitle) Extract(Fetched) (string, string, error) { return e.title, "same text", nil }

func TestContentHashCoversTitle(t *testing.T) {
	hashFor := func(title string) string {
		rec := newRecorder(t)
		cfg := config{memoryURL: rec.srv.URL, workspace: "ws", source: "intranet"}
		src := fakeSource{docs: []Fetched{textDoc("https://intranet.test/a.txt")}}
		if err := run(context.Background(), src, fixedTitle{title}, cfg, rec.srv.Client(), quietLog()); err != nil {
			t.Fatal(err)
		}
		return rec.reqs[0].Documents[0].ContentHash
	}
	if hashFor("Old title") == hashFor("New title") {
		t.Error("a title-only change must change the content hash")
	}
}
