package main

// The company intranet: a small server-rendered document site that Omnia's
// memory-ingestion crawls (--intranet).
//
// STAND-IN. This fakes a company's document system (a wiki or SharePoint-style
// intranet). A real one has sign-in, named editors, versions and an audit
// trail; this has none of them. Seed pages are Markdown files embedded in the
// binary, and anyone who can reach the listener can publish or delete a page
// with PUT/DELETE, with no authentication. Downstream consequences:
//   - the listener must never be routed publicly (the chart has no HTTPRoute).
//     The chart's NetworkPolicy admits only memory-ingest where the Workspace
//     does not isolate its namespace; under Workspace isolation (the default)
//     every in-namespace pod except sandboxes can reach it. What stands between
//     agents and it is that no agent has an arbitrary HTTP tool. The operator
//     publishes through port-forward;
//   - published pages live only on the --intranet-store directory, so they are
//     as durable as that volume, and the platform sees no authorship or
//     version history for what it ingests.
// See docs/stand-ins.md.
//
// Shape the crawler relies on: /docs/ and /docs/<folder>/ are indexes (paths
// ending "/"); /docs/<folder>/<name> is a document, linked from an index. A
// page's body is in <main>, its <h1> is the document's title, and the
// navigation, header and footer sit outside <main>.

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

//go:embed intranet
var intranetFS embed.FS

// intranetCompanies are the companies that have intranet documents.
var intranetCompanies = map[string]string{
	"larkmere-mutual": "Larkmere Mutual",
	"wrenmoor-energy": "Wrenmoor Energy",
}

const maxPageBytes = 1 << 20

var intranetName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

type link struct{ URL, Label string }

type section struct {
	link
	Pages []link
}

type pageView struct {
	Company, Title string
	Folders        []link
	Crumbs         []link
	Body           template.HTML
	Sections       []section
}

type intranet struct {
	company string
	seed    fs.FS // <folder>/<name>.md
	store   string
	tmpl    *template.Template
	md      goldmark.Markdown
	mu      sync.Mutex              // serialises PUT and DELETE
	remove  func(name string) error // os.Remove; a test swaps it
}

// newIntranet serves one company's intranet. store is the directory published
// pages are written to; empty turns publishing off.
func newIntranet(company, store string) (http.Handler, error) {
	label, ok := intranetCompanies[company]
	if !ok {
		return nil, fmt.Errorf("--intranet: no intranet documents for site %q", company)
	}
	seed, err := fs.Sub(intranetFS, "intranet/"+company)
	if err != nil {
		return nil, err
	}
	tmpl, err := template.ParseFS(intranetFS, "intranet/templates/page.html")
	if err != nil {
		return nil, err
	}
	return &intranet{
		company: label,
		seed:    seed,
		store:   store,
		tmpl:    tmpl,
		md:      goldmark.New(goldmark.WithExtensions(extension.Table)), // no raw HTML passthrough
		remove:  os.Remove,
	}, nil
}

func (in *intranet) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case p == "/healthz":
		_, _ = io.WriteString(w, "ok\n")
	case p == "/":
		http.Redirect(w, r, "/docs/", http.StatusFound)
	case p == "/docs" || strings.HasPrefix(p, "/docs/"):
		in.serveDocs(w, r, strings.TrimPrefix(strings.TrimPrefix(p, "/docs"), "/"))
	default:
		http.NotFound(w, r)
	}
}

func (in *intranet) serveDocs(w http.ResponseWriter, r *http.Request, rest string) {
	isIndex := rest == "" || strings.HasSuffix(rest, "/")
	parts := strings.Split(strings.TrimSuffix(rest, "/"), "/")
	if rest == "" {
		parts = nil
	}
	for _, s := range parts {
		if !intranetName.MatchString(s) {
			http.Error(w, "names are lowercase letters, digits and hyphens", http.StatusBadRequest)
			return
		}
	}
	switch {
	case len(parts) == 0:
		in.index(w, r, "")
	case len(parts) == 1 && isIndex:
		in.index(w, r, parts[0])
	case len(parts) == 1:
		http.Redirect(w, r, "/docs/"+parts[0]+"/", http.StatusMovedPermanently)
	case len(parts) == 2 && !isIndex:
		in.page(w, r, parts[0], parts[1])
	default:
		http.NotFound(w, r)
	}
}

