#!/usr/bin/env bash
# Publish one page to a tenant's company intranet, the way someone adds a page
# to the company's own site, and have memory able to find it when this returns.
#
#   hack/publish-document.sh <file> <tenant> <folder>
#   hack/publish-document.sh demos/claims-triage/flood-claims.md larkmere-mutual member-guidance
#   hack/publish-document.sh --remove <name> <tenant> <folder>
#   hack/publish-document.sh --remove flood-claims larkmere-mutual member-guidance
#
# It port-forwards the tenant's `intranet` Service (demo-sites), PUTs <file> to
# /docs/<folder>/<basename without .md> (or DELETEs /docs/<folder>/<name>),
# then starts a run of the tenant's memory-ingest CronJob instead of waiting
# for the hourly one and waits for it: the run completes only once memory-api's
# embedding backlog is empty, so the page can be found (or, for --remove, is
# forgotten) when this returns. If the run fails, its last log lines are shown
# and the exit status is non-zero. <folder> and <name> are lowercase letters,
# digits and '-', not starting with '-', at most 63 characters.
#
# STAND-IN (docs/stand-ins.md, "The company's document store"): the company's
# editor adding a page. The intranet has no sign-in on PUT and DELETE: it is
# reachable only through a port-forward, which needs cluster access, and the
# agents have no arbitrary HTTP tool. A real intranet would authenticate the
# editor. Pages added this way are not seed pages: --remove takes them away
# (the intranet refuses to delete a seed page), and that is the reset.
#
# The kube context is kubeContext in site.yaml (SITE overrides the path), the
# cluster of the install this writes to, unless CONTEXT is set explicitly. An
# ambient KUBE_CONTEXT is ignored: a shell left pointing at another cluster
# would write there. A PUT of content the intranet already holds answers 200
# (nothing is written, so nothing is re-embedded), and a DELETE of an absent
# page answers 404; both still start and wait for a run, so a rerun after a
# failed wait makes memory consistent (an unchanged crawl skips by content
# hash, so it costs one quick run). Before starting its run it waits for any
# memory-ingest run already active in the namespace to finish (at most 12
# minutes), so a run that listed the intranet before the write cannot land
# after it. The wait polls the run's Job every PUBLISH_POLL_SECONDS (default 5)
# and stops at once when the Job has failed, or after 12 minutes. DRY_RUN=1 prints each write instead of running it, and
# does not forward or contact anything.
#
# PUBLISH_IN_CLUSTER=1 is the demo-actions service's mode (services/demo-actions):
# no site file, kubectl's in-cluster config, and the write goes through the API
# server's service proxy (.../services/intranet:8080/proxy/docs/...) with the
# pod's ServiceAccount token instead of a port-forward. That needs
# services/proxy on intranet, a cluster right just as the port-forward was, and
# no new network path to the intranet. PUBLISH_SA_DIR overrides where the token
# and ca.crt are read from (tests); PUBLISH_IMPERSONATE, when set, is the user
# the write acts as (the demo actions service's per-tenant runner).
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [ "${PUBLISH_IN_CLUSTER:-0}" = 1 ]; then
  KUBECTL=(kubectl)
  sa_dir="${PUBLISH_SA_DIR:-/var/run/secrets/kubernetes.io/serviceaccount}"
  run() {
    if [ "${DRY_RUN:-0}" = 1 ]; then echo "DRY_RUN: $*"; else "$@"; fi
  }
else
  # shellcheck source=../deploy/lib/lib.sh
  source "$here/../deploy/lib/lib.sh"
fi

usage="usage: hack/publish-document.sh <file> <tenant> <folder> | --remove <name> <tenant> <folder>"
mode=publish
if [ "${1:-}" = --remove ]; then
  mode=remove
  shift
fi
arg="${1:?$usage}"
tenant="${2:?$usage}"
folder="${3:?$usage}"

if [ -n "${CONTEXT:-}" ] && [ "${PUBLISH_IN_CLUSTER:-0}" != 1 ]; then
  KUBECTL=(kubectl --context "$CONTEXT")
fi

