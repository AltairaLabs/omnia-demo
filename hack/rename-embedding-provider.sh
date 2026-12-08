#!/usr/bin/env bash
# Move a tenant's memory from an embedding Provider of one name to another
# (azure-foundry-embedding -> embedding when the site moved to `models` roles).
#
# memory-api records its embedding model as "<Provider name>/<model>"
# (Omnia internal/memory/embedding.go, EmbeddingModelIdentifier), so a renamed
# Provider is a model change even when the model and dimension are the same:
# memory-api refuses to start with "memory_meta does not match configuration".
# This runs Omnia's documented model change ("Change the memory embedding
# model"): the old name comes back as a temporary copy of the new Provider,
# the Workspace names it as providerRef and the new one as nextProviderRef,
# memory-api re-embeds beside the current vectors with recall online, swaps,
# and drops the old vectors. Then the Workspace points at the new Provider
# alone and the copy goes.
#
# Safe to rerun. Before it writes anything it finds out where the store is:
# - the Workspace already names $new as nextProviderRef: a change is under
#   way, and this resumes it;
# - memory-api serves: its model-change status names the store's model. On
#   "$new/..." there is nothing to do; on "$old/..." the move runs;
# - memory-api does not serve: its refusal names the stored model. On
#   `stored model "$old/..."` the move runs; any other reason stops here.
#
# --cancel stops a change that has not swapped yet: it calls the cancel route,
# puts the Workspace back as the chart has it (providerRef $new, no
# nextProviderRef) and deletes the temporary Provider. memory-api then refuses
# to start again until the move is run.
#
# The model-change routes take system callers only. This uses a 15-minute
# token for memory-api's own ServiceAccount (it is on its own allowlist): the
# narrowest caller allowed to change its own store. The token is never
# written, and never on a command line: curl reads the header from stdin.
# It is sent only through this run's own port-forward, after memory-api has
# answered its unauthenticated /healthz through it.
#
#   hack/rename-embedding-provider.sh [--cancel] <kube-context> <tenant> [old] [new] [group]
#
# PORT=<n> forwards that local port; by default kubectl picks a free one, so
# tenants can run in parallel.
set -euo pipefail

usage="usage: rename-embedding-provider.sh [--cancel] <kube-context> <tenant> [old] [new] [group]"
mode=move
if [ "${1:-}" = --cancel ]; then
  mode=cancel
  shift
fi
ctx="${1:?$usage}"
ns="${2:?$usage}"
old="${3:-azure-foundry-embedding}"
new="${4:-embedding}"
group="${5:-default}"
k=(kubectl --context "$ctx")
deploy="memory-$ns-$group"

# --- the port-forward ------------------------------------------------------

pf="" port=""
pf_log="$(mktemp)"
stop_forward() {
  if [ -n "$pf" ]; then kill "$pf" 2>/dev/null || true; fi
  pf="" port=""
}
trap 'stop_forward; rm -f "$pf_log"' EXIT

