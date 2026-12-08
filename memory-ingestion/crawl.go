// Copyright 2026 Altaira Labs.
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// crawler is a Source that walks a site breadth-first from a start URL,
// one request at a time. It follows <a href> links on the same scheme and
// host whose path is under the start URL's path. A path ending "/" is an
// index: followed, but not a document. Anything else is a document keyed by
// its URL.
type crawler struct {
	start    *url.URL
	maxPages int
	client   *http.Client
	log      *slog.Logger
}

// newCrawler copies client so it can refuse redirects that leave the crawl's
// scope without changing the caller's client.
func newCrawler(start string, maxPages int, client *http.Client, log *slog.Logger) (*crawler, error) {
	u, err := url.Parse(start)
	if err != nil {
		return nil, fmt.Errorf("parse CRAWL_START_URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("CRAWL_START_URL %q must be an absolute http(s) URL", start)
	}
	if maxPages < 1 {
		return nil, fmt.Errorf("CRAWL_MAX_PAGES must be at least 1")
	}
	u.Fragment, u.RawQuery = "", ""
	c := &crawler{start: u, maxPages: maxPages, log: log}
	scoped := *client
	scoped.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if !c.inScope(req.URL) {
			return fmt.Errorf("redirect to %s leaves the crawl scope", req.URL)
		}
		return nil
	}
	c.client = &scoped
	return c, nil
}

// inScope reports whether u is on the start URL's scheme and host and under
// its path, compared on a segment boundary ("/docs" does not match "/docsecret").
func (c *crawler) inScope(u *url.URL) bool {
	if u.Scheme != c.start.Scheme || u.Host != c.start.Host {
		return false
	}
	p := strings.TrimSuffix(c.start.Path, "/")
	return u.Path == c.start.Path || u.Path == p || strings.HasPrefix(u.Path, p+"/")
}

func (c *crawler) Site() string { return c.start.Scheme + "://" + c.start.Host }

func (c *crawler) Fetch(ctx context.Context) ([]Fetched, error) {
	var out []Fetched
	queue := []string{c.start.String()}
	seen := map[string]bool{queue[0]: true}
	requests := 0
	for len(queue) > 0 {
		if requests == c.maxPages {
			// A truncated listing sent as complete would make memory forget
			// every page not reached, so this is a listing failure.
			return nil, fmt.Errorf("crawl reached CRAWL_MAX_PAGES (%d) with %d URLs still queued; raise it", c.maxPages, len(queue))
		}
		page := queue[0]
		queue = queue[1:]
		requests++
		isStart := page == c.start.String()
		isIndex := strings.HasSuffix(page, "/")

		f, links, gone := c.get(ctx, page)
		switch {
		case isStart && (f.Err != nil || gone):
			err := f.Err
			if err == nil {
				err = fmt.Errorf("start URL returned 404")
			}
			return nil, fmt.Errorf("fetch start URL: %w", err)
		case gone:
			continue
		case f.Err != nil && isIndex:
			// An index we cannot read hides its children; listing without
			// them would make memory forget them.
			return nil, fmt.Errorf("fetch index %s: %w", page, f.Err)
		}
		if !isIndex {
			out = append(out, f)
		}
		for _, l := range links {
			if !seen[l] {
				seen[l] = true
				queue = append(queue, l)
			}
		}
	}
	return out, nil
}

// get fetches one page. gone reports a 404. links are the in-scope URLs it
// links to (only for HTML that was read successfully).
func (c *crawler) get(ctx context.Context, page string) (f Fetched, links []string, gone bool) {
	f = Fetched{URL: page}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, page, nil)
	if err != nil {
		f.Err = err
		return f, nil, false
	}
	resp, err := c.client.Do(req)
	if err != nil {
		f.Err = err
		return f, nil, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return f, nil, true
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		f.Err = fmt.Errorf("GET %s: %s", page, resp.Status)
		return f, nil, false
	}
	f.ContentType = resp.Header.Get("Content-Type")
	if t, err := http.ParseTime(resp.Header.Get("Last-Modified")); err == nil {
		f.ModifiedAt = t
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxObjectBytes+1))
	switch {
	case err != nil:
		f.Err = fmt.Errorf("read %s: %w", page, err)
		return f, nil, false
	case len(body) > maxObjectBytes:
		f.Err = fmt.Errorf("exceeds %d-byte limit", maxObjectBytes)
		return f, nil, false
	}
	f.Body = body
	if strings.Contains(strings.ToLower(f.ContentType), "html") {
		links = c.links(resp.Request.URL, body)
	}
	return f, links, false
}

// links returns the in-scope, fragment- and query-free URLs of every <a href>.
func (c *crawler) links(base *url.URL, body []byte) []string {
	root, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil
	}
	var out []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			for _, a := range n.Attr {
				if a.Key != "href" {
					continue
				}
				ref, err := url.Parse(strings.TrimSpace(a.Val))
				if err != nil {
					continue
				}
				u := base.ResolveReference(ref)
				u.Fragment, u.RawQuery = "", ""
				if c.inScope(u) {
					out = append(out, u.String())
				}
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(root)
	return out
}

// crawlClient is the crawler's client: a bounded timeout per request.
func crawlClient() *http.Client { return &http.Client{Timeout: 30 * time.Second} }
