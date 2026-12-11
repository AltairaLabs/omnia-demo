#!/usr/bin/env bash
# Put the live demo install into the state the platform-operator clips start
# from, or back to its standing state afterwards.
#
#   KUBE_CONTEXT=<ctx> hack/operator-demo.sh prep
#   KUBE_CONTEXT=<ctx> hack/operator-demo.sh reset
#   make operator-demo-prep | operator-demo-reset      (pass KUBE_CONTEXT for you)
#
# prep: canary back on 1.0.0 with callers stopped; the flood-claims page taken
# off Larkmere's intranet; Halvern's build-loop take deleted; then the research
# run is started and left running until the Halvern research workspace's
# WithinBudget condition reads DailyBudgetExceeded (polled every 15s, for at
# most 15 minutes). It is NOT stopped: the clips start from a workspace that is
# already over budget, and research-run keeps firing so the budget gate skips
# each fire (WorkspaceBudgetExceeded); a skipped fire spends nothing. `reset`
# suspends it again.
#
# reset: research run suspended, canary reset, and the flood-claims page
# published again, the standing setup (demos/personal-agent/RUNBOOK.md).
#
# Every kubectl names KUBE_CONTEXT. The make targets take it as a command-line
# variable (it overrides the site file's kubeContext) and publish-document.sh
# as CONTEXT; an ambient context is never used and never changed. Removing a
# page that is not published is not an error: publish-document.sh answers 404
# with "is not published", checks memory and exits 0. DRY_RUN=1 prints every
# command instead of running it, and the budget poll is printed once.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(dirname "$here")"
cd "$root"

usage="usage: KUBE_CONTEXT=<ctx> hack/operator-demo.sh prep|reset"
mode="${1:-}"
case "$mode" in prep | reset) ;; *)
  echo "$usage" >&2
  exit 2
  ;;
esac
if [ -z "${KUBE_CONTEXT:-}" ]; then
  echo "KUBE_CONTEXT is required: the kube context of the install to act on. $usage" >&2
  exit 2
fi

# run <cmd...>: execute, or print "DRY_RUN: <cmd>" when DRY_RUN=1. (Not
# deploy/lib/lib.sh: sourcing that reads the site file, which this does not need.)
run() {
  if [ "${DRY_RUN:-0}" = 1 ]; then echo "DRY_RUN: $*"; else "$@"; fi
}

mk() { run make "KUBE_CONTEXT=$KUBE_CONTEXT" "$@"; }
publish() { run env "CONTEXT=$KUBE_CONTEXT" hack/publish-document.sh "$@"; }

budget_reason() {
  kubectl --context "$KUBE_CONTEXT" get workspace halvern-research \
    -o jsonpath='{.status.conditions[?(@.type=="WithinBudget")].reason}'
}

wait_over_budget() {
  if [ "${DRY_RUN:-0}" = 1 ]; then
    echo "DRY_RUN: kubectl --context $KUBE_CONTEXT get workspace halvern-research -o jsonpath={.status.conditions[?(@.type==\"WithinBudget\")].reason} (every 15s until DailyBudgetExceeded, at most 15m)"
    return 0
  fi
  local reason="" _
  for _ in $(seq 1 60); do
    reason="$(budget_reason 2>/dev/null || true)"
    [ "$reason" != DailyBudgetExceeded ] || return 0
    sleep 15
  done
  mk research-stop
  echo "halvern-research did not reach DailyBudgetExceeded in 15m; last WithinBudget reason: '${reason:-none}'" >&2
  return 1
}

case "$mode" in
  prep)
    mk canary-reset
    publish --remove flood-claims larkmere-mutual member-guidance
    mk build-loop-reset
    mk research-start
    wait_over_budget
    echo "==> canary: pii-chat on 1.0.0, no rollout, callers stopped"
    echo "==> larkmere-mutual: flood-claims page not published"
    echo "==> halvern-partners: no build-loop take"
    echo "==> halvern-research: daily budget exceeded, research-run left running so the budget gate skips its fires"
    echo "!!! research-run is LIVE and keeps spending up to the daily budget each day until you run: make KUBE_CONTEXT=$KUBE_CONTEXT operator-demo-reset"
    ;;
  reset)
    mk research-stop
    mk canary-reset
    publish demos/claims-triage/flood-claims.md larkmere-mutual member-guidance
    echo "==> halvern-research: research-run suspended"
    echo "==> canary: pii-chat on 1.0.0, callers stopped"
    echo "==> larkmere-mutual: flood-claims page published"
    ;;
esac