# start_forward: forward a local port to memory-api and check it answers.
# The port is the one this run's own kubectl reported binding, and kubectl is
# still running, so nothing else is listening on it.
start_forward() {
  local spec=":8080"
  if [ -n "${PORT:-}" ]; then spec="$PORT:8080"; fi
  stop_forward
  : >"$pf_log"
  "${k[@]}" -n "$ns" port-forward "deploy/$deploy" "$spec" >"$pf_log" 2>&1 &
  pf=$!
  for _ in $(seq 1 100); do
    kill -0 "$pf" 2>/dev/null || break
    port="$(sed -n 's/^Forwarding from 127\.0\.0\.1:\([0-9][0-9]*\) -> 8080.*/\1/p' "$pf_log" | head -n 1)"
    [ -z "$port" ] || break
    sleep 0.1
  done
  if [ -z "$port" ] || ! kill -0 "$pf" 2>/dev/null; then
    echo "port-forward to deploy/$deploy in $ns did not start${PORT:+ on port $PORT}:" >&2
    sed 's/^/    /' "$pf_log" >&2
    stop_forward
    return 1
  fi
  if [ "$(curl -sS --max-time 10 "http://127.0.0.1:$port/healthz" 2>/dev/null)" != ok ]; then
    echo "memory-api in $ns does not answer /healthz through the port-forward on $port" >&2
    stop_forward
    return 1
  fi
}

# call <method> <path>: one model-change route, with a fresh token; the body
# goes to $resp. Called at the top level, never in $(...), so a forward it
# re-establishes is this shell's to stop. A forward that has died
# (memory-api's pod replaced during a long re-embed) is re-established and the
# call tried again; any other failure stops.
resp=""
call() {
  resp=""
  for _ in 1 2 3; do
    if [ -z "$pf" ] || ! kill -0 "$pf" 2>/dev/null; then
      [ -z "$pf" ] || echo "    port-forward lost; re-establishing" >&2
      start_forward || return 1
    fi
    if resp="$(call_once "$1" "$2")"; then
      return 0
    fi
    if forward_alive; then
      echo "$1 /admin/brain/model-change$2 failed" >&2
      return 1
    fi
  done
  echo "$1 /admin/brain/model-change$2: the port-forward keeps dying" >&2
  return 1
}
# forward_alive: succeed when the port-forward is still running two seconds
# after a failed call. A forward dying with memory-api's pod takes a moment to
# exit and be reaped, and until then kill -0 still finds it: checked at once,
# a lost forward reads as a failed call and is never re-established.
forward_alive() {
  local _i
  for _i in $(seq 1 20); do
    kill -0 "$pf" 2>/dev/null || return 1
    sleep 0.1
  done
}
call_once() {
  "${k[@]}" -n "$ns" create token "$deploy" --audience omnia-session-api --duration 15m |
    {
      read -r tok || [ -n "$tok" ]
      printf 'header = "Authorization: Bearer %s"\n' "$tok" |
        curl -fsS -K - --retry 2 --retry-delay 1 -X "$1" "http://127.0.0.1:$port/admin/brain/model-change$2"
    }
}

# --- where the store is ------------------------------------------------------

idx="$("${k[@]}" get workspace "$ns" -o json |
  jq -r --arg g "$group" '.spec.services | to_entries[] | select(.value.name == $g) | .key')"
[ -n "$idx" ] || { echo "workspace $ns has no service group $group" >&2; exit 1; }
cur="$("${k[@]}" get workspace "$ns" -o jsonpath="{.spec.services[$idx].memory.providerRef.name}")"
next="$("${k[@]}" get workspace "$ns" -o jsonpath="{.spec.services[$idx].memory.nextProviderRef.name}")"

# restore_workspace: the Workspace as the chart has it (providerRef $new, no
# nextProviderRef), then the temporary Provider goes.
restore_workspace() {
  local ops="{\"op\":\"replace\",\"path\":\"/spec/services/$idx/memory/providerRef\",\"value\":{\"name\":\"$new\"}}"
  if [ -n "$next" ]; then
    ops="$ops,{\"op\":\"remove\",\"path\":\"/spec/services/$idx/memory/nextProviderRef\"}"
  fi
  "${k[@]}" patch workspace "$ns" --type json -p "[$ops]"
}

if [ "$mode" = cancel ]; then
  if [ -n "$next" ] && [ "$next" != "$new" ]; then
    echo "$ns: nextProviderRef is $next, not $new; not cancelling another change" >&2
    exit 1
  fi
  start_forward
  call GET ""
  phase="$(jq -r '.status.phase' <<<"$resp")"
  case "$phase" in
    swapped)
      echo "$ns: the change has swapped; it can no longer be cancelled. Rerun without --cancel to finish it." >&2
      exit 1
      ;;
    idle) echo "==> $ns: no change under way" ;;
    *)
      call POST /cancel
      jq -c '.status' <<<"$resp"
      ;;
  esac
  restore_workspace
  "${k[@]}" -n "$ns" delete provider "$old" --ignore-not-found
  echo "==> $ns: change cancelled; memory-api refuses to start until the move is run again"
  exit 0
fi

if [ -n "$next" ] && [ "$next" != "$new" ]; then
  echo "$ns: nextProviderRef is $next, not $new; another model change is under way" >&2
  exit 1
fi

if [ "$next" = "$new" ]; then
  echo "==> $ns: a change to $new is under way; resuming"
