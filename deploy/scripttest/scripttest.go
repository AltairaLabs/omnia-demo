// Package scripttest runs the deploy scripts under bash against fake az,
// kubectl and helm binaries (testdata/bin), so any package's tests can drive
// them without touching a cluster or a cloud account.
package scripttest

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// Result is the outcome of a script run. Stdin holds what each call received
// on stdin (e.g. the manifest of `kubectl apply -f -`), keyed by the call's
// index in Log; calls given no stdin are absent.
type Result struct {
	Log   []string
	Out   string
	Err   error
	Stdin map[int]string
}

// Run runs script under bash with the fakes first on PATH, in the calling
// test's directory (the package directory).
//
// The fakes append "<tool> <args>" to $FAKE_LOG, so log is every call in
// order. A read is answered from fixtures: the map key is the call's args
// joined with "_" (spaces and "/" become "_"), or a glob matched against that
// key (e.g. "*identity_show*"). A call whose "<tool> <args>" matches the glob
// in env["FAKE_FAIL"] exits 3, so absent-resource paths can be tested.
// out is stdout and stderr combined. err is non-nil for a non-zero exit.
// SITE, DRY_RUN and FAKE_* are scrubbed from the inherited environment.
func Run(t *testing.T, script string, env map[string]string, fixtures map[string]string) (log []string, out string, err error) {
	t.Helper()
	r := RunFull(t, script, env, fixtures)
	return r.Log, r.Out, r.Err
}

// RunFull is Run that also returns the stdin each call received.
func RunFull(t *testing.T, script string, env map[string]string, fixtures map[string]string) Result {
	t.Helper()
	dir := t.TempDir()
	fixDir := filepath.Join(dir, "fixtures")
	if err := os.MkdirAll(fixDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for k, v := range fixtures {
		if err := os.WriteFile(filepath.Join(fixDir, k+".json"), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	logFile := filepath.Join(dir, "calls.log")
	if err := os.WriteFile(logFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	scriptFile := filepath.Join(dir, "script.sh")
	if err := os.WriteFile(scriptFile, []byte("set -euo pipefail\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", scriptFile)
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if name == "SITE" || name == "DRY_RUN" || strings.HasPrefix(name, "FAKE_") {
			continue
		}
		cmd.Env = append(cmd.Env, kv)
	}
	cmd.Env = append(cmd.Env,
		"PATH="+binDir(t)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_LOG="+logFile,
		"FAKE_FIXTURES="+fixDir,
	)
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	b, runErr := cmd.CombinedOutput()
	res := Result{Out: string(b), Err: runErr, Stdin: map[int]string{}}
	raw, _ := os.ReadFile(logFile)
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if l != "" {
			res.Log = append(res.Log, l)
		}
	}
	for i := range res.Log {
		// The fakes write stdin to <log>.stdin.<n>, n counting from 1.
		if s, rErr := os.ReadFile(logFile + ".stdin." + strconv.Itoa(i+1)); rErr == nil {
			res.Stdin[i] = string(s)
		}
	}
	return res
}

// ExitCode is the exit status of a failed run, or 0.
func ExitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return 0
}

// binDir is testdata/bin beside this file, found from the source path so the
// fakes are on PATH whichever package's tests run.
func binDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("scripttest: cannot locate its own source")
	}
	return filepath.Join(filepath.Dir(file), "testdata", "bin")
}
