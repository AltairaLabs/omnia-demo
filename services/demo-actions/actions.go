package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// A tenant declares its actions in ConfigMaps labelled actionsLabel, in its own
// namespace (the omnia-demo chart's demo-actions-tenant.yaml):
//
//	action.<name>   the bash snippet
//	timeout.<name>  optional Go duration (default defaultTimeout)
//	file.<file>     a file the snippets read as $ACTION_FILES/<file>
const (
	actionsLabel   = "omnia-demo.altairalabs.ai/actions=true"
	defaultTimeout = 15 * time.Minute
)

// ErrNoAction: the namespace declares no action by that name.
var ErrNoAction = errors.New("no such action")

// Action is one declared snippet and what it needs to run.
type Action struct {
	Script  string
	Files   map[string]string
	Timeout time.Duration
}

// LookupFunc finds an action; the server takes one so tests can stub it.
type LookupFunc func(ctx context.Context, ns, name string) (Action, error)

// LookupAction reads the namespace's labelled ConfigMaps with kubectl, under
// the service's own ServiceAccount, and returns the action called name. Read
// per request, so a tenant upgrade that adds an action needs no restart.
func LookupAction(ctx context.Context, kubectl, ns, name string) (Action, error) {
	cmd := exec.CommandContext(ctx, kubectl, "-n", ns, "get", "configmap", "-l", actionsLabel, "-o", "json")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return Action{}, fmt.Errorf("reading the actions in %s: %v: %s", ns, err, strings.TrimSpace(stderr.String()))
	}
	var list struct {
		Items []struct {
			Data map[string]string `json:"data"`
		} `json:"items"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return Action{}, fmt.Errorf("reading the actions in %s: %v", ns, err)
	}
	for _, cm := range list.Items {
		script, ok := cm.Data["action."+name]
		if !ok {
			continue
		}
		a := Action{Script: script, Files: map[string]string{}, Timeout: defaultTimeout}
		if t := cm.Data["timeout."+name]; t != "" {
			d, err := time.ParseDuration(t)
			if err != nil {
				return Action{}, fmt.Errorf("action %s/%s: timeout %q: %v", ns, name, t, err)
			}
			a.Timeout = d
		}
		for k, v := range cm.Data {
			if f, ok := strings.CutPrefix(k, "file."); ok {
				a.Files[f] = v
			}
		}
		return a, nil
	}
	return Action{}, ErrNoAction
}
