// Copyright 2026 Altaira Labs.
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// waitEmbedded polls until memory-api reports nothing left to embed, so the
// job finishing means the documents are searchable. The poll is an empty batch
// (no documents, no manifest), which memory-api answers with its current
// embedding backlog and which changes nothing stored.
func waitEmbedded(ctx context.Context, client *http.Client, cfg config, timeout, every time.Duration, log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	last := -1
	for {
		var n tally
		if err := post(ctx, client, cfg, []document{}, nil, &n); err != nil {
			if ctx.Err() != nil && last >= 0 {
				return fmt.Errorf("embedding backlog %d after %s", last, timeout)
			}
			return err
		}
		last = n.backlog
		log.Info("waiting for embeddings", "embedding_backlog", n.backlog)
		if n.backlog == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("embedding backlog %d after %s", last, timeout)
		case <-time.After(every):
		}
	}
}
