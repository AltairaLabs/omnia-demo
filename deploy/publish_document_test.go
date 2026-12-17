package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

// The tests drive hack/publish-document.sh against scripttest's fake kubectl,
// with two more fakes in front of it:
//   - kubectl port-forward prints kubectl's "Forwarding from" line for a free
//     port (43210) and stays up until killed; FAKE_PF_FAIL makes it fail;
//   - kubectl get job answers each poll from $FAKE_DIR/job.seq, one line of
//     "<succeeded>/<Failed condition status>" per call, the last repeating
//     (default "1/", a Job that has succeeded);
//   - kubectl get jobs (the active-run check) answers each poll from
//     $FAKE_DIR/active.seq, one line per call of space-separated
//     "<job>=<active>" entries, the last repeating (default: no Jobs);
//     FAKE_JOBS_FAIL makes it fail;
//   - curl answers /healthz with "ok" and any write with the status in
//     FAKE_HTTP_CODE (default 201), logging its argv to $FAKE_LOG.
const publishFakes = `f="$(mktemp -d)"; export REAL_KUBECTL="$(command -v kubectl)"
cat >"$f/kubectl" <<'EOS'
#!/usr/bin/env bash
case " $* " in
  *" port-forward "*)
    printf 'kubectl %s\n' "$*" >>"$FAKE_LOG"
    if [ -n "${FAKE_PF_FAIL:-}" ]; then echo "Unable to listen on port: address already in use" >&2; exit 1; fi
    echo "Forwarding from 127.0.0.1:43210 -> 8080"
    exec /bin/sleep 60
    ;;
  *" get jobs "*)
    printf 'kubectl %s\n' "$*" >>"$FAKE_LOG"
    [ -z "${FAKE_JOBS_FAIL:-}" ] || { echo "forbidden" >&2; exit 1; }
    seq="$FAKE_DIR/active.seq"
    [ -f "$seq" ] || exit 0
    head -n 1 "$seq" | tr ' ' '\n'
    if [ "$(wc -l <"$seq")" -gt 1 ]; then tail -n +2 "$seq" >"$seq.t"; mv "$seq.t" "$seq"; fi
    exit 0
    ;;
  *" get job "*)
    printf 'kubectl %s\n' "$*" >>"$FAKE_LOG"
    seq="$FAKE_DIR/job.seq"
    [ -f "$seq" ] || { echo "1/"; exit 0; }
    head -n 1 "$seq"
    if [ "$(wc -l <"$seq")" -gt 1 ]; then tail -n +2 "$seq" >"$seq.t"; mv "$seq.t" "$seq"; fi
    exit 0
    ;;
esac
exec "$REAL_KUBECTL" "$@"
EOS
cat >"$f/curl" <<'EOS'
#!/usr/bin/env bash
if [ -n "${HDR_COPY:-}" ]; then for a in "$@"; do case "$a" in @*) cat "${a#@}" >>"$HDR_COPY";; esac; done; fi
printf 'curl %s\n' "$*" >>"$FAKE_LOG"
case "${!#}" in
  */healthz) printf ok ;;
  *) printf '%s' "${FAKE_HTTP_CODE:-201}" ;;
esac
EOS
cat >"$f/sleep" <<'EOS'
#!/usr/bin/env bash
exit 0
EOS
chmod +x "$f"/*; export PATH="$f:$PATH"
`