func (in *intranet) page(w http.ResponseWriter, r *http.Request, folder, name string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		in.getPage(w, r, folder, name)
	case http.MethodPut:
		in.putPage(w, r, folder, name)
	case http.MethodDelete:
		in.deletePage(w, folder, name)
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (in *intranet) storePath(folder, name string) string {
	return filepath.Join(in.store, folder, name+".md")
}

// load returns a page's Markdown: the published copy if there is one, else
// the seed. mod is zero for a seed page.
func (in *intranet) load(folder, name string) (md []byte, mod time.Time, published, found bool) {
	if in.store != "" {
		fp := in.storePath(folder, name)
		if b, err := os.ReadFile(fp); err == nil {
			if st, err := os.Stat(fp); err == nil {
				mod = st.ModTime()
			}
			return b, mod, true, true
		}
	}
	if b, err := fs.ReadFile(in.seed, path.Join(folder, name+".md")); err == nil {
		return b, time.Time{}, false, true
	}
	return nil, time.Time{}, false, false
}

func (in *intranet) getPage(w http.ResponseWriter, r *http.Request, folder, name string) {
	src, mod, _, ok := in.load(folder, name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var body bytes.Buffer
	if err := in.md.Convert(src, &body); err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	title := titleOf(src)
	html := template.HTML(body.String()) //nolint:gosec // goldmark escapes raw HTML by default
	if title == "" {
		title = name
		html = template.HTML("<h1>"+template.HTMLEscapeString(name)+"</h1>\n") + html
	}
	v := in.view(title, []link{{"/docs/", "Home"}, {"/docs/" + folder + "/", label(folder)}, {"", title}})
	v.Body = html
	if !mod.IsZero() {
		w.Header().Set("Last-Modified", mod.UTC().Format(http.TimeFormat))
	}
	in.render(w, r, v)
}

func (in *intranet) index(w http.ResponseWriter, r *http.Request, folder string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	all, err := in.listing()
	if err != nil {
		// A listing without the published pages, served as complete, would
		// make the crawl forget them: fail, and the crawl stops.
		http.Error(w, "store unreadable", http.StatusInternalServerError)
		return
	}
	title := in.company + " documents"
	crumbs := []link{{"", "Home"}}
	if folder != "" {
		pages, ok := all[folder]
		if !ok {
			http.NotFound(w, r)
			return
		}
		all = map[string][]link{folder: pages}
		title = label(folder)
		crumbs = []link{{"/docs/", "Home"}, {"", label(folder)}}
	}
	v := in.view(title, crumbs)
	for _, f := range sortedKeys(all) {
		s := section{link: link{"/docs/" + f + "/", label(f)}, Pages: all[f]}
		if folder != "" {
			s.URL = ""
		}
		v.Sections = append(v.Sections, s)
	}
	in.render(w, r, v)
}

func (in *intranet) view(title string, crumbs []link) pageView {
	v := pageView{Company: in.company, Title: title, Crumbs: crumbs}
	all, _ := in.listing() // navigation only; index answers 500 on an error
	for _, f := range sortedKeys(all) {
		v.Folders = append(v.Folders, link{"/docs/" + f + "/", label(f)})
	}
	return v
}

func (in *intranet) render(w http.ResponseWriter, r *http.Request, v pageView) {
	var out bytes.Buffer
	if err := in.tmpl.Execute(&out, v); err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(out.Bytes())
}

// listing returns folder -> page links (seed and published, a published page
// shadowing a seed of the same path). Folders with no page are omitted. A
// store directory that does not exist yet is empty; any other read error is
// returned, since a partial listing must not pass for a complete one.
func (in *intranet) listing() (map[string][]link, error) {
	names := map[string]map[string]bool{}
	collect := func(fsys fs.FS) error {
		dirs, err := fs.ReadDir(fsys, ".")
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for _, d := range dirs {
			if !d.IsDir() || !intranetName.MatchString(d.Name()) {
				continue
			}
			files, err := fs.ReadDir(fsys, d.Name())
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			for _, f := range files {
				n, ok := strings.CutSuffix(f.Name(), ".md")
				if !ok || f.IsDir() || !intranetName.MatchString(n) {
					continue
				}
				if names[d.Name()] == nil {
					names[d.Name()] = map[string]bool{}
				}
				names[d.Name()][n] = true
			}
		}
		return nil
	}
	if err := collect(in.seed); err != nil {
		return nil, err
	}
	if in.store != "" {
		if err := collect(os.DirFS(in.store)); err != nil {
			return nil, fmt.Errorf("reading the published pages: %w", err)
		}
	}
	out := map[string][]link{}
	for folder, set := range names {
		for _, n := range sortedKeys(set) {
			src, _, _, _ := in.load(folder, n)
			t := titleOf(src)
			if t == "" {
				t = n
			}
			out[folder] = append(out[folder], link{"/docs/" + folder + "/" + n, t})
		}
	}
	return out, nil
}

func (in *intranet) putPage(w http.ResponseWriter, r *http.Request, folder, name string) {
	if in.store == "" {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "publishing is off", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPageBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "page too large (1 MiB limit)", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "reading body failed", http.StatusBadRequest)
		return
	}
	if len(bytes.TrimSpace(body)) == 0 {
		http.Error(w, "empty page", http.StatusBadRequest)
		return
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	fp := in.storePath(folder, name)
	existing, readErr := os.ReadFile(fp)
	if readErr == nil && bytes.Equal(existing, body) {
		w.WriteHeader(http.StatusOK) // already published, nothing written
		return
	}
	if err := os.MkdirAll(filepath.Dir(fp), 0o755); err != nil {
		http.Error(w, "store write failed", http.StatusInternalServerError)
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(fp), ".put-*")
	if err != nil {
		http.Error(w, "store write failed", http.StatusInternalServerError)
		return
	}
	_, werr := tmp.Write(body)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Chmod(tmp.Name(), 0o644) != nil || os.Rename(tmp.Name(), fp) != nil {
		_ = os.Remove(tmp.Name())
		http.Error(w, "store write failed", http.StatusInternalServerError)
		return
	}
	if readErr == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (in *intranet) deletePage(w http.ResponseWriter, folder, name string) {
	if in.store == "" {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "publishing is off", http.StatusMethodNotAllowed)
		return
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	fp := in.storePath(folder, name)
	err := in.remove(fp)
	if err == nil {
		_ = os.Remove(filepath.Dir(fp)) // only succeeds when the folder is empty
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !errors.Is(err, fs.ErrNotExist) {
		// The page may still be there: not "no such page", or the publish
		// script would report it forgotten while the page and its memory stay.
		http.Error(w, "store remove failed", http.StatusInternalServerError)
		return
	}
	if _, err := fs.Stat(in.seed, path.Join(folder, name+".md")); err == nil {
		http.Error(w, "a built-in page cannot be deleted", http.StatusConflict)
		return
	}
	http.Error(w, "no such page", http.StatusNotFound)
}

// titleOf is the text of the first "# " heading, or "".
func titleOf(md []byte) string {
	for _, line := range strings.Split(string(md), "\n") {
		if t, ok := strings.CutPrefix(strings.TrimSpace(line), "# "); ok {
			return strings.TrimSpace(t)
		}
	}
	return ""
}

func label(folder string) string {
	s := strings.ReplaceAll(folder, "-", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
