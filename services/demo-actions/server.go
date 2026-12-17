package main

import (
	"errors"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// idPart is the whole of what a request may say: a namespace and an action
// name, each a DNS label. Nothing else from a request is used.
var idPart = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// Server serves the actions behind the catalogue's sign-in. The catalogue's
// nginx proxies <catalogue path>/run/ here and checks the dashboard session
// first; this checks that a POST comes from the dashboard's own pages.
type Server struct {
	// AuthURL is management-api's base URL. When set, every request but
	// /healthz must carry a dashboard session that <AuthURL>/api/v1/auth/me
	// accepts: nginx checks it too, but the workspace's isolation policy admits
	// every pod in the namespace, so a pod calling this directly would skip it.
	AuthURL    string
	runner     *Runner
	lookup     LookupFunc
	namespaces []string
	mux        *http.ServeMux
}

func NewServer(runner *Runner, lookup LookupFunc, namespaces []string) *Server {
	s := &Server{runner: runner, lookup: lookup, namespaces: namespaces, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	s.mux.HandleFunc("POST /{ns}/{name}", s.signedIn(s.start))
	s.mux.HandleFunc("GET /{ns}/{name}/latest", s.signedIn(s.latest))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// id is "<ns>/<name>", or "" when either part is not one this install serves.
func (s *Server) id(r *http.Request) (ns, name string, ok bool) {
	ns, name = r.PathValue("ns"), r.PathValue("name")
	if !idPart.MatchString(ns) || !idPart.MatchString(name) || !slices.Contains(s.namespaces, ns) {
		return "", "", false
	}
	return ns, name, true
}

// sameOrigin: a browser sends Origin on every POST. Refusing a missing or
// foreign one stops another site pressing a button through a signed-in
// presenter's browser (the session cookie would otherwise go along).
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	return err == nil && u.Host != "" && u.Host == r.Host
}

var authClient = &http.Client{Timeout: 10 * time.Second}

// signedIn refuses a request whose cookies are not a dashboard session.
func (s *Server) signedIn(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.AuthURL != "" {
			req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, strings.TrimSuffix(s.AuthURL, "/")+"/api/v1/auth/me", nil)
			if err != nil {
				http.Error(w, "sign-in check misconfigured", http.StatusInternalServerError)
				return
			}
			req.Header.Set("Cookie", r.Header.Get("Cookie"))
			req.Header.Set("X-Forwarded-Host", r.Host)
			req.Header.Set("X-Forwarded-Proto", "https")
			resp, err := authClient.Do(req)
			if err != nil {
				http.Error(w, "could not check the sign-in", http.StatusBadGateway)
				return
			}
			resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode > 299 {
				http.Error(w, "sign in to the dashboard first", http.StatusUnauthorized)
				return
			}
		}
		h(w, r)
	}
}

func remote(r *http.Request) string {
	if f := r.Header.Get("X-Forwarded-For"); f != "" {
		return f
	}
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	return h
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "refused: this button must be pressed from the demo catalogue", http.StatusForbidden)
		return
	}
	ns, name, ok := s.id(r)
	if !ok {
		s.notFound(w, r.PathValue("ns"), r.PathValue("name"))
		return
	}
	a, err := s.lookup(r.Context(), ns, name)
	if errors.Is(err, ErrNoAction) {
		s.notFound(w, ns, name)
		return
	}
	if err != nil {
		slog.Error("lookup", "action", ns+"/"+name, "err", err)
		http.Error(w, "could not read this install's actions: "+err.Error(), http.StatusBadGateway)
		return
	}
	run := s.runner.Start(ns+"/"+name, a)
	slog.Info("run", "action", run.ID, "remote", remote(r), "started", run.Started.Format(time.RFC3339))
	http.Redirect(w, r, "/"+ns+"/"+name+"/latest", http.StatusSeeOther)
}

func (s *Server) notFound(w http.ResponseWriter, ns, name string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte("This install has no action " + ns + "/" + name + ". The tenant may not be installed here.\n"))
}

func (s *Server) latest(w http.ResponseWriter, r *http.Request) {
	ns, name, ok := s.id(r)
	if !ok {
		s.notFound(w, r.PathValue("ns"), r.PathValue("name"))
		return
	}
	run, ok := s.runner.Latest(ns + "/" + name)
	if !ok {
		http.Error(w, "Nothing has run yet for "+ns+"/"+name+".", http.StatusNotFound)
		return
	}
	end := run.Ended()
	if end.IsZero() {
		end = time.Now()
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = page.Execute(w, map[string]any{
		"NS": ns, "Name": name, "State": run.State(), "Running": run.State() == StateRunning,
		"Took": end.Sub(run.Started).Round(time.Second), "Output": run.Output(), "Exit": run.ExitCode(),
	})
}

// The run page. Its URL is <catalogue>/run/<ns>/<name>/latest, so the
// catalogue is ../../../ and the action itself ../<name>.
var page = template.Must(template.New("run").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Running}}<meta http-equiv="refresh" content="2">{{end}}
<title>{{.Name}}: {{.State}}</title>
<style>
  :root { --bg:#f5f6f8; --panel:#fff; --ink:#161a23; --muted:#5a6371; --line:#e2e5ea; --action:#3b5bdb; --ok:#1f7a4a; --bad:#b42318; color-scheme: light dark; }
  @media (prefers-color-scheme: dark) { :root { --bg:#0f1218; --panel:#171b23; --ink:#e7eaf0; --muted:#9aa3b2; --line:#2a303b; --action:#8ea8ff; --ok:#6cc493; --bad:#f97066; } }
  body { margin:0; background:var(--bg); color:var(--ink); font:15px/1.55 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif; }
  main { max-width:960px; margin:0 auto; padding:28px 20px; }
  a { color:var(--action); text-decoration:none; }
  .panel { background:var(--panel); border:1px solid var(--line); border-radius:12px; padding:18px 20px; margin-top:16px; }
  h1 { font-size:20px; margin:0; display:flex; gap:10px; align-items:baseline; }
  .ns { color:var(--muted); font-weight:500; }
  .pill { font-size:12px; font-weight:650; padding:1px 9px; border-radius:999px; border:1px solid currentColor; }
  .running { color:var(--action); } .succeeded { color:var(--ok); } .failed { color:var(--bad); }
  .meta { color:var(--muted); font-size:13.5px; margin-top:6px; }
  pre { background:color-mix(in srgb, var(--line) 55%, var(--panel)); border-radius:8px; padding:12px; overflow-x:auto; font-size:12.5px; white-space:pre-wrap; }
  button { font:inherit; font-weight:600; background:var(--action); color:#fff; border:0; border-radius:8px; padding:7px 14px; cursor:pointer; }
</style></head>
<body><main>
<a href="../../../">&larr; Back to the demo catalogue</a>
<div class="panel">
  <h1>{{.Name}} <span class="ns">{{.NS}}</span> <span class="pill {{.State}}">{{.State}}</span></h1>
  <p class="meta">{{if .Running}}Running for {{.Took}}; this page refreshes until it finishes.{{else}}Took {{.Took}}{{if ne .State "succeeded"}}, exit {{.Exit}}{{end}}.{{end}}</p>
  <pre>{{if .Output}}{{.Output}}{{else}}(no output yet){{end}}</pre>
  {{if not .Running}}<form method="post" action="../{{.Name}}"><button>Run again</button></form>{{end}}
</div>
</main></body></html>
`))
