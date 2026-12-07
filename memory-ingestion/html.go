// Copyright 2026 Altaira Labs.
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"path"
	"strings"

	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"golang.org/x/net/html"
)

// htmlExtractor turns an HTML page into Markdown of its main content. The
// content root is the first <main>, else <article>, else <body>; navigation,
// header, footer, aside, script, style and form elements inside it are
// dropped. The title is the first <h1> in the root, else <title>, else the
// last URL segment.
type htmlExtractor struct{}

var chrome = map[string]bool{"nav": true, "header": true, "footer": true, "aside": true, "script": true, "style": true, "form": true}

func (htmlExtractor) Extract(f Fetched) (string, string, error) {
	doc, err := html.Parse(bytes.NewReader(f.Body))
	if err != nil {
		return "", "", err
	}
	root := first(doc, "main")
	if root == nil {
		root = first(doc, "article")
	}
	if root == nil {
		root = first(doc, "body")
	}
	if root == nil {
		root = doc
	}
	removeChrome(root)

	title := ""
	if h1 := first(root, "h1"); h1 != nil {
		title = nodeText(h1)
	}
	if title == "" {
		if t := first(doc, "title"); t != nil {
			title = nodeText(t)
		}
	}
	if title == "" {
		title = path.Base(strings.TrimRight(f.URL, "/"))
	}
	md, err := htmltomarkdown.ConvertNode(root)
	if err != nil {
		return "", "", err
	}
	return title, strings.TrimSpace(string(md)), nil
}

func first(n *html.Node, tag string) *html.Node {
	if n.Type == html.ElementNode && n.Data == tag {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := first(c, tag); found != nil {
			return found
		}
	}
	return nil
}

func removeChrome(n *html.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if c.Type == html.ElementNode && chrome[c.Data] {
			n.RemoveChild(c)
		} else {
			removeChrome(c)
		}
		c = next
	}
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}
