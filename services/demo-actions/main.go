// Command demo-actions runs the demo actions tenants declare, for presenters
// who have no cluster access: each catalogue runbook step is a button that
// POSTs here (through the catalogue's nginx, behind the dashboard sign-in),
// and the run's output shows on a page that refreshes until it finishes.
//
// It runs only what a tenant release declared in its demo-actions ConfigMap,
// as that tenant's runner ServiceAccount (by impersonation), so a snippet has
// the tenant's rights and nothing outside its namespace. Nothing from a
// request but the action's namespace and name is used.
package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	listen := flag.String("listen", ":8080", "address to serve on")
	kubectl := flag.String("kubectl", "kubectl", "the kubectl binary")
	namespaces := flag.String("namespaces", "", "comma-separated tenant namespaces whose actions may run")
	saDir := flag.String("sa-dir", "/var/run/secrets/kubernetes.io/serviceaccount", "the service's ServiceAccount mount; empty runs snippets with kubectl's own config")
	authURL := flag.String("auth-url", "", "management-api base URL; when set, requests need a dashboard session it accepts")
	flag.Parse()

	var nss []string
	for _, n := range strings.Split(*namespaces, ",") {
		if n = strings.TrimSpace(n); n != "" {
			nss = append(nss, n)
		}
	}
	runner := NewRunner()
	runner.SADir = *saDir
	runner.OnDone = func(r *Run) {
		slog.Info("done", "action", r.ID, "state", r.State(), "exit", r.ExitCode(), "took", r.Ended().Sub(r.Started).Round(time.Millisecond))
	}
	lookup := func(ctx context.Context, ns, name string) (Action, error) {
		return LookupAction(ctx, *kubectl, ns, name)
	}
	handler := NewServer(runner, lookup, nss)
	handler.AuthURL = *authURL
	srv := &http.Server{
		Addr:              *listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	slog.Info("demo-actions listening", "addr", *listen, "namespaces", nss)
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("serve", "err", err)
		os.Exit(1)
	}
}
