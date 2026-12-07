package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

// The tests drive hack/rename-embedding-provider.sh against scripttest's fake
// kubectl, with three more fakes in front of it:
//   - kubectl port-forward prints kubectl's "Forwarding from" line for the
//     local port asked for (or 43210 when kubectl is to pick one), records its
//     pid, and stays up until killed; FAKE_PF_FAIL makes it fail to listen;
//   - curl answers /healthz with "ok" (FAKE_HEALTH_FAIL: refused) and each
//     model-change route from $FAKE_DIR/<METHOD>_<path>.seq, one line per
//     call, the last line repeating; a line DIE kills the port-forward and
//     fails like a refused connection. It logs its argv to $FAKE_LOG and the
//     config it reads on stdin (-K -) to $FAKE_DIR/curl.stdin;
//   - sleep returns at once.
const renameFakes = `f="$(mktemp -d)"; export REAL_KUBECTL="$(command -v kubectl)"
cat >"$f/kubectl" <<'EOS'
#!/usr/bin/env bash
case " $* " in
  *" port-forward "*)
    printf 'kubectl %s\n' "$*" >>"$FAKE_LOG"
    if [ -n "${FAKE_PF_FAIL:-}" ]; then echo "Unable to listen on port: address already in use" >&2; exit 1; fi
    spec="${!#}"; local_port="${spec%%:*}"
    echo $$ >"$FAKE_DIR/pf.pid"
    echo "Forwarding from 127.0.0.1:${local_port:-43210} -> 8080"
    echo "Forwarding from [::1]:${local_port:-43210} -> 8080"
    exec /bin/sleep 60
    ;;
esac
exec "$REAL_KUBECTL" "$@"
EOS
cat >"$f/curl" <<'EOS'
#!/usr/bin/env bash
url="${!#}"; method=GET; prev=""
for a in "$@"; do [ "$prev" = -X ] && method="$a"; prev="$a"; done
printf 'curl %s\n' "$*" >>"$FAKE_LOG"
case " $* " in *" -K - "*) cat >>"$FAKE_DIR/curl.stdin" ;; esac
path="${url#http://127.0.0.1:*/}"
if [ "$path" = healthz ]; then
  [ -z "${FAKE_HEALTH_FAIL:-}" ] || exit 7
  printf ok; exit 0
fi
seq="$FAKE_DIR/${method}_${path//\//_}.seq"
[ -f "$seq" ] || { echo '{"status":{"phase":"idle"}}'; exit 0; }
line="$(head -n 1 "$seq")"
if [ "$(wc -l <"$seq")" -gt 1 ]; then tail -n +2 "$seq" >"$seq.t"; mv "$seq.t" "$seq"; fi
if [ "$line" = DIE ]; then kill "$(cat "$FAKE_DIR/pf.pid")"; exit 7; fi
printf '%s\n' "$line"
EOS
cat >"$f/sleep" <<'EOS'
#!/usr/bin/env bash
exit 0
EOS
chmod +x "$f"/*; export PATH="$f:$PATH"
`

const renameScript = `bash ../hack/rename-embedding-provider.sh `

const (
	tokenValue = "tok-SECRET-123"
	crashOld   = `{"level":"error","msg":"memory store","error":"brain: memory_meta does not match configuration: stored model \"azure-foundry-embedding/text-embedding-3-small\" dim 1536, configured model \"embedding/text-embedding-3-small\" dim 1536"}`
)

func phase(p string) string {
	return `{"status":{"phase":"` + p + `","current":{"model":"x/y","dim":1536}}}`
}

func current(model string) string {
	return `{"status":{"phase":"idle","current":{"model":"` + model + `","dim":1536}}}`
}

// renameCase is the cluster as the fakes show it.
type renameCase struct {
	providerRef, nextRef, ready, logs string
	seqs                              map[string][]string // "GET_admin_brain_model-change" -> lines
	env                               map[string]string
	flags                             string // flags before the arguments (--cancel)
}