# Everything below becomes part of a namespace, a URL path or a Job name, so it
# is checked, as whole strings, before anything runs: the intranet's own rule.
re='^[a-z0-9][a-z0-9-]{0,62}$'
if [ "$mode" = publish ]; then
  [ -f "$arg" ] || { echo "no such file: $arg" >&2; exit 2; }
  name="$(basename "$arg")"
  name="${name%.md}"
else
  name="$arg"
fi
for v in tenant:"$tenant" folder:"$folder" name:"$name"; do
  if ! [[ ${v#*:} =~ $re ]]; then
    echo "invalid ${v%%:*} '${v#*:}': use lowercase letters, digits and '-', not starting with '-', at most 63 characters" >&2
    exit 1
  fi
done
path="/docs/$folder/$name"
job="memory-ingest-publish-$(date +%s)"

# --- the port-forward ------------------------------------------------------

pf="" port=""
pf_log="$(mktemp)"
stop_forward() {
  if [ -n "$pf" ]; then kill "$pf" 2>/dev/null || true; fi
  pf="" port=""
}
trap 'stop_forward; rm -f "$pf_log"' EXIT

# start_forward: forward a free local port (the one this run's own kubectl
# reported binding, so nothing else is on it) to the intranet, and check it
# answers before the first write.
start_forward() {
  "${KUBECTL[@]}" -n "$tenant" port-forward svc/intranet :8080 >"$pf_log" 2>&1 &
  pf=$!
  for _ in $(seq 1 100); do
    kill -0 "$pf" 2>/dev/null || break
    port="$(sed -n 's/^Forwarding from 127\.0\.0\.1:\([0-9][0-9]*\) -> 8080.*/\1/p' "$pf_log" | head -n 1)"
    [ -z "$port" ] || break
    sleep 0.1
  done
  if [ -z "$port" ] || ! kill -0 "$pf" 2>/dev/null; then
    echo "port-forward to svc/intranet in $tenant did not start:" >&2
    sed 's/^/    /' "$pf_log" >&2
    stop_forward
    return 1
  fi
  if [ "$(curl -sS --max-time 10 "http://127.0.0.1:$port/healthz" 2>/dev/null)" != ok ]; then
    echo "the intranet in $tenant does not answer /healthz through the port-forward on $port" >&2
    stop_forward
    return 1
  fi
}

# --- the write -------------------------------------------------------------

if [ "$mode" = publish ]; then
  echo "==> publishing $arg as $path on the $tenant intranet"
else
  echo "==> removing $path from the $tenant intranet"
fi

code=""
if [ "${DRY_RUN:-0}" = 1 ]; then
  if [ "$mode" = publish ]; then
    echo "DRY_RUN: PUT $path <$arg (svc/intranet in $tenant)"
  else
    echo "DRY_RUN: DELETE $path (svc/intranet in $tenant)"
  fi
  code=dry
elif [ "${PUBLISH_IN_CLUSTER:-0}" = 1 ]; then
  # The token goes in a header file, not on curl's command line.
  hdr="$(mktemp)"
  printf 'Authorization: Bearer %s\n' "$(cat "$sa_dir/token")" >"$hdr"
  # From the demo actions service, act as the tenant's runner ServiceAccount
  # (the identity its Role is bound to), as its kubectl does.
  if [ -n "${PUBLISH_IMPERSONATE:-}" ]; then
    printf 'Impersonate-User: %s\n' "$PUBLISH_IMPERSONATE" >>"$hdr"
  fi
  url="https://kubernetes.default.svc/api/v1/namespaces/$tenant/services/intranet:8080/proxy$path"
  if [ "$mode" = publish ]; then
    code="$(curl -sS --max-time 30 -o /dev/null -w '%{http_code}' -X PUT --cacert "$sa_dir/ca.crt" -H "@$hdr" \
      -H 'Content-Type: text/markdown' --data-binary "@$arg" "$url")" || code=""
  else
    code="$(curl -sS --max-time 30 -o /dev/null -w '%{http_code}' -X DELETE --cacert "$sa_dir/ca.crt" -H "@$hdr" "$url")" || code=""
  fi
  rm -f "$hdr"
else
  start_forward
  if [ "$mode" = publish ]; then
    code="$(curl -sS --max-time 30 -o /dev/null -w '%{http_code}' -X PUT \
      -H 'Content-Type: text/markdown' --data-binary "@$arg" "http://127.0.0.1:$port$path")" || code=""
  else
    code="$(curl -sS --max-time 30 -o /dev/null -w '%{http_code}' -X DELETE "http://127.0.0.1:$port$path")" || code=""
  fi
  stop_forward
fi

case "$mode:$code" in
  publish:200)
    echo "==> $path is already published; checking memory is up to date"
    ;;
  publish:201 | publish:204)
    echo "==> wrote $path"
    ;;
  remove:204 | publish:dry | remove:dry) ;;
  remove:404)
    echo "==> $path is not published; checking memory is up to date"
    ;;
  remove:409)
    echo "$path is a seed page: the intranet will not remove it" >&2
    exit 1
    ;;
  *)
    echo "the intranet answered '${code:-no answer}' for $mode $path" >&2
    exit 1
    ;;
