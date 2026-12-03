#!/usr/bin/env bash
# The trust a tenant's managed identity (made by tenant.sh) gives its
# namespace, in two phases around the chart that moves the workloads onto the
# Workspace cloud identity, in the order Omnia's "Move from per-agent
# federation" gives: federate the new subject, apply the Workspace, and only
# then remove the old trust. hooks.sh runs it for deploy/lib's demos.sh and
# builder.sh (cloud_before_chart, cloud_after_chart); it is not a make target.
# Idempotent.
#
#   deploy/azure/identity.sh <tenant>           federate (before the chart)
#   deploy/azure/identity.sh --prune <tenant>   prune (after the chart succeeds)
#
# The subjects that stay (all in the tenant's namespace):
# - omnia-identity-models: the Workspace cloud identity `models` (Omnia #4460).
#   No pod runs as it: the operator mints its token for every agent (those
#   made at run time too), the arena workers, the eval worker and memory-api,
#   after checking each is entitled to it, and logs each mint.
# - privacy-<tenant>: privacy-api reaches the account tools' Key Vault key with
#   native identity (Omnia #4466). Only where the tenant's profile seals tokens
#   under it (Poppy sign-in on, kmsProvider azure-keyvault).
# - memory-ingest: the chart's ingest CronJob reads the tenant's Blob container
#   with native identity. Only where memory is on.
# Every other credential whose subject is system:serviceaccount:<tenant>:* is
# legacy (per-agent <name>-facade, arena-worker, eval-worker,
# memory-<tenant>-default, omnia-identity-foundry). Credentials of any other
# subject are never touched.
#
# Federate: replaces credentials made for another issuer, deletes legacy ones
# only when the identity's 20-credential limit leaves no room for the wanted
# ones (never a subject the Workspace uses as a cloud identity now), and
# creates the wanted ones. Workloads keep working on their old trust.
# Prune: strips memory-api's native identity and deletes every remaining
# legacy credential. Run it only once the chart has applied the Workspace.
# DRY_RUN=1 prints each write instead of running it.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

mode=federate
if [ "${1:-}" = "--prune" ]; then
  mode=prune
  shift
fi
tenant="${1:-}"
if [ -z "$tenant" ]; then
  echo "usage: identity.sh [--prune] <tenant>   (run by hooks.sh)" >&2
  exit 1
fi

# shellcheck source=../lib/lib.sh
source "$here/../lib/lib.sh"
# shellcheck source=az.sh
source "$here/az.sh"

# An identity holds at most this many federated credentials.
max_creds=20

# kget <what> <kubectl args...>: print the object, or nothing when it does not
# exist; any other failure is reported and returns 1. Call it at the top level
# as `x="$(kget ...)" || exit 1`: bash clears errexit inside the $(...).
kget() {
  local what="$1" out err msg
  shift
  err="$(mktemp)"
  if out="$("${KUBECTL[@]}" "$@" 2>"$err")"; then
    rm -f "$err"
    printf '%s' "$out"
    return 0
  fi
  msg="$(cat "$err")"
  rm -f "$err"
  if is_not_found "$msg"; then
    return 0
  fi
  echo "reading $what failed: $msg" >&2
  return 1
}

# Everything is read, and every required value resolved, before the first
# write. These run at the top level (not inside $(...) functions) so that a
# failure stops the script: bash clears errexit inside a command substitution.
rg="$(site_req azure.identityResourceGroup)"
aks_rg="$(site_req azure.aks.resourceGroup)"
aks_name="$(site_req azure.aks.name)"
mi="$(site_req azure.identityNamePrefix)-$tenant"

identity_lookup "$rg" "$mi" clientId "$tenant" >/dev/null || exit 1
# Every credential on the identity. A failed list stops the script here:
# "could not list" is never read as "there are none".
all="$(azm identity federated-credential list -g "$rg" --identity-name "$mi" \
  --query '[].[name,subject]' -o tsv)"

# What the tenant's profile uses. Memory is on only where the profile turns it
# on and the site says where its documents are (cloud_memory_values turns it off
# otherwise); the Key Vault key only where poppy.sh grants it (the same test).
profile="${PROFILE_DIR:-$here/../../profiles}/$tenant.yaml"
memory_on=0 kms_on=0
if [ -f "$profile" ]; then
  if [ "$(yq e '.memory.enabled == true' "$profile")" = "true" ] && site_has azure.memory; then
    memory_on=1
  fi
  if [ "$(yq e '.poppy.enabled == true and .poppy.auth.enabled == true and .poppy.account.encryption.kmsProvider == "azure-keyvault"' "$profile")" = "true" ]; then
    kms_on=1
  fi
fi

wanted=(omnia-identity-models)
if [ "$kms_on" = 1 ]; then wanted+=("privacy-$tenant"); fi
if [ "$memory_on" = 1 ]; then wanted+=(memory-ingest); fi

# The subjects the Workspace uses as cloud identities now (before the chart:
# omnia-identity-foundry on a Larkmere that predates `models`). Never deleted
# while it uses them. No Workspace yet means none.
ws_ids="$(kget "workspace $tenant" get workspace "$tenant" -o jsonpath='{.spec.cloudIdentities[*].name}')" || exit 1
in_use=" "
for n in $ws_ids; do in_use="${in_use}omnia-identity-$n "; done

sa_prefix="system:serviceaccount:$tenant:"
is_wanted() {
  local s
  for s in "${wanted[@]}"; do
    [ "$1" = "$sa_prefix$s" ] && return 0
  done
  return 1
}
# legacy <subject>: a credential of this namespace that is neither wanted nor
# a cloud identity the Workspace uses now.
legacy() {
  case "$1" in "$sa_prefix"?*) ;; *) return 1 ;; esac
  is_wanted "$1" && return 1
  case "$in_use" in *" ${1#"$sa_prefix"} "*) return 1 ;; esac
  return 0
}

