package azure

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The Postgres subnet testdata/site-full.yaml names (postgres.cidr).
const siteFullPostgresCIDR = "10.9.4.0/28"

// renderTenantSite renders one tenant as `make demos` does: common profile,
// the tenant's profile, then site-values.sh from testdata/site-full.yaml.
// extra are further helm arguments. It returns the render or helm's error.
func renderTenantSite(t *testing.T, tenant string, extra ...string) (string, error) {
	t.Helper()
	vals, err := siteValues(t, "testdata/site-full.yaml", tenant)
	if err != nil {
		t.Fatalf("site-values.sh %s: %v\n%s", tenant, err, vals)
	}
	f := filepath.Join(t.TempDir(), "site.yaml")
	if err := os.WriteFile(f, []byte(vals), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"template", tenant, "../../charts/omnia-demo",
		"-f", "../../profiles/common.yaml",
		"-f", "../../profiles/" + tenant + ".yaml",
		"-f", f,
		"--set", "namespace=" + tenant}
	for _, s := range lintIdentitySets {
		args = append(args, "--set-string", s)
	}
	out, err := exec.Command("helm", append(args, extra...)...).CombinedOutput()
	return string(out), err
}

func mustRenderTenantSite(t *testing.T, tenant string, extra ...string) []map[string]any {
	t.Helper()
	out, err := renderTenantSite(t, tenant, extra...)
	if err != nil {
		t.Fatalf("helm template %s: %v\n%s", tenant, err, out)
	}
	return decodeRender(t, out)
}

func findDoc(docs []map[string]any, kind, name string) map[string]any {
	for _, d := range docs {
		if docID(d) == kind+"/"+name {
			return d
		}
	}
	return nil
}

func workspaceOf(t *testing.T, docs []map[string]any) map[string]any {
	t.Helper()
	for _, d := range docs {
		if d["kind"] == "Workspace" {
			return d
		}
	}
	t.Fatal("no Workspace rendered")
	return nil
}

// path walks maps by key; nil when any step is missing.
func path(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func list(v any) []any { l, _ := v.([]any); return l }

// Isolation: a tenant's pods accept traffic only from their own namespace,
// Omnia's, and what the Workspace names; the Postgres subnet is the one
// private range they may send to.
func TestTenantWorkspaceIsolated(t *testing.T) {
	for _, tenant := range demoTenants {
		t.Run(tenant, func(t *testing.T) {
			np := path(workspaceOf(t, mustRenderTenantSite(t, tenant)), "spec", "networkPolicy")
			if path(np, "isolate") != true {
				t.Fatalf("isolate not true: %v", np)
			}
			var pg, istiod bool
			for _, r := range list(path(np, "allowTo")) {
				for _, p := range list(path(r, "peers")) {
					ports := list(path(r, "ports"))
					if path(p, "ipBlock", "cidr") == siteFullPostgresCIDR && len(ports) == 1 && path(ports[0], "port") == 5432 {
						pg = true
					}
					if path(p, "namespaceSelector", "matchLabels", "kubernetes.io/metadata.name") == "istio-system" && len(ports) == 1 && path(ports[0], "port") == 15012 {
						istiod = true
					}
					if c, _ := path(p, "ipBlock", "cidr").(string); c != "" && c != siteFullPostgresCIDR {
						t.Errorf("egress to %s: only the Postgres subnet is allowed", c)
					}
				}
			}
			if !pg || !istiod {
				t.Errorf("allowTo needs Postgres %s:5432 (%v) and istiod 15012 (%v): %v", siteFullPostgresCIDR, pg, istiod, np)
			}
		})
	}
}

// Without the Postgres subnet, isolation would cut the workspace off from its
// databases; the render stops and names the site field instead.
func TestIsolationNeedsPostgresCIDR(t *testing.T) {
	out, err := renderTenantSite(t, "larkmere-mutual", "--set", "workspace.postgresCIDR=")
	if err == nil || !strings.Contains(out, "postgres.cidr") {
		t.Errorf("want a render error naming site.yaml postgres.cidr, got %v:\n%.400s", err, out)
	}
}

func TestTenantServicesUseOwnRedis(t *testing.T) {
	want := map[string]any{"existingSecret": map[string]any{"name": "workspace-redis", "key": "url"}}
	for _, tenant := range demoTenants {
		svcs := list(path(workspaceOf(t, mustRenderTenantSite(t, tenant)), "spec", "services"))
		if len(svcs) == 0 {
			t.Errorf("%s: no service groups", tenant)
		}
		for _, s := range svcs {
			if got := path(s, "redis"); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: service group %v redis = %v, want %v", tenant, path(s, "name"), got, want)
			}
		}
	}
}

// No rendered object (comments aside) names the shared demo-redis.
func TestNoTemplateUsesSharedRedis(t *testing.T) {
	for _, tenant := range demoTenants {
		for _, d := range mustRenderTenantSite(t, tenant) {
			b, err := yaml.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), "demo-redis") {
				t.Errorf("%s: %s names demo-redis:\n%s", tenant, docID(d), b)
			}
		}
	}
}

// Conversation context (held referrals, Poppy) is kept in the tenant's Redis.
func TestAgentContextUsesWorkspaceRedis(t *testing.T) {
	seen := 0
	for _, tenant := range demoTenants {
		for _, d := range mustRenderTenantSite(t, tenant) {
			if d["kind"] != "AgentRuntime" || path(d, "spec", "context", "type") != "redis" {
				continue
			}
			seen++
			if got := path(d, "spec", "context", "storeRef", "name"); got != "workspace-redis" {
				t.Errorf("%s: %s context storeRef = %v, want workspace-redis", tenant, docID(d), got)
			}
		}
	}
	if seen == 0 {
		t.Error("no AgentRuntime with a Redis context rendered; the test checks nothing")
	}
}