else
  ready="$("${k[@]}" -n "$ns" get deploy "$deploy" -o jsonpath='{.status.readyReplicas}')"
  if [ "${ready:-0}" -gt 0 ]; then
    start_forward
    call GET ""
    model="$(jq -r '.status.current.model' <<<"$resp")"
    stop_forward
    case "$model" in
      "$new"/*)
        echo "==> $ns: memory is already on $new ($model); nothing to do"
        exit 0
        ;;
      "$old"/*) ;;
      *)
        echo "$ns: memory's store is on $model, neither $old nor $new; stopping" >&2
        exit 1
        ;;
    esac
  else
    reason="$("${k[@]}" -n "$ns" logs "deploy/$deploy" --tail 50 2>&1 || true)"
    reason="$reason"$'\n'"$("${k[@]}" -n "$ns" logs "deploy/$deploy" --previous --tail 50 2>&1 || true)"
    q='"' bq='\"'
    case "$reason" in
      *"memory_meta does not match configuration"*"stored model $q$old/"* | \
        *"memory_meta does not match configuration"*"stored model $bq$old/"*) ;;
      *)
        echo "$ns: memory-api is not serving, and not because its store is on $old; stopping. Its log:" >&2
        printf '%s\n' "$reason" | tail -n 20 | sed 's/^/    /' >&2
        exit 1
        ;;
    esac
  fi
  echo "==> $ns: memory on providerRef $cur; moving the store from $old to $new"

  # 1. The old name as a copy of the new Provider (same model, same dimension).
  copy="$("${k[@]}" -n "$ns" get provider "$new" -o json |
    jq --arg n "$old" 'del(.metadata.uid, .metadata.resourceVersion, .metadata.creationTimestamp,
        .metadata.generation, .metadata.managedFields, .metadata.ownerReferences, .status)
      | .metadata.name = $n
      | .metadata.annotations = {"omnia-demo/temporary": "embedding rename; deleted when the move finishes"}
      | del(.metadata.labels)')"
  printf '%s\n' "$copy" | "${k[@]}" apply -f -

  # 2. Current store under the old name, the new Provider as next.
  ops="{\"op\":\"replace\",\"path\":\"/spec/services/$idx/memory/providerRef\",\"value\":{\"name\":\"$old\"}}"
  ops="$ops,{\"op\":\"add\",\"path\":\"/spec/services/$idx/memory/nextProviderRef\",\"value\":{\"name\":\"$new\"}}"
  "${k[@]}" patch workspace "$ns" --type json -p "[$ops]"
  next="$new"
  echo "==> waiting for memory-api to roll with --next-embedding-provider=$new"
  rolled=0
  for _ in $(seq 1 60); do
    args="$("${k[@]}" -n "$ns" get deploy "$deploy" -o jsonpath='{.spec.template.spec.containers[0].args}')"
    case "$args" in *"next-embedding-provider=$new"*) rolled=1 && break ;; esac
    sleep 5
  done
  if [ "$rolled" != 1 ]; then
    echo "$ns: memory-api's Deployment never took --next-embedding-provider=$new; the Workspace is patched (rerun to resume, or --cancel)" >&2
    exit 1
  fi
fi
"${k[@]}" -n "$ns" rollout status "deploy/$deploy" --timeout 5m

# 3-5. Model change through memory-api's admin routes.
start_forward
call GET ""
jq -c '{status, configuredNext, estimate}' <<<"$resp"
# A rerun picks up a change already under way rather than starting another.
phase="$(jq -r '.status.phase' <<<"$resp")"
if [ "$phase" = idle ]; then
  call POST ""
  jq -c '.status.phase' <<<"$resp"
fi
# Re-embedding is paced by the embedding model's rate limit: about 200
# vectors a minute on a default Azure OpenAI deployment.
for _ in $(seq 1 360); do
  call GET ""
  st="$(jq -c '.status' <<<"$resp")"
  phase="$(echo "$st" | jq -r '.phase')"
  case "$phase" in
    swapped) break ;;
    filling | indexing | ready) ;;
    *)
      echo "$ns: the model change left its run (phase $phase); rerun to resume, or --cancel" >&2
      exit 1
      ;;
  esac
  echo "    phase: $phase, items pending: $(echo "$st" | jq -r '.pending.item // "?"')"
  sleep 30
done
[ "$phase" = swapped ] || { echo "$ns: model change did not reach swapped (phase $phase); rerun to resume, or --cancel" >&2; exit 1; }
call POST /finish
jq -c '.status' <<<"$resp"
stop_forward

# 6. The new Provider alone; the copy goes.
restore_workspace
"${k[@]}" -n "$ns" rollout status "deploy/$deploy" --timeout 5m
"${k[@]}" -n "$ns" delete provider "$old" --ignore-not-found
call GET ""
jq -c '.status' <<<"$resp"
echo "==> $ns: memory on $new"
