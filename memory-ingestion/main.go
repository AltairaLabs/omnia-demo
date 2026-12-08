// Copyright 2026 Altaira Labs.
//
// SPDX-License-Identifier: Apache-2.0

// Command memory-ingestion is a small, source-only example of an ingestion
// service in three swappable stages: a Source lists and fetches documents, an
// Extractor turns each into text, and run ingests it through Omnia's
// institutional batch-ingest API. SOURCE_DIR reads text-like files from a
// local directory; CRAWL_START_URL crawls a website. After a sync it waits until
// memory has embedded the documents. FORGET_SOURCE=<source> instead removes everything stored for that
// source. It never connects to the memory database.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	batchSize      = 20
	maxObjectBytes = 16 << 20
)

type config struct {
	memoryURL, workspace, source, tokenPath, dir, forgetSource, crawlURL string
}

type document struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Site        string `json:"site,omitempty"`
	Text        string `json:"text"`
	ModifiedAt  string `json:"modified_at,omitempty"`
	ContentHash string `json:"content_hash"`
}

type manifest struct {
	Kind string   `json:"kind"`
	Keys []string `json:"keys"`
}

// batchResponse is memory-api's 202 body.
type batchResponse struct {
	Accepted  int   `json:"accepted"`
	Skipped   int   `json:"skipped"`
	Forgotten int64 `json:"forgotten"`
	Rejected  []struct {
		Key   string `json:"key"`
		Error string `json:"error"`
	} `json:"rejected"`
	EmbeddingBacklog int `json:"embedding_backlog"`
}

// tally adds up what memory-api reported across a run's batches.
type tally struct {
	accepted, skipped int
	forgotten         int64
	backlog           int
}

type batchRequest struct {
	WorkspaceID string     `json:"workspace_id,omitempty"`
	Source      string     `json:"source"`
	Documents   []document `json:"documents"`
	Present     *manifest  `json:"present,omitempty"`
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := loadConfig()
	if err != nil {
		log.Error("invalid configuration", "error", err)
		os.Exit(2)
	}

	ctx := context.Background()
	if cfg.forgetSource != "" {
		if err := forget(ctx, cfg, http.DefaultClient, log); err != nil {
			log.Error("forget failed", "error", err)
			os.Exit(1)
		}
		return
	}
	var src Source
	var ex Extractor = byType{"": passthrough{}}
	switch {
	case cfg.dir != "":
		src = dirSource{dir: cfg.dir, source: cfg.source}
	case cfg.crawlURL != "":
		maxPages, err := strconv.Atoi(env("CRAWL_MAX_PAGES", "500"))
		if err != nil {
			log.Error("invalid configuration", "error", "CRAWL_MAX_PAGES must be a number")
			os.Exit(2)
		}
		c, err := newCrawler(cfg.crawlURL, maxPages, crawlClient(), log)
		if err != nil {
			log.Error("invalid configuration", "error", err)
			os.Exit(2)
		}
		src = c
		ex = byType{"text/html": htmlExtractor{}, "": passthrough{}}
	default:
		log.Error("invalid configuration", "error", "a source is required: set one of SOURCE_DIR, CRAWL_START_URL or FORGET_SOURCE")
		os.Exit(2)
	}
	wait, err := time.ParseDuration(env("WAIT_EMBEDDED_TIMEOUT", "10m"))
	if err != nil || wait < 0 {
		log.Error("invalid configuration", "error", "WAIT_EMBEDDED_TIMEOUT must be a non-negative duration such as 10m, or 0")
		os.Exit(2)
	}
	if err := run(ctx, src, ex, cfg, http.DefaultClient, log); err != nil {
		log.Error("sync failed", "error", err)
		os.Exit(1)
	}
	if wait > 0 {
		if err := waitEmbedded(ctx, http.DefaultClient, cfg, wait, 5*time.Second, log); err != nil {
			log.Error("documents not searchable yet", "error", err)
			os.Exit(1)
		}
	}
}