esac

# --- wait until memory has it ------------------------------------------------

poll="${PUBLISH_POLL_SECONDS:-5}"
tries=$((720 / poll))

# poll_until <check>: run check every $poll seconds, at most 12 minutes, until
# it returns 0 (done) or 1 (failed); 2 means not yet. Out of time is 1.
poll_until() {
  local rc
  for _ in $(seq 1 "$tries"); do
    rc=0
    "$1" || rc=$?
    case "$rc" in 0 | 1) return "$rc" ;; esac
    sleep "$poll"
  done
  return 1
}

# no_active_run: 0 when no memory-ingest Job in the namespace has a pod
# running, 2 while one does, 1 when the Jobs cannot be read. A Job created
# from the CronJob (scheduled, or by `create job --from`) carries the
# app.kubernetes.io/name label of the CronJob's jobTemplate.
no_active_run() {
  local jobs
  jobs="$("${KUBECTL[@]}" -n "$tenant" get jobs -l app.kubernetes.io/name=memory-ingest \
    -o jsonpath='{range .items[*]}{.metadata.name}={.status.active}{"\n"}{end}')" || return 1
  if printf '%s\n' "$jobs" | grep -Eq '=[1-9][0-9]*$'; then return 2; fi
  return 0
}

# job_done: 0 when the run's Job has succeeded, 1 when it has the Failed
# condition, 2 otherwise. `kubectl wait --for=condition=complete` would sit out
# its whole timeout on a Job that has already failed.
job_done() {
  local st ok failed
  st="$("${KUBECTL[@]}" -n "$tenant" get job "$job" \
    -o jsonpath='{.status.succeeded}/{.status.conditions[?(@.type=="Failed")].status}' 2>/dev/null || true)"
  ok="${st%%/*}" failed="${st#*/}"
  if [ "${ok:-0}" -ge 1 ] 2>/dev/null; then return 0; fi
  if [ "$failed" = True ]; then return 1; fi
  return 2
}

# A run already going may have listed the intranet before the write; if its
# manifest landed after this one's, memory would forget a page just published
# (or keep one just removed). So this run starts only once no other is active.
if [ "${DRY_RUN:-0}" = 1 ]; then
  echo "DRY_RUN: wait for active memory-ingest runs in $tenant to finish (poll every ${poll}s, at most 12m)"
elif ! poll_until no_active_run; then
  echo "could not see that no other memory-ingest run is active in $tenant (still active after 12m, or the Jobs could not be read); not starting another" >&2
  "${KUBECTL[@]}" -n "$tenant" get jobs -l app.kubernetes.io/name=memory-ingest >&2 || true
  exit 1
fi

echo "==> starting a memory-ingest run in $tenant"
run "${KUBECTL[@]}" -n "$tenant" create job --from=cronjob/memory-ingest "$job"

if [ "${DRY_RUN:-0}" = 1 ]; then
  echo "DRY_RUN: wait for job/$job to succeed (poll every ${poll}s, at most 12m)"
elif ! poll_until job_done; then
  echo "the memory-ingest run $job failed or did not complete in 12m; its last log lines:" >&2
  "${KUBECTL[@]}" -n "$tenant" logs "job/$job" --tail 20 2>&1 | sed 's/^/    /' >&2 || true
  exit 1
fi
if [ "$mode" = publish ]; then
  echo "==> memory can find $path"
else
  echo "==> memory has forgotten $path"
fi