func runPublish(t *testing.T, env map[string]string, args string) scripttest.Result {
	t.Helper()
	dir := t.TempDir()
	site := filepath.Join(dir, "site.yaml")
	if err := os.WriteFile(site, []byte("cloud: other\nkubeContext: site-ctx\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "flood-claims.md"), []byte("# Flood\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if seq := env["JOB_SEQ"]; seq != "" {
		if err := os.WriteFile(filepath.Join(dir, "job.seq"), []byte(seq), 0o644); err != nil {
			t.Fatal(err)
		}
		delete(env, "JOB_SEQ")
	}
	if seq := env["ACTIVE_SEQ"]; seq != "" {
		if err := os.WriteFile(filepath.Join(dir, "active.seq"), []byte(seq), 0o644); err != nil {
			t.Fatal(err)
		}
		delete(env, "ACTIVE_SEQ")
	}
	all := map[string]string{"SITE": site, "FAKE_DIR": dir, "PUBLISH_POLL_SECONDS": "5"}
	for k, v := range env {
		all[k] = v
	}
	args = strings.ReplaceAll(args, "@FILE", "'"+filepath.Join(dir, "flood-claims.md")+"'")
	return scripttest.RunFull(t, publishFakes+"bash ../hack/publish-document.sh "+args, all, nil)
}

const publishArgs = "@FILE larkmere-mutual member-guidance"

// The page goes up, then a run is started, then it is waited for, in that
// order, every kubectl call naming the site's context.
func TestPublishPutsThenStartsAndWaitsForARun(t *testing.T) {
	r := runPublish(t, nil, publishArgs)
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	order := []int{
		logIndex(r.Log, " port-forward svc/intranet :8080"),
		logIndex(r.Log, "curl", "/healthz"),
		logIndex(r.Log, "curl", "-X PUT", "http://127.0.0.1:43210/docs/member-guidance/flood-claims"),
		logIndex(r.Log, " get jobs -l app.kubernetes.io/name=memory-ingest "),
		logIndex(r.Log, " create job --from=cronjob/memory-ingest memory-ingest-publish-"),
		logIndex(r.Log, " get job memory-ingest-publish-"),
	}
	for i, at := range order {
		if at < 0 || (i > 0 && at < order[i-1]) {
			t.Fatalf("step %d out of order (%v): %v", i, order, r.Log)
		}
	}
	// The smoke spec reads this line to know it put the page up itself.
	if !strings.Contains(r.Out, "==> wrote /docs/member-guidance/flood-claims\n") {
		t.Errorf("want the wrote line:\n%s", r.Out)
	}
	for _, l := range r.Log {
		if strings.HasPrefix(l, "kubectl ") && !strings.HasPrefix(l, "kubectl --context site-ctx -n larkmere-mutual ") {
			t.Errorf("kubectl call without the site's context and namespace: %s", l)
		}
	}
}

// CONTEXT overrides the site's context; an ambient KUBE_CONTEXT is ignored.
func TestPublishContextOverrideAndAmbient(t *testing.T) {
	r := runPublish(t, map[string]string{"CONTEXT": "other-ctx", "KUBE_CONTEXT": "ambient"}, publishArgs)
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	for _, l := range r.Log {
		if strings.HasPrefix(l, "kubectl ") && !strings.HasPrefix(l, "kubectl --context other-ctx ") {
			t.Errorf("kubectl call not on CONTEXT: %s", l)
		}
	}
}

// Content the intranet already holds answers 200: nothing is written, but a
// run is still started and waited for, so a rerun after a failed wait makes
// memory consistent.
func TestPublishUnchangedStillChecksMemory(t *testing.T) {
	r := runPublish(t, map[string]string{"FAKE_HTTP_CODE": "200"}, publishArgs)
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	if !strings.Contains(r.Out, "already published; checking memory is up to date") || strings.Contains(r.Out, "==> wrote ") {
		t.Errorf("want the already-published notice and no wrote line:\n%s", r.Out)
	}
	if logIndex(r.Log, " create job") < 0 || logIndex(r.Log, " get job ") < 0 {
		t.Errorf("an unchanged page must still start and wait for a run: %v", r.Log)
	}
}

func TestRemoveDeletesThenStartsAndWaitsForARun(t *testing.T) {
	r := runPublish(t, map[string]string{"FAKE_HTTP_CODE": "204"}, "--remove flood-claims larkmere-mutual member-guidance")
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	order := []int{
		logIndex(r.Log, "curl", "-X DELETE", "http://127.0.0.1:43210/docs/member-guidance/flood-claims"),
		logIndex(r.Log, " create job --from=cronjob/memory-ingest"),
		logIndex(r.Log, " get job memory-ingest-publish-"),
	}
	for i, at := range order {
		if at < 0 || (i > 0 && at < order[i-1]) {
			t.Fatalf("step %d out of order (%v): %v", i, order, r.Log)
		}
	}
}

// A seed page cannot be removed: the script says so and starts nothing.
func TestRemoveSeedPageFails(t *testing.T) {
	r := runPublish(t, map[string]string{"FAKE_HTTP_CODE": "409"}, "--remove claims-handling larkmere-mutual member-guidance")
	if r.Err == nil || !strings.Contains(r.Out, "seed page") {
		t.Fatalf("want a failure naming the seed page: %v\n%s", r.Err, r.Out)
	}
	if logIndex(r.Log, " create job") >= 0 {
		t.Errorf("no run for a refused removal: %v", r.Log)
	}
}

// A page that is not there: a 404 still starts and waits for a run.
func TestRemoveAbsentPageStillChecksMemory(t *testing.T) {
	r := runPublish(t, map[string]string{"FAKE_HTTP_CODE": "404"}, "--remove flood-claims larkmere-mutual member-guidance")
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	if !strings.Contains(r.Out, "not published; checking memory is up to date") {
		t.Errorf("want the not-published notice:\n%s", r.Out)
	}
	if logIndex(r.Log, " create job") < 0 || logIndex(r.Log, " get job ") < 0 {
		t.Errorf("an absent page must still start and wait for a run: %v", r.Log)
	}
}

// The Job succeeds after a few polls: the script keeps polling until then.
func TestPublishPollsUntilTheJobSucceeds(t *testing.T) {
	r := runPublish(t, map[string]string{"JOB_SEQ": "/\n/\n1/\n"}, publishArgs)
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	polls := 0
	for _, l := range r.Log {
		if strings.Contains(l, " get job memory-ingest-publish-") {
			polls++
		}
	}
	if polls != 3 {
		t.Errorf("want 3 polls, got %d: %v", polls, r.Log)
	}
}

// A Job with the Failed condition stops the wait at once (no 12-minute wait),
// shows its last log lines and exits non-zero.
func TestPublishFailedJobStopsAtOnceAndShowsLogs(t *testing.T) {
	r := runPublish(t, map[string]string{"JOB_SEQ": "/\n/True\n"}, publishArgs)
	if r.Err == nil {
		t.Fatalf("want a non-zero exit:\n%s", r.Out)
	}
	polls := 0
	for _, l := range r.Log {
		if strings.Contains(l, " get job memory-ingest-publish-") {
			polls++
		}
	}
	if polls != 2 {
		t.Errorf("want to stop at the second poll, got %d polls: %v", polls, r.Log)
	}
	if logIndex(r.Log, " logs job/memory-ingest-publish-", "--tail 20") < 0 {
		t.Errorf("the failed run's logs were not shown: %v", r.Log)
	}
	if logIndex(r.Log, " wait ") >= 0 {
		t.Errorf("must not use kubectl wait: %v", r.Log)
	}
}

// A Job that never finishes is given up on after 12 minutes of polling.
func TestPublishGivesUpOnAJobThatNeverFinishes(t *testing.T) {
	r := runPublish(t, map[string]string{"JOB_SEQ": "/\n", "PUBLISH_POLL_SECONDS": "240"}, publishArgs)
	if r.Err == nil {
		t.Fatalf("want a non-zero exit:\n%s", r.Out)
	}
	polls := 0
	for _, l := range r.Log {
		if strings.Contains(l, " get job memory-ingest-publish-") {
			polls++
		}
	}
	if polls != 3 {
		t.Errorf("want 3 polls (720s / 240s), got %d", polls)
	}
	if logIndex(r.Log, " logs job/") < 0 {
		t.Errorf("logs not shown: %v", r.Log)
	}
}

// A run already active (scheduled, or another publish) may have listed the
// intranet before the write: the script waits until no memory-ingest Job is
// active before it creates its own. Jobs that finished (active empty or 0)
// do not count.
func TestPublishWaitsForActiveRunsFirst(t *testing.T) {
	r := runPublish(t, map[string]string{
		"ACTIVE_SEQ": "memory-ingest-29000000=1 memory-ingest-old=\nmemory-ingest-29000000=1\nmemory-ingest-29000000= memory-ingest-old=0\n",
	}, publishArgs)
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	checks, last := 0, -1
	for i, l := range r.Log {
		if strings.Contains(l, " get jobs -l app.kubernetes.io/name=memory-ingest ") {
			checks++
			last = i
		}
	}
	putAt := logIndex(r.Log, "curl", "-X PUT")
	createAt := logIndex(r.Log, " create job --from=cronjob/memory-ingest")
	if checks != 3 || putAt < 0 || createAt < 0 || !(putAt < last && last < createAt) {
		t.Fatalf("want 3 checks between the write and the create (checks=%d put=%d last=%d create=%d): %v", checks, putAt, last, createAt, r.Log)
	}
}

// A run that stays active is given up on after 12 minutes: no run is started.
func TestPublishGivesUpOnAnActiveRun(t *testing.T) {
	r := runPublish(t, map[string]string{"ACTIVE_SEQ": "memory-ingest-29000000=1\n", "PUBLISH_POLL_SECONDS": "240"}, publishArgs)
	if r.Err == nil || !strings.Contains(r.Out, "not starting another") {
		t.Fatalf("want a failure naming the active run: %v\n%s", r.Err, r.Out)
	}
	checks := 0
	for _, l := range r.Log {
		if strings.Contains(l, " get jobs -l app.kubernetes.io/name=memory-ingest -o ") {
			checks++
		}
	}
	if checks != 3 {
		t.Errorf("want 3 checks (720s / 240s), got %d: %v", checks, r.Log)
	}
	if logIndex(r.Log, " create job") >= 0 {
		t.Errorf("started a run beside an active one: %v", r.Log)
	}
}

// Jobs that cannot be read stop the script at once: no run is started.
func TestPublishUnreadableJobsStops(t *testing.T) {
	r := runPublish(t, map[string]string{"FAKE_JOBS_FAIL": "1"}, publishArgs)
	if r.Err == nil || logIndex(r.Log, " create job") >= 0 {
		t.Fatalf("want a failure and no run: %v %v\n%s", r.Err, r.Log, r.Out)
	}
}

// A port-forward that dies stops the script before any write.
func TestPublishDeadForwardStopsBeforeAnyPut(t *testing.T) {
	r := runPublish(t, map[string]string{"FAKE_PF_FAIL": "1"}, publishArgs)
	if r.Err == nil || !strings.Contains(r.Out, "did not start") {
		t.Fatalf("want a failure saying the port-forward did not start: %v\n%s", r.Err, r.Out)
	}
	if logIndex(r.Log, "curl") >= 0 || logIndex(r.Log, " create job") >= 0 {
		t.Errorf("nothing may be written after a dead forward: %v", r.Log)
	}
}

// DRY_RUN=1 prints each write and contacts nothing.
func TestPublishDryRunWritesNothing(t *testing.T) {
	r := runPublish(t, map[string]string{"DRY_RUN": "1"}, publishArgs)
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	if len(r.Log) != 0 {
		t.Errorf("a dry run must call nothing: %v", r.Log)
	}
	for _, want := range []string{"DRY_RUN: PUT /docs/member-guidance/flood-claims", "DRY_RUN: wait for active memory-ingest runs", "DRY_RUN: kubectl --context site-ctx -n larkmere-mutual create job", "DRY_RUN: wait for job/"} {
		if !strings.Contains(r.Out, want) {
			t.Errorf("want %q in:\n%s", want, r.Out)
		}
	}
}

func TestPublishRejectsBadNames(t *testing.T) {
	r := runPublish(t, nil, "@FILE larkmere-mutual ../x")
	if r.Err == nil || !strings.Contains(r.Out, "invalid folder") {
		t.Fatalf("want an invalid folder error: %v\n%s", r.Err, r.Out)
	}
	if len(r.Log) != 0 {
		t.Errorf("nothing may run first: %v", r.Log)
	}
}

// In-cluster (the demo-actions service): no site file and no port-forward;
// the write goes through the API server's service proxy with the pod's own
// ServiceAccount token, which needs services/proxy on intranet and nothing
// on the network.
func runPublishInCluster(t *testing.T, env map[string]string, args string) (scripttest.Result, string) {
	t.Helper()
	sa := t.TempDir()
	if err := os.WriteFile(filepath.Join(sa, "token"), []byte("tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sa, "ca.crt"), []byte("ca"), 0o600); err != nil {
		t.Fatal(err)
	}
	all := map[string]string{"PUBLISH_IN_CLUSTER": "1", "PUBLISH_SA_DIR": sa, "SITE": "/nonexistent/site.yaml"}
	for k, v := range env {
		all[k] = v
	}
	return runPublish(t, all, args), sa
}

const proxyURL = "https://kubernetes.default.svc/api/v1/namespaces/larkmere-mutual/services/intranet:8080/proxy/docs/member-guidance/flood-claims"

func TestPublishInClusterUsesServiceProxy(t *testing.T) {
	r, sa := runPublishInCluster(t, nil, publishArgs)
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	put := logIndex(r.Log, "curl", "-X PUT", "--cacert "+filepath.Join(sa, "ca.crt"), proxyURL)
	if put < 0 {
		t.Fatalf("no PUT through the service proxy: %v", r.Log)
	}
	if logIndex(r.Log, "port-forward") >= 0 || logIndex(r.Log, "/healthz") >= 0 {
		t.Errorf("in-cluster must not port-forward: %v", r.Log)
	}
	if strings.Contains(r.Log[put], "tok") {
		t.Errorf("the token is on curl's command line: %s", r.Log[put])
	}
	if logIndex(r.Log, " create job --from=cronjob/memory-ingest") < put {
		t.Errorf("no ingest run after the write: %v", r.Log)
	}
	for _, l := range r.Log {
		if strings.HasPrefix(l, "kubectl ") && strings.Contains(l, "--context") {
			t.Errorf("in-cluster kubectl names a context: %s", l)
		}
	}
}

func TestRemoveInClusterUsesServiceProxy(t *testing.T) {
	r, _ := runPublishInCluster(t, map[string]string{"FAKE_HTTP_CODE": "204"}, "--remove flood-claims larkmere-mutual member-guidance")
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	if logIndex(r.Log, "curl", "-X DELETE", proxyURL) < 0 {
		t.Fatalf("no DELETE through the service proxy: %v", r.Log)
	}
}

// From the demo actions service the write acts as the tenant's runner: the
// header file curl reads carries Impersonate-User.
func TestPublishInClusterImpersonates(t *testing.T) {
	f := t.TempDir() + "/hdr"
	r, _ := runPublishInCluster(t, map[string]string{"PUBLISH_IMPERSONATE": "system:serviceaccount:larkmere-mutual:demo-actions-runner", "HDR_COPY": f}, publishArgs)
	if r.Err != nil {
		t.Fatalf("%v\n%s", r.Err, r.Out)
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatalf("no header file was read: %v", err)
	}
	if !strings.Contains(string(b), "Impersonate-User: system:serviceaccount:larkmere-mutual:demo-actions-runner") {
		t.Errorf("headers:\n%s", b)
	}
}
