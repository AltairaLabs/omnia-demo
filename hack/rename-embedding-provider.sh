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
# The model-change routes take system callers only. This uses a 15-minute
# token for memory-api's own ServiceAccount (it is on its own allowlist): the
# narrowest caller allowed to change its own store. The token is never written.
#
#   hack/rename-embedding-provider.sh <kube-context> <tenant> [old] [new] [group]
set -euo pipefail

ctx="${1:?usage: rename-embedding-provider.sh <kube-context> <tenant> [old] [new] [group]}"
ns="${2:?tenant}"
old="${3:-azure-foundry-embedding}"
new="${4:-embedding}"
group="${5:-default}"
k=(kubectl --context "$ctx")
deploy="memory-$ns-$group"
port="${PORT:-18086}"

idx="$("${k[@]}" get workspace "$ns" -o json |
  jq -r --arg g "$group" '.spec.services | to_entries[] | select(.value.name == $g) | .key')"
[ -n "$idx" ] || { echo "workspace $ns has no service group $group" >&2; exit 1; }
cur="$("${k[@]}" get workspace "$ns" -o jsonpath="{.spec.services[$idx].memory.providerRef.name}")"

# The name memory-api's store was made under, from its own refusal or, once
# it serves, from its status route; a store already on $new needs nothing.
echo "==> $ns: memory on providerRef $cur; moving the store from $old to $new"

# 1. The old name as a copy of the new Provider (same model, same dimension).
"${k[@]}" -n "$ns" get provider "$new" -o json |
  jq --arg n "$old" 'del(.metadata.uid, .metadata.resourceVersion, .metadata.creationTimestamp,
      .metadata.generation, .metadata.managedFields, .metadata.ownerReferences, .status)
    | .metadata.name = $n
    | .metadata.annotations = {"omnia-demo/temporary": "embedding rename; deleted when the move finishes"}
    | del(.metadata.labels)' |
  "${k[@]}" apply -f -

# 2. Current store under the old name, the new Provider as next.
"${k[@]}" patch workspace "$ns" --type json -p "[
  {\"op\":\"replace\",\"path\":\"/spec/services/$idx/memory/providerRef\",\"value\":{\"name\":\"$old\"}},
  {\"op\":\"add\",\"path\":\"/spec/services/$idx/memory/nextProviderRef\",\"value\":{\"name\":\"$new\"}}]"
echo "==> waiting for memory-api to roll with --next-embedding-provider=$new"
for _ in $(seq 1 60); do
  args="$("${k[@]}" -n "$ns" get deploy "$deploy" -o jsonpath='{.spec.template.spec.containers[0].args}')"
  case "$args" in *"next-embedding-provider=$new"*) break ;; esac
  sleep 5
done
"${k[@]}" -n "$ns" rollout status "deploy/$deploy" --timeout 5m

# 3-5. Model change through memory-api's admin routes.
"${k[@]}" -n "$ns" port-forward "deploy/$deploy" "$port:8080" >/dev/null 2>&1 &
pf=$!
trap 'kill $pf 2>/dev/null || true' EXIT
sleep 3
call() {
  "${k[@]}" -n "$ns" create token "$deploy" --audience omnia-session-api --duration 15m |
    { read -r tok || [ -n "$tok" ]; curl -fsS --retry 10 --retry-connrefused --retry-delay 2 -X "$1" -H "Authorization: Bearer $tok" "http://localhost:$port/admin/brain/model-change$2"; }
}
report="$(call GET "")"
echo "$report" | jq -c '{status, configuredNext, estimate}'
# A rerun picks up a change already under way rather than starting another.
phase="$(echo "$report" | jq -r '.status.phase')"
if [ "$phase" = idle ]; then call POST "" | jq -c '.status.phase'; fi
# Re-embedding is paced by the embedding model's rate limit: about 200
# vectors a minute on a default Azure OpenAI deployment.
for _ in $(seq 1 360); do
  st="$(call GET "" | jq -c '.status')"
  phase="$(echo "$st" | jq -r '.phase')"
  [ "$phase" = swapped ] && break
  echo "    phase: $phase, items pending: $(echo "$st" | jq -r '.pending.item // "?"')"
  sleep 30
done
[ "$phase" = swapped ] || { echo "model change did not reach swapped (phase $phase); cancel with POST /admin/brain/model-change/cancel" >&2; exit 1; }
call POST /finish | jq -c '.status'

# 6. The new Provider alone; the copy goes.
"${k[@]}" patch workspace "$ns" --type json -p "[
  {\"op\":\"replace\",\"path\":\"/spec/services/$idx/memory/providerRef\",\"value\":{\"name\":\"$new\"}},
  {\"op\":\"remove\",\"path\":\"/spec/services/$idx/memory/nextProviderRef\"}]"
"${k[@]}" -n "$ns" rollout status "deploy/$deploy" --timeout 5m
"${k[@]}" -n "$ns" delete provider "$old"
call GET "" | jq -c '.status'
echo "==> $ns: memory on $new"
