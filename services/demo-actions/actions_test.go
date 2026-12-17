package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeKubectl points the fake at testdata/<json> and returns its path.
func fakeKubectl(t *testing.T, json string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("testdata", json))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CM_JSON", abs)
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("FAKE_LOG", log)
	k, _ := filepath.Abs("testdata/kubectl")
	return k
}

func TestLookupActionFindsScriptFilesAndTimeout(t *testing.T) {
	k := fakeKubectl(t, "configmaps.json")
	k = fakeKubectl(t, "configmap.json")
	a, err := LookupAction(context.Background(), k, "larkmere-mutual", "flood-rule-on")
	if err != nil {
		t.Fatal(err)
	}
	if a.Script != "kubectl replace -f \"$ACTION_FILES/flood-rule-on.yaml\"\n" {
		t.Errorf("script %q", a.Script)
	}
	if a.Files["flood-rule-on.yaml"] != "kind: ToolPolicy\n" {
		t.Errorf("files %v", a.Files)
	}
	if a.Timeout != 15*time.Minute {
		t.Errorf("timeout %v", a.Timeout)
	}
}

func TestLookupActionTimeoutOverride(t *testing.T) {
	a, err := LookupAction(context.Background(), fakeKubectl(t, "configmap.json"), "ns", "publish-flood-page")
	if err != nil {
		t.Fatal(err)
	}
	if a.Timeout != 25*time.Minute {
		t.Errorf("timeout %v", a.Timeout)
	}
}

func TestLookupActionMissingIsErrNoAction(t *testing.T) {
	_, err := LookupAction(context.Background(), fakeKubectl(t, "configmap.json"), "ns", "nope")
	if !errors.Is(err, ErrNoAction) {
		t.Errorf("err %v", err)
	}
}

// A tenant that isn't installed has no Role for the service (Forbidden) or no
// ConfigMap (NotFound): it has no actions, which the presenter sees as a 404.
func TestLookupActionUninstalledTenantIsErrNoAction(t *testing.T) {
	for _, msg := range []string{
		`Error from server (Forbidden): configmaps "demo-actions" is forbidden: User "system:serviceaccount:hp:demo-actions" cannot get resource "configmaps"`,
		`Error from server (NotFound): configmaps "demo-actions" not found`,
	} {
		k := fakeKubectl(t, "configmaps.json")
		t.Setenv("FAKE_FAIL", msg)
		if _, err := LookupAction(context.Background(), k, "ns", "reset-claims"); !errors.Is(err, ErrNoAction) {
			t.Errorf("%s: err %v", msg, err)
		}
	}
}

func TestLookupActionOtherFailureIsNotErrNoAction(t *testing.T) {
	k := fakeKubectl(t, "configmaps.json")
	t.Setenv("FAKE_FAIL", "Unable to connect to the server: dial tcp: i/o timeout")
	_, err := LookupAction(context.Background(), k, "ns", "reset-claims")
	if err == nil || errors.Is(err, ErrNoAction) {
		t.Errorf("err %v", err)
	}
}

// Only the ConfigMap named demo-actions, which the tenant's release owns: a
// labelled ConfigMap someone else adds declares nothing.
func TestLookupActionReadsOnlyTheReleasesConfigMap(t *testing.T) {
	k := fakeKubectl(t, "configmap.json")
	if _, err := LookupAction(context.Background(), k, "larkmere-mutual", "flood-rule-on"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(os.Getenv("FAKE_LOG"))
	if !strings.Contains(string(b), "-n larkmere-mutual get configmap demo-actions -o json") {
		t.Errorf("kubectl called with %q", b)
	}
}
