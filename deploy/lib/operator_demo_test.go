package lib

import (
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

const operatorDemo = `bash ../../hack/operator-demo.sh `

// Without a context nothing runs, not even a dry run.
func TestOperatorDemoNeedsContext(t *testing.T) {
	for _, mode := range []string{"prep", "reset"} {
		_, out, err := scripttest.Run(t, operatorDemo+mode, map[string]string{"DRY_RUN": "1"}, nil)
		if scripttest.ExitCode(err) != 2 {
			t.Errorf("%s: want exit 2, got %v %q", mode, err, out)
		}
		if !strings.Contains(out, "KUBE_CONTEXT") {
			t.Errorf("%s: output should name KUBE_CONTEXT: %q", mode, out)
		}
		if strings.Contains(out, "make") || strings.Contains(out, "DRY_RUN:") {
			t.Errorf("%s: ran something without a context: %q", mode, out)
		}
	}
}

// inOrder fails unless each want appears in out after the one before it.
func inOrder(t *testing.T, out string, want []string) {
	t.Helper()
	at := 0
	for _, w := range want {
		i := strings.Index(out[at:], w)
		if i < 0 {
			t.Fatalf("want %q after offset %d in:\n%s", w, at, out)
		}
		at += i + len(w)
	}
}

func TestOperatorDemoPrepOrder(t *testing.T) {
	_, out, err := scripttest.Run(t, operatorDemo+"prep", map[string]string{"DRY_RUN": "1", "KUBE_CONTEXT": "ctx-a"}, nil)
	if err != nil {
		t.Fatal(err, out)
	}
	inOrder(t, out, []string{
		"DRY_RUN: make",
		"canary-reset",
		"hack/publish-document.sh --remove flood-claims larkmere-mutual member-guidance",
		"build-loop-reset",
		"research-start",
		`kubectl --context ctx-a get workspace halvern-research -o jsonpath={.status.conditions[?(@.type=="WithinBudget")].reason}`,
		"left running so the budget gate skips its fires",
	})
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := lines[len(lines)-1]
	if !strings.Contains(last, "research-run is LIVE") || !strings.Contains(last, "daily budget") || !strings.Contains(last, "make KUBE_CONTEXT=ctx-a operator-demo-reset") {
		t.Errorf("prep's last line must warn that research-run is live until reset: %q", last)
	}
	if strings.Contains(out, "research-stop") {
		t.Errorf("prep must leave research-run unsuspended: %q", out)
	}
	if strings.Count(out, "\n") < 7 {
		t.Errorf("want a line per state at the end: %q", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "kubectl") && !strings.Contains(l, "--context ctx-a") {
			t.Errorf("kubectl without the context: %q", l)
		}
		if strings.Contains(l, "make") && !strings.Contains(l, "KUBE_CONTEXT=ctx-a") {
			t.Errorf("make without the context: %q", l)
		}
	}
}

func TestOperatorDemoResetOrder(t *testing.T) {
	_, out, err := scripttest.Run(t, operatorDemo+"reset", map[string]string{"DRY_RUN": "1", "KUBE_CONTEXT": "ctx-a"}, nil)
	if err != nil {
		t.Fatal(err, out)
	}
	inOrder(t, out, []string{
		"research-stop",
		"canary-reset",
		"hack/publish-document.sh demos/claims-triage/flood-claims.md larkmere-mutual member-guidance",
	})
}