func runRename(t *testing.T, c renameCase) (res scripttest.Result, curlStdin string) {
	t.Helper()
	dir := t.TempDir()
	for k, lines := range c.seqs {
		if err := os.WriteFile(filepath.Join(dir, k+".seq"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fix := map[string]string{
		"*get_workspace_larkmere-mutual_-o_json":        `{"spec":{"services":[{"name":"default","memory":{}}]}}`,
		"*memory.providerRef.name*":                     c.providerRef,
		"*create_token_memory-larkmere-mutual-default*": tokenValue + "\n",
		"*get_provider_embedding_-o_json":               `{"apiVersion":"omnia.altairalabs.ai/v1alpha1","kind":"Provider","metadata":{"name":"embedding","namespace":"larkmere-mutual","uid":"u"},"spec":{"type":"openai"}}`,
		"*spec.template.spec.containers*":               `["--embedding-provider=azure-foundry-embedding","--next-embedding-provider=embedding"]`,
	}
	if c.nextRef != "" {
		fix["*memory.nextProviderRef.name*"] = c.nextRef
	}
	if c.ready != "" {
		fix["*status.readyReplicas*"] = c.ready
	}
	if c.logs != "" {
		fix["*_logs_deploy_*"] = c.logs
	}
	env := map[string]string{"FAKE_DIR": dir}
	for k, v := range c.env {
		env[k] = v
	}
	res = scripttest.RunFull(t, renameFakes+renameScript+c.flags+" kind-demo larkmere-mutual", env, fix)
	b, _ := os.ReadFile(filepath.Join(dir, "curl.stdin"))
	return res, string(b)
}

// writes are the calls that change the cluster or memory-api's store.
func writes(log []string) []string {
	var w []string
	for _, l := range log {
		for _, s := range []string{" apply ", " patch ", " delete ", "-X POST"} {
			if strings.Contains(l, s) {
				w = append(w, l)
				break
			}
		}
	}
	return w
}

func logIndex(log []string, parts ...string) int {
	for i, l := range log {
		ok := true
		for _, p := range parts {
			ok = ok && strings.Contains(l, p)
		}
		if ok {
			return i
		}
	}
	return -1
}

// A tenant whose store is already on the new Provider: nothing to do, and
// nothing written (the review's I1: a rerun used to take memory down).
func TestRenameAlreadyMovedIsNoOp(t *testing.T) {
	r, _ := runRename(t, renameCase{
		providerRef: "embedding", ready: "1",
		seqs: map[string][]string{"GET_admin_brain_model-change": {current("embedding/text-embedding-3-small")}},
	})
	if r.Err != nil || !strings.Contains(r.Out, "already on embedding") {
		t.Fatalf("want exit 0 saying it is already on embedding: %v\n%s", r.Err, r.Out)
	}
	if w := writes(r.Log); len(w) != 0 {
		t.Errorf("a finished tenant must not be written to: %v", w)
	}
}

// memory-api not serving because its store is under the old name: the move
// runs, start to finish, and the token never reaches a command line.
func TestRenameMovesOnTheOldNamesRefusal(t *testing.T) {
	r, stdin := runRename(t, renameCase{
		providerRef: "embedding", logs: crashOld,
		seqs: map[string][]string{
			"GET_admin_brain_model-change":         {phase("idle"), phase("filling"), phase("swapped"), phase("idle")},
			"POST_admin_brain_model-change":        {phase("filling")},
			"POST_admin_brain_model-change_finish": {phase("idle")},
		},
	})
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	order := []int{
		logIndex(r.Log, " apply -f -"),
		logIndex(r.Log, " patch workspace ", `"op":"add"`, "nextProviderRef"),
		logIndex(r.Log, " port-forward deploy/memory-larkmere-mutual-default :8080"),
		logIndex(r.Log, "curl", "-X POST", "/admin/brain/model-change"),
		logIndex(r.Log, "curl", "-X POST", "/model-change/finish"),
		logIndex(r.Log, " patch workspace ", `"op":"remove"`, "nextProviderRef"),
		logIndex(r.Log, " delete provider azure-foundry-embedding"),
	}
	for i, at := range order {
		if at < 0 || (i > 0 && at < order[i-1]) {
			t.Fatalf("step %d out of order (%v): %v", i, order, r.Log)
		}
	}
	copied := false
	for _, m := range r.Stdin {
		copied = copied || strings.Contains(m, `"name": "azure-foundry-embedding"`)
	}
	if !copied {
		t.Errorf("the copy applied must carry the old name: %v", r.Stdin)
	}
	for _, l := range r.Log {
		if strings.Contains(l, tokenValue) || strings.Contains(l, "Bearer") {
			t.Errorf("token on a command line: %s", l)
		}
	}
	if !strings.Contains(stdin, `header = "Authorization: Bearer `+tokenValue+`"`) {
		t.Errorf("curl did not read the header from stdin: %q", stdin)
	}
	if !strings.Contains(r.Out, "memory on embedding") {
		t.Errorf("no closing line:\n%s", r.Out)
	}
}

// memory-api serving on the old name (the old pod still up): the move runs.
func TestRenameMovesWhenServingTheOldName(t *testing.T) {
	r, _ := runRename(t, renameCase{
		providerRef: "embedding", ready: "1",
		seqs: map[string][]string{
			"GET_admin_brain_model-change": {current("azure-foundry-embedding/text-embedding-3-small"), phase("idle"), phase("swapped")},
		},
	})
	if r.Err != nil || logIndex(r.Log, " apply -f -") < 0 {
		t.Fatalf("want the move to run: %v %v\n%s", r.Err, r.Log, r.Out)
	}
}

// Any other reason memory-api is down stops before a write.
func TestRenameOtherFailureStops(t *testing.T) {
	r, _ := runRename(t, renameCase{providerRef: "embedding", logs: `{"level":"error","error":"dial tcp 10.0.4.5:5432: connection refused"}`})
	if scripttest.ExitCode(r.Err) != 1 || !strings.Contains(r.Out, "stopping") || !strings.Contains(r.Out, "connection refused") {
		t.Fatalf("want exit 1 naming the reason: %v\n%s", r.Err, r.Out)
	}
	if w := writes(r.Log); len(w) != 0 {
		t.Errorf("wrote before stopping: %v", w)
	}
	// A store on a third name is not this script's to move either.
	r, _ = runRename(t, renameCase{
		providerRef: "embedding", ready: "1",
		seqs: map[string][]string{"GET_admin_brain_model-change": {current("other/model")}},
	})
	if scripttest.ExitCode(r.Err) != 1 || len(writes(r.Log)) != 0 {
		t.Errorf("want exit 1 and no write for a store on other/: %v %v\n%s", r.Err, writes(r.Log), r.Out)
	}
}

// A rerun resumes a change already under way: no new copy, no second start.
func TestRenameResumes(t *testing.T) {
	r, _ := runRename(t, renameCase{
		providerRef: "azure-foundry-embedding", nextRef: "embedding",
		seqs: map[string][]string{"GET_admin_brain_model-change": {phase("filling"), phase("indexing"), phase("swapped"), phase("idle")}},
	})
	if r.Err != nil || !strings.Contains(r.Out, "resuming") {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	if logIndex(r.Log, " apply ") >= 0 || logIndex(r.Log, `"op":"add"`) >= 0 {
		t.Errorf("a resume makes no copy and no second patch: %v", r.Log)
	}
	for _, l := range r.Log {
		if strings.HasSuffix(l, "-X POST http://127.0.0.1:43210/admin/brain/model-change") {
			t.Errorf("a resume does not start the change again: %v", r.Log)
		}
	}
	if logIndex(r.Log, "/model-change/finish") < 0 || logIndex(r.Log, `"op":"remove"`) < 0 {
		t.Errorf("a resume finishes: %v", r.Log)
	}
}

// No token leaves before the forward is up and memory-api answers through it.
func TestRenameChecksTheForwardBeforeTheToken(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"port in use":     {"FAKE_PF_FAIL": "1", "PORT": "18086"},
		"healthz refused": {"FAKE_HEALTH_FAIL": "1"},
	} {
		r, _ := runRename(t, renameCase{providerRef: "azure-foundry-embedding", nextRef: "embedding", env: env})
		if r.Err == nil {
			t.Errorf("%s: want a failure:\n%s", name, r.Out)
		}
		if logIndex(r.Log, "create token") >= 0 {
			t.Errorf("%s: a token was made without a checked forward: %v", name, r.Log)
		}
	}
}

// PORT picks the local port; without it kubectl picks a free one.
func TestRenamePort(t *testing.T) {
	r, _ := runRename(t, renameCase{
		providerRef: "azure-foundry-embedding", nextRef: "embedding", env: map[string]string{"PORT": "18086"},
		seqs: map[string][]string{"GET_admin_brain_model-change": {phase("swapped")}},
	})
	if r.Err != nil || logIndex(r.Log, "port-forward", "18086:8080") < 0 || logIndex(r.Log, "http://127.0.0.1:18086/admin/brain/model-change") < 0 {
		t.Errorf("PORT not used: %v %v\n%s", r.Err, r.Log, r.Out)
	}
}

// A forward that dies during the long poll is re-established.
func TestRenameReestablishesTheForward(t *testing.T) {
	r, _ := runRename(t, renameCase{
		providerRef: "azure-foundry-embedding", nextRef: "embedding",
		seqs: map[string][]string{"GET_admin_brain_model-change": {phase("filling"), phase("filling"), "DIE", phase("swapped"), phase("idle")}},
	})
	if r.Err != nil || !strings.Contains(r.Out, "re-establishing") {
		t.Fatalf("want the forward re-established: %v\n%s", r.Err, r.Out)
	}
}

// A phase outside the run (someone cancelled: idle) stops the poll.
func TestRenameStopsOnAPhaseOutsideTheRun(t *testing.T) {
	r, _ := runRename(t, renameCase{
		providerRef: "azure-foundry-embedding", nextRef: "embedding",
		seqs: map[string][]string{"GET_admin_brain_model-change": {phase("filling"), phase("idle")}},
	})
	if scripttest.ExitCode(r.Err) != 1 || !strings.Contains(r.Out, "phase idle") || logIndex(r.Log, "/finish") >= 0 {
		t.Errorf("want exit 1 naming the phase, no finish: %v\n%s", r.Err, r.Out)
	}
}

// --cancel: the cancel route, the Workspace as the chart has it, the copy gone.
func TestRenameCancel(t *testing.T) {
	c, _ := runRename(t, renameCase{
		providerRef: "azure-foundry-embedding", nextRef: "embedding", flags: "--cancel",
		seqs: map[string][]string{"GET_admin_brain_model-change": {phase("filling")}},
	})
	if c.Err != nil {
		t.Fatalf("%v\n%s", c.Err, c.Out)
	}
	cancel := logIndex(c.Log, "-X POST", "/model-change/cancel")
	patch := logIndex(c.Log, " patch workspace ", `"value":{"name":"embedding"}`, `"op":"remove"`, "nextProviderRef")
	del := logIndex(c.Log, " delete provider azure-foundry-embedding")
	if cancel < 0 || patch < cancel || del < patch {
		t.Errorf("want cancel, then the Workspace restored, then the copy deleted: %v", c.Log)
	}
}

// --cancel after the swap would lose the old vectors' way back: refused.
func TestRenameCancelRefusedAfterSwap(t *testing.T) {
	c, _ := runRename(t, renameCase{
		providerRef: "azure-foundry-embedding", nextRef: "embedding", flags: "--cancel",
		seqs: map[string][]string{"GET_admin_brain_model-change": {phase("swapped")}},
	})
	if scripttest.ExitCode(c.Err) != 1 || !strings.Contains(c.Out, "swapped") {
		t.Fatalf("want exit 1 naming swapped: %v\n%s", c.Err, c.Out)
	}
	if w := writes(c.Log); len(w) != 0 {
		t.Errorf("a refused cancel writes nothing: %v", w)
	}
}