delete_cred() {
  run azm identity federated-credential delete -g "$rg" --identity-name "$mi" \
    --name "$1" --yes --output none </dev/null
}

if [ "$mode" = prune ]; then
  # memory-api runs on the Workspace cloud identity now: native annotations on
  # its ServiceAccount would make Omnia refuse it the identity
  # (MemoryCloudIdentitiesValid). Delete the pods, not a rollout restart: the
  # operator owns the Deployment and reverts the restartedAt annotation.
  sa_name="memory-$tenant-default"
  sa_json="$(kget "serviceaccount $sa_name" -n "$tenant" get sa "$sa_name" -o json)" || exit 1
  strip=()
  if [ -n "$sa_json" ]; then
    keys="$(printf '%s\n' "$sa_json" | yq e -p=json '(.metadata.annotations // {}) | keys | .[] | select(test("^azure\.workload\.identity/"))' -)"
    for k in $keys; do strip+=("$k-"); done
  fi
  if [ "${#strip[@]}" -gt 0 ]; then
    run "${KUBECTL[@]}" -n "$tenant" annotate sa "$sa_name" "${strip[@]}"
    run "${KUBECTL[@]}" -n "$tenant" delete pod -l app.kubernetes.io/component=memory-api --wait=false
    echo "==> $sa_name: native workload identity removed"
  fi
  # Then every legacy credential of this namespace.
  while IFS=$'\t' read -r cname csubject; do
    [ -n "$cname" ] || continue
    legacy "$csubject" || continue
    echo "==> removing $csubject (credential $cname; the workspace cloud identity replaces it)"
    delete_cred "$cname"
  done <<<"$all"
  exit 0
fi

# --- federate ---------------------------------------------------------------

issuer="$(azm aks show -g "$aks_rg" -n "$aks_name" --query oidcIssuerProfile.issuerUrl -o tsv)"
# Credentials made for another issuer (an AKS cluster that was recreated keeps
# its identities, and its old credentials then trust a cluster that is gone).
stale="$(azm identity federated-credential list -g "$rg" --identity-name "$mi" \
  --query "[?issuer!='$issuer'].[name,subject]" -o tsv)"

# Stale issuers first: delete this tenant's credentials made for another
# issuer; a wanted one is recreated below on the current issuer. They trust a
# cluster that is gone, so nothing works on them now.
deleted=" "
while IFS=$'\t' read -r cname csubject; do
  [ -n "$cname" ] || continue
  case "$csubject" in "$sa_prefix"?*) ;; *) continue ;; esac
  echo "==> replacing $csubject (credential $cname trusts another issuer)"
  delete_cred "$cname"
  deleted="$deleted$cname "
done <<<"$stale"

# What is left, what of it is wanted, and the legacy credentials that could
# make room: facades first (those of AgentRuntimes that no longer exist before
# the rest), then the other legacy subjects.
total=0 kept=" "
gone_facades=() facades=() others=()
need_agents=0
while IFS=$'\t' read -r cname csubject; do
  [ -n "$cname" ] || continue
  case "$deleted" in *" $cname "*) continue ;; esac
  total=$((total + 1))
  if is_wanted "$csubject"; then
    kept="$kept$csubject "
  elif legacy "$csubject"; then
    case "$csubject" in *-facade) need_agents=1 ;; esac
  fi
done <<<"$all"
missing=()
for sa in "${wanted[@]}"; do
  case "$kept" in *" $sa_prefix$sa "*) ;; *) missing+=("$sa") ;; esac
done

over=$((total + ${#missing[@]} - max_creds))
if [ "$over" -gt 0 ]; then
  # Room is needed: rank the legacy credentials. The agent list is read only
  # now, and a failed list stops the script.
  agents=" "
  if [ "$need_agents" = 1 ]; then
    agents=" $("${KUBECTL[@]}" -n "$tenant" get agentruntime -o jsonpath='{range .items[*]}{.metadata.name}-facade{" "}{end}') "
  fi
  while IFS=$'\t' read -r cname csubject; do
    [ -n "$cname" ] || continue
    case "$deleted" in *" $cname "*) continue ;; esac
    legacy "$csubject" || continue
    sa="${csubject#"$sa_prefix"}"
    case "$sa" in
      *-facade)
        case "$agents" in
          *" $sa "*) facades+=("$cname") ;;
          *) gone_facades+=("$cname") ;;
        esac
        ;;
      *) others+=("$cname") ;;
    esac
  done <<<"$all"
  candidates=(${gone_facades[@]+"${gone_facades[@]}"} ${facades[@]+"${facades[@]}"} ${others[@]+"${others[@]}"})
  if [ "${#candidates[@]}" -lt "$over" ]; then
    echo "identity $mi: $total credentials, ${#missing[@]} to add, and only ${#candidates[@]} legacy ones may go (limit $max_creds); free some by hand" >&2
    exit 1
  fi
  for ((i = 0; i < over; i++)); do
    echo "==> removing credential ${candidates[$i]} to make room (limit $max_creds)"
    delete_cred "${candidates[$i]}"
  done
fi

for sa in ${missing[@]+"${missing[@]}"}; do
  subject="$sa_prefix$sa"
  echo "==> federating $subject -> $mi"
  run azm identity federated-credential create -g "$rg" --identity-name "$mi" \
    --name "$tenant-$sa" --issuer "$issuer" --subject "$subject" \
    --audience api://AzureADTokenExchange --output none
done
