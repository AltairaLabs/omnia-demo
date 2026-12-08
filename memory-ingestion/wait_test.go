// Copyright 2026 Altaira Labs.
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func backlogServer(t *testing.T, backlogs ...int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var br batchRequest
		_ = json.NewDecoder(r.Body).Decode(&br)
		if len(br.Documents) != 0 || br.Present != nil || br.Source != "intranet" {
			t.Errorf("poll must be an empty batch for the source: %+v", br)
		}
		i := int(n.Add(1)) - 1
		if i >= len(backlogs) {
			i = len(backlogs) - 1
		}
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprintf(w, `{"accepted":0,"skipped":0,"forgotten":0,"rejected":[],"embedding_backlog":%d}`, backlogs[i])
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func TestWaitEmbeddedPollsUntilZero(t *testing.T) {
	srv, n := backlogServer(t, 3, 1, 0)
	cfg := config{memoryURL: srv.URL, workspace: "ws", source: "intranet"}
	if err := waitEmbedded(context.Background(), srv.Client(), cfg, 5*time.Second, 5*time.Millisecond, quietLog()); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 3 {
		t.Errorf("polls = %d, want 3", n.Load())
	}
}

func TestWaitEmbeddedTimesOut(t *testing.T) {
	srv, _ := backlogServer(t, 2)
	cfg := config{memoryURL: srv.URL, workspace: "ws", source: "intranet"}
	err := waitEmbedded(context.Background(), srv.Client(), cfg, 30*time.Millisecond, 5*time.Millisecond, quietLog())
	if err == nil || !strings.Contains(err.Error(), "embedding backlog 2 after 30ms") {
		t.Errorf("err = %v", err)
	}
}