// Ellen's assistant reads its Redis URL from the workspace's Secret.
func TestPersonalAgentUsesWorkspaceRedis(t *testing.T) {
	dep := findDoc(mustRenderTenantSite(t, "ellens-assistant"), "Deployment", "personal-agent")
	if dep == nil {
		t.Fatal("no Deployment/personal-agent")
	}
	c := list(path(dep, "spec", "template", "spec", "containers"))[0]
	var ok bool
	for _, e := range list(path(c, "env")) {
		if path(e, "name") == "REDIS_URL" &&
			path(e, "valueFrom", "secretKeyRef", "name") == "workspace-redis" &&
			path(e, "valueFrom", "secretKeyRef", "key") == "url" {
			ok = true
		}
	}
	if !ok {
		t.Errorf("want env REDIS_URL from workspace-redis/url: %v", path(c, "env"))
	}
	args, _ := yaml.Marshal(path(c, "args"))
	if !strings.Contains(string(args), "$(REDIS_URL)") {
		t.Errorf("--redis-url must take $(REDIS_URL):\n%s", args)
	}
}

// Unset, the services would fall back to the operator's default Redis, the
// shared one: the render refuses instead.
func TestWorkspaceWithoutRedisRefusesSharedRedis(t *testing.T) {
	out, err := renderTenantSite(t, "larkmere-mutual", "--set", "redis.secretName=")
	if err == nil || !strings.Contains(out, "workspace-redis") {
		t.Errorf("want a render error naming workspace-redis, got %v:\n%.400s", err, out)
	}
}

// The Halvern catalogue proxies to a site in each other tenant. Each of those
// tenants admits just that pod, from just that namespace, on the site's port
// and on HBONE (15008): the tenants are ambient with a waypoint, so meshed
// traffic reaches the waypoint on 15008, never the site's port.
func TestCatalogueAllowFromIsNarrow(t *testing.T) {
	for _, tenant := range []string{"larkmere-mutual", "wrenmoor-energy", "ellens-assistant"} {
		np := path(workspaceOf(t, mustRenderTenantSite(t, tenant)), "spec", "networkPolicy")
		rules := list(path(np, "allowFrom"))
		if len(rules) != 1 {
			t.Errorf("%s: want one allowFrom rule (the catalogue), got %v", tenant, rules)
			continue
		}
		r := rules[0]
		peers := list(path(r, "peers"))
		ports := list(path(r, "ports"))
		if len(peers) != 1 ||
			path(peers[0], "namespaceSelector", "matchLabels", "kubernetes.io/metadata.name") != "halvern-partners" ||
			path(peers[0], "podSelector", "matchLabels", "app.kubernetes.io/name") != "demo-catalogue" ||
			len(ports) != 2 || path(ports[0], "port") != 8080 || path(ports[1], "port") != 15008 {
			t.Errorf("%s: allowFrom must be the halvern-partners demo-catalogue pod on 8080 and HBONE 15008 only: %v", tenant, r)
		}
	}
	for _, tenant := range []string{"halvern-partners", "halvern-research"} {
		np := path(workspaceOf(t, mustRenderTenantSite(t, tenant)), "spec", "networkPolicy")
		if r := list(path(np, "allowFrom")); len(r) != 0 {
			t.Errorf("%s: nothing outside it needs in, got allowFrom %v", tenant, r)
		}
	}
}

// halvern-partners' own isolation stops its egress to other tenants, so the
// catalogue's namespace may send to exactly the three it proxies, on the
// site's port and HBONE; each of those admits only the catalogue pod.
func TestCatalogueEgressToProxiedTenants(t *testing.T) {
	np := path(workspaceOf(t, mustRenderTenantSite(t, "halvern-partners")), "spec", "networkPolicy")
	got := map[string]bool{}
	for _, r := range list(path(np, "allowTo")) {
		peers := list(path(r, "peers"))
		if len(peers) != 1 {
			continue
		}
		name, _ := path(peers[0], "namespaceSelector", "matchLabels", "kubernetes.io/metadata.name").(string)
		if name == "" || name == "istio-system" {
			continue
		}
		ports := list(path(r, "ports"))
		if len(ports) != 2 || path(ports[0], "port") != 8080 || path(ports[1], "port") != 15008 {
			t.Errorf("egress to %s must be 8080 and 15008 only: %v", name, r)
		}
		got[name] = true
	}
	for _, want := range []string{"larkmere-mutual", "wrenmoor-energy", "ellens-assistant"} {
		if !got[want] {
			t.Errorf("no egress rule to %s: %v", want, np)
		}
	}
	if len(got) != 3 {
		t.Errorf("egress to other tenants must be exactly the three proxied: %v", got)
	}
}

// decodeRender decodes a render as multi-document YAML, dropping empty documents.
func decodeRender(t *testing.T, s string) []map[string]any {
	t.Helper()
	var docs []map[string]any
	dec := yaml.NewDecoder(strings.NewReader(s))
	for {
		var d map[string]any
		err := dec.Decode(&d)
		if err == io.EOF {
			return docs
		}
		if err != nil {
			t.Fatalf("render is not YAML: %v", err)
		}
		if d != nil {
			docs = append(docs, d)
		}
	}
}

func docID(d map[string]any) string {
	md, _ := d["metadata"].(map[string]any)
	return fmt.Sprintf("%v/%v", d["kind"], md["name"])
}
