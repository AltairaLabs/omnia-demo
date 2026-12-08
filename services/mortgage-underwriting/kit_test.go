package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The incident agent's kit runs against this stub (config.test.arena.yaml,
// hack/arena-with-ops-stub.sh), through test copies of the pack's tools. A
// copy that drifts from the pack tests a tool the agent never sees; a route
// that drifts from the chart's tests a call the cluster never makes. Either
// way the kit can pass while the live demo fails, which is how it missed the
// incident agent rolling back a service nobody asked about.
const (
	shippedTools = "../../demos/incident-agent/arena/tools"
	kitTools     = "../../demos/incident-agent/arena/test/tools"
	chartTools   = "../../charts/omnia-demo/templates/incident-agent-tools.yaml"
)

// TestKitToolsMatchShipped: every test tool is its shipped tool, word for
// word, bar the binding. Regenerate with hack/gen-incident-test-tools.py.
func TestKitToolsMatchShipped(t *testing.T) {
	shipped, _ := filepath.Glob(filepath.Join(shippedTools, "*.tool.yaml"))
	if len(shipped) == 0 {
		t.Fatal("no shipped tools found")
	}
	for _, path := range shipped {
		name := filepath.Base(path)
		want, got := kitToolSpec(t, path), kitToolSpec(t, filepath.Join(kitTools, name))
		for _, k := range []string{"name", "description", "input_schema", "output_schema", "action_scope", "timeout_ms"} {
			if !reflect.DeepEqual(want[k], got[k]) {
				t.Errorf("%s: spec.%s differs from the shipped tool; run hack/gen-incident-test-tools.py", name, k)
			}
		}
		if got["mode"] != "live" || got["http"] == nil {
			t.Errorf("%s: the test tool is not bound to the stub", name)
		}
	}
}

// TestKitToolsCallTheChartsRoutes: each test tool posts to the path the
// chart's ToolRegistry posts to, and this stub serves it.
func TestKitToolsCallTheChartsRoutes(t *testing.T) {
	chart := chartRoutes(t)
	mux := http.NewServeMux()
	newWrenmoor(fixedNow).register(mux)

	kit, _ := filepath.Glob(filepath.Join(kitTools, "*.tool.yaml"))
	if len(kit) == 0 {
		t.Fatal("no kit tools found")
	}
	for _, path := range kit {
		spec := kitToolSpec(t, path)
		tool, _ := spec["name"].(string)
		h, _ := spec["http"].(map[string]any)
		raw, _ := h["url"].(string)
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("%s: url %q: %v", tool, raw, err)
		}
		if want, ok := chart[tool]; !ok {
			t.Errorf("%s: the chart's ToolRegistry has no handler for it", tool)
		} else if u.Path != want {
			t.Errorf("%s: the kit posts to %s, the chart to %s", tool, u.Path, want)
		}
		req, _ := http.NewRequest(http.MethodPost, u.Path, nil)
		if _, pattern := mux.Handler(req); pattern == "" {
			t.Errorf("%s: the stub serves no %s", tool, u.Path)
		}
	}
}

// chartRoutes reads tool name -> endpoint path from the chart's ToolRegistry.
// It is a Helm template, so it is scanned, not parsed: each handler names its
// tool and then its endpoint, {{ $ops }}/ops/....
func chartRoutes(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile(chartTools)
	if err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`^\s+name:\s+([a-z_]+)\s*$`)
	endpoint := regexp.MustCompile(`^\s+endpoint:\s+\{\{\s*\$ops\s*\}\}(\S+)\s*$`)
	routes := map[string]string{}
	tool := ""
	for line := range strings.SplitSeq(string(b), "\n") {
		if m := name.FindStringSubmatch(line); m != nil {
			tool = m[1]
		}
		if m := endpoint.FindStringSubmatch(line); m != nil && tool != "" {
			routes[tool] = m[1]
		}
	}
	if len(routes) == 0 {
		t.Fatalf("%s: no tool routes found", chartTools)
	}
	return routes
}

func kitToolSpec(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Spec map[string]any `yaml:"spec"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return doc.Spec
}