func loadConfig() (config, error) {
	c := config{
		memoryURL: env("MEMORY_API_URL", ""), workspace: env("WORKSPACE_ID", ""),
		source: env("MEMORY_SOURCE", "intranet"), tokenPath: env("MEMORY_TOKEN_PATH", ""),
		dir: env("SOURCE_DIR", ""), forgetSource: env("FORGET_SOURCE", ""), crawlURL: env("CRAWL_START_URL", ""),
	}
	required := map[string]string{"MEMORY_API_URL": c.memoryURL, "WORKSPACE_ID": c.workspace}
	for name, value := range required {
		if value == "" {
			return config{}, fmt.Errorf("%s is required", name)
		}
	}
	return c, nil
}

// dirSource reads the text-like files directly in dir. Entries whose names
// start with "." are skipped: a mounted ConfigMap keeps its real files under
// "..data" and exposes them as symlinks, which os.ReadFile follows.
type dirSource struct{ dir, source string }

func (d dirSource) Site() string { return "file://" + d.source }

func (d dirSource) Fetch(context.Context) ([]Fetched, error) {
	entries, err := os.ReadDir(d.dir)
	if err != nil {
		return nil, fmt.Errorf("read source directory: %w", err)
	}
	var out []Fetched
	for _, entry := range entries {
		name := entry.Name()
		if hidden(name) || entry.IsDir() || !textLike(name) {
			continue
		}
		f := Fetched{URL: d.Site() + "/" + name, ContentType: "text/plain"}
		body, err := os.ReadFile(filepath.Join(d.dir, name))
		switch {
		case err != nil:
			f.Err = err
		case len(body) > maxObjectBytes:
			f.Err = fmt.Errorf("exceeds %d-byte limit", maxObjectBytes)
		default:
			f.Body = body
		}
		out = append(out, f)
	}
	return out, nil
}

// post sends one batch and adds memory-api's counts to n. A network error, a
// 429 or a 5xx is retried twice with backoff; any other non-2xx is the
// request's fault and fails at once, with memory-api's error text. A document
// memory-api rejects fails the run too, so a bad document is never silently
// missing from memory.
func post(ctx context.Context, client *http.Client, cfg config, docs []document, present *manifest, n *tally) error {
	payload, err := json.Marshal(batchRequest{WorkspaceID: cfg.workspace, Source: cfg.source, Documents: docs, Present: present})
	if err != nil {
		return fmt.Errorf("encode batch: %w", err)
	}
	endpoint := strings.TrimRight(cfg.memoryURL, "/") + "/api/v1/institutional/ingest/batch"
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(payload)))
		if err != nil {
			return fmt.Errorf("create request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if cfg.tokenPath != "" {
			// Read every time, so a rotated projected token is picked up.
			token, readErr := os.ReadFile(cfg.tokenPath)
			if readErr != nil {
				return fmt.Errorf("read memory token: %w", readErr)
			}
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		}
		resp, err := client.Do(req)
		var retry error
		switch {
		case err != nil:
			retry = fmt.Errorf("post batch: %w", err)
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			defer func() { _ = resp.Body.Close() }()
			var result batchResponse
			if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
				return fmt.Errorf("decode batch response: %w", err)
			}
			if len(result.Rejected) > 0 {
				return fmt.Errorf("memory-api rejected %d documents (first: %s: %s)",
					len(result.Rejected), result.Rejected[0].Key, result.Rejected[0].Error)
			}
			n.accepted += result.Accepted
			n.skipped += result.Skipped
			n.forgotten += result.Forgotten
			n.backlog = result.EmbeddingBacklog
			return nil
		default:
			message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			failure := fmt.Errorf("memory-api returned %s: %s", resp.Status, strings.TrimSpace(string(message)))
			if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
				return failure
			}
			retry = failure
		}
		if attempt == 3 {
			return retry
		}
		time.Sleep(time.Duration(attempt) * 2 * time.Second)
	}
}

// hidden reports whether any segment of a key's path starts with ".". Such
// objects are skipped, and left out of the manifest: a directory uploaded from
// a mounted ConfigMap carries every file again under ..data/ and a timestamped
// ..<date>/ directory, and ingesting those would store each document twice
// or more.
func hidden(key string) bool {
	for _, segment := range strings.Split(key, "/") {
		if strings.HasPrefix(segment, ".") {
			return true
		}
	}
	return false
}

func textLike(key string) bool {
	switch strings.ToLower(filepath.Ext(key)) {
	case ".txt", ".md", ".markdown", ".csv", ".json", ".yaml", ".yml", ".log":
		return true
	default:
		return false
	}
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
