package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Run states.
const (
	StateRunning   = "running"
	StateSucceeded = "succeeded"
	StateFailed    = "failed"
)

// maxOutput caps what a run keeps: a proof is a few lines, a runaway log is
// not worth the pod's memory.
const maxOutput = 1 << 20

// Run is one execution of an action.
type Run struct {
	ID      string
	Started time.Time

	mu       sync.Mutex
	state    string
	ended    time.Time
	exitCode int
	out      []byte
	cut      bool
}

func (r *Run) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	room := maxOutput - len(r.out)
	if len(p) > room {
		r.out = append(r.out, p[:max(room, 0)]...)
		r.cut = true
	} else {
		r.out = append(r.out, p...)
	}
	return len(p), nil
}

func (r *Run) State() string { r.mu.Lock(); defer r.mu.Unlock(); return r.state }

// Ended is zero while running.
func (r *Run) Ended() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.ended }

func (r *Run) ExitCode() int { r.mu.Lock(); defer r.mu.Unlock(); return r.exitCode }

func (r *Run) Output() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cut {
		return string(r.out) + "\n(output cut at 1 MiB)\n"
	}
	return string(r.out)
}

// Runner keeps the latest run of each action and runs at most one at a time.
type Runner struct {
	mu     sync.Mutex
	latest map[string]*Run
	// OnDone, when set, is called after each run ends (the server logs it).
	OnDone func(*Run)
	// SADir is the service's ServiceAccount mount. When set, each snippet runs
	// as its own tenant's runner (<ns>/demo-actions-runner) by impersonation:
	// the tenant's Role is bound to that runner, so a snippet can do nothing
	// outside its own namespace.
	SADir string
}

// runnerUser is the identity a tenant's snippets act as.
func runnerUser(ns string) string { return "system:serviceaccount:" + ns + ":demo-actions-runner" }

// kubeconfig points kubectl at the API server with the service's token,
// acting as the tenant's runner.
func kubeconfig(saDir, ns string) string {
	return `apiVersion: v1
kind: Config
clusters:
  - name: in-cluster
    cluster:
      server: https://kubernetes.default.svc
      certificate-authority: ` + saDir + `/ca.crt
users:
  - name: runner
    user:
      tokenFile: ` + saDir + `/token
      as: ` + runnerUser(ns) + `
contexts:
  - name: runner
    context: { cluster: in-cluster, user: runner, namespace: ` + ns + ` }
current-context: runner
`
}

func NewRunner() *Runner { return &Runner{latest: map[string]*Run{}} }

// Latest is the action's most recent run, running or finished.
func (rn *Runner) Latest(id string) (*Run, bool) {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	r, ok := rn.latest[id]
	return r, ok
}

// Start runs the action, or returns its run if one is still going: a second
// press of the same button lands on the first run.
func (rn *Runner) Start(id string, a Action) *Run {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	if r, ok := rn.latest[id]; ok && r.State() == StateRunning {
		return r
	}
	r := &Run{ID: id, Started: time.Now(), state: StateRunning}
	rn.latest[id] = r
	go rn.run(r, a, rn.SADir)
	return r
}

func (rn *Runner) run(r *Run, a Action, saDir string) {
	code := execute(r, r.ID, a, saDir)
	r.mu.Lock()
	r.exitCode = code
	r.ended = time.Now()
	if code == 0 {
		r.state = StateSucceeded
	} else {
		r.state = StateFailed
	}
	r.mu.Unlock()
	if rn.OnDone != nil {
		rn.OnDone(r)
	}
}

// execute runs the snippet under bash -euo pipefail with its files in a fresh
// directory and a fixed environment: nothing of the service's own environment
// but PATH and the in-cluster API address, and nothing from the request.
func execute(out *Run, id string, a Action, saDir string) int {
	ns, _, _ := strings.Cut(id, "/")
	dir, err := os.MkdirTemp("", "action-")
	if err != nil {
		fmt.Fprintf(out, "could not make the action's directory: %v\n", err)
		return -1
	}
	defer os.RemoveAll(dir)
	for name, content := range a.Files {
		if name != filepath.Base(name) || name == "." || name == ".." {
			fmt.Fprintf(out, "bad file name %q\n", name)
			return -1
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			fmt.Fprintf(out, "could not write %s: %v\n", name, err)
			return -1
		}
	}
	var asRunner []string
	if saDir != "" {
		kc := filepath.Join(dir, ".kubeconfig")
		if err := os.WriteFile(kc, []byte(kubeconfig(saDir, ns)), 0o600); err != nil {
			fmt.Fprintf(out, "could not write the kubeconfig: %v\n", err)
			return -1
		}
		asRunner = []string{"KUBECONFIG=" + kc, "PUBLISH_IMPERSONATE=" + runnerUser(ns)}
	}
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-euo", "pipefail", "-c", a.Script)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"ACTION_FILES=" + dir,
		"ACTION_NAMESPACE=" + ns,
	}
	cmd.Env = append(cmd.Env, asRunner...)
	for _, k := range []string{"KUBERNETES_SERVICE_HOST", "KUBERNETES_SERVICE_PORT", "PUBLISH_IN_CLUSTER"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Stdout = out
	cmd.Stderr = out
	// The snippet runs in its own process group and a timeout kills the whole
	// group: killing only bash would leave a rollout wait, a kubectl or a
	// publish-document running on after the run is reported failed.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// A child that keeps the output pipe open can't hold the run past its end.
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		fmt.Fprintf(out, "\n(timed out after %v)\n", a.Timeout)
		return -1
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	if err != nil {
		fmt.Fprintf(out, "\n%v\n", err)
		return -1
	}
	return 0
}
