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
	b, _ := os.ReadFile(os.Getenv("FAKE_LOG"))
	if !strings.Contains(string(b), "-n larkmere-mutual get configmap -l omnia-demo.altairalabs.ai/actions=true -o json") {
		t.Errorf("kubectl called with %q", b)
	}
}

// Files come only from the ConfigMap that holds the action.
func TestLookupActionFilesFromItsOwnConfigMap(t *testing.T) {
	a, err := LookupAction(context.Background(), fakeKubectl(t, "configmaps.json"), "ns", "reset-claims")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Files) != 0 {
		t.Errorf("files %v", a.Files)
	}
}

func TestLookupActionTimeoutOverride(t *testing.T) {
	a, err := LookupAction(context.Background(), fakeKubectl(t, "configmaps.json"), "ns", "publish-flood-page")
	if err != nil {
		t.Fatal(err)
	}
	if a.Timeout != 25*time.Minute {
		t.Errorf("timeout %v", a.Timeout)
	}
}

func TestLookupActionMissingIsErrNoAction(t *testing.T) {
	_, err := LookupAction(context.Background(), fakeKubectl(t, "configmaps.json"), "ns", "nope")
	if !errors.Is(err, ErrNoAction) {
		t.Errorf("err %v", err)
	}
}

func TestLookupActionKubectlFailureIsNotErrNoAction(t *testing.T) {
	k := fakeKubectl(t, "configmaps.json")
	t.Setenv("FAKE_FAIL", "1")
	_, err := LookupAction(context.Background(), k, "ns", "reset-claims")
	if err == nil || errors.Is(err, ErrNoAction) {
		t.Errorf("err %v", err)
	}
}
