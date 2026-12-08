// Copyright 2026 Altaira Labs.
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

// Fetched is one document as the source holds it now. Err set: it could
// not be read this run; it stays in the manifest so memory keeps its copy.
type Fetched struct {
	URL, ContentType string
	Body             []byte
	ModifiedAt       time.Time
	Err              error
}

// Source lists and fetches every document it holds. An error means the
// listing itself failed: nothing is posted and nothing is forgotten.
type Source interface {
	Site() string
	Fetch(ctx context.Context) ([]Fetched, error)
}

// Extractor turns a fetched document into the text worth remembering.
type Extractor interface {
	Extract(f Fetched) (title, text string, err error)
}

// passthrough takes text-like bodies as they are; the title is the last URL
// segment.
type passthrough struct{}

func (passthrough) Extract(f Fetched) (string, string, error) {
	return path.Base(strings.TrimRight(f.URL, "/")), string(f.Body), nil
}

// byType picks an Extractor by media type (parameters ignored); the "" entry
// is the default.
type byType map[string]Extractor

func (b byType) Extract(f Fetched) (string, string, error) {
	media, _, err := mime.ParseMediaType(f.ContentType)
	if err != nil {
		media = ""
	}
	ex, ok := b[media]
	if !ok {
		ex, ok = b[""]
	}
	if !ok {
		return "", "", fmt.Errorf("no extractor for media type %q", media)
	}
	return ex.Extract(f)
}

// run fetches every document, extracts text, and posts batches with the
// manifest of every URL the source listed on the last one. The whole listing
// happens before anything is posted: a listing failure stops the run with
// nothing sent, so a partial manifest can never make memory-api forget
// documents the source still holds. A document that fails to fetch or extract
// is skipped but stays in the manifest, so memory keeps the copy it has.
func run(ctx context.Context, src Source, ex Extractor, cfg config, client *http.Client, log *slog.Logger) error {
	fetched, err := src.Fetch(ctx)
	if err != nil {
		return fmt.Errorf("list source: %w", err)
	}
	site := src.Site()
	var n tally
	present := &manifest{Kind: "document", Keys: []string{}}
	batch := make([]document, 0, batchSize)
	for _, f := range fetched {
		present.Keys = append(present.Keys, f.URL)
		if f.Err != nil {
			log.Warn("skip document", "url", f.URL, "error", f.Err)
			continue
		}
		title, text, err := ex.Extract(f)
		if err != nil {
			log.Warn("skip document", "url", f.URL, "error", err)
			continue
		}
		// The title is stored with the text, so a title-only change must change the hash.
		hash := sha256.Sum256([]byte(title + "\n" + text))
		doc := document{Title: title, URL: f.URL, Site: site, Text: text, ContentHash: "sha256:" + hex.EncodeToString(hash[:])}
		if !f.ModifiedAt.IsZero() {
			doc.ModifiedAt = f.ModifiedAt.UTC().Format(time.RFC3339)
		}
		batch = append(batch, doc)
		if len(batch) == batchSize {
			if err := post(ctx, client, cfg, batch, nil, &n); err != nil {
				return err
			}
			batch = batch[:0]
		}
	}
	if err := post(ctx, client, cfg, batch, present, &n); err != nil {
		return err
	}
	log.Info("sync complete", "site", site, "documents", len(present.Keys),
		"accepted", n.accepted, "skipped", n.skipped, "forgotten", n.forgotten, "embedding_backlog", n.backlog)
	return nil
}
