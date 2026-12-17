package main

import (
	"strings"
	"testing"
	"time"
)

func waitDone(t *testing.T, r *Run, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for r.State() == StateRunning {
		if time.Now().After(deadline) {
			t.Fatalf("still running after %v; output %q", within, r.Output())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunCapturesOutputAndSucceeds(t *testing.T) {
	r := NewRunner().Start("ns/a", Action{Script: "echo hi; cat \"$ACTION_FILES/x\"", Files: map[string]string{"x": "there\n"}, Timeout: time.Minute})
	waitDone(t, r, 5*time.Second)
	if r.State() != StateSucceeded || r.Output() != "hi\nthere\n" {
		t.Errorf("state %s output %q", r.State(), r.Output())
	}
}

func TestRunFailsOnNonZeroExit(t *testing.T) {
	r := NewRunner().Start("ns/a", Action{Script: "echo before; false; echo after", Timeout: time.Minute})
	waitDone(t, r, 5*time.Second)
	if r.State() != StateFailed || r.Output() != "before\n" {
		t.Errorf("state %s output %q", r.State(), r.Output())
	}
}

func TestRunTimesOut(t *testing.T) {
	start := time.Now()
	r := NewRunner().Start("ns/a", Action{Script: "echo start; sleep 5", Timeout: 200 * time.Millisecond})
	waitDone(t, r, 2*time.Second)
	if time.Since(start) > 2*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
	if r.State() != StateFailed || !strings.Contains(r.Output(), "start") || !strings.Contains(r.Output(), "timed out") {
		t.Errorf("state %s output %q", r.State(), r.Output())
	}
}

func TestStartWhileRunningReturnsSameRun(t *testing.T) {
	rn := NewRunner()
	a := Action{Script: "sleep 1", Timeout: time.Minute}
	r1 := rn.Start("ns/a", a)
	r2 := rn.Start("ns/a", a)
	if r1 != r2 {
		t.Error("a second press started a second run")
	}
	waitDone(t, r1, 5*time.Second)
}

func TestStartAfterFinishStartsNewRun(t *testing.T) {
	rn := NewRunner()
	a := Action{Script: "true", Timeout: time.Minute}
	r1 := rn.Start("ns/a", a)
	waitDone(t, r1, 5*time.Second)
	r2 := rn.Start("ns/a", a)
	if r1 == r2 {
		t.Error("a finished run was not replaced")
	}
	waitDone(t, r2, 5*time.Second)
	if latest, _ := rn.Latest("ns/a"); latest != r2 {
		t.Error("latest is not the new run")
	}
}

func TestRunEnvironmentIsFixed(t *testing.T) {
	t.Setenv("LEAK", "x")
	r := NewRunner().Start("larkmere-mutual/a", Action{Script: "echo ${LEAK:-unset} $ACTION_NAMESPACE", Timeout: time.Minute})
	waitDone(t, r, 5*time.Second)
	if r.Output() != "unset larkmere-mutual\n" {
		t.Errorf("output %q", r.Output())
	}
}
