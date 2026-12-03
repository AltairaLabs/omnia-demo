#!/usr/bin/env bash
# Federate a tenant's managed identity (made by tenant.sh) for exactly the
# subjects that use it, and remove every other credential of the tenant's
# namespace from it. demos.sh and builder.sh run it; it is not a make target.
# Idempotent.
#
#   deploy/azure/identity.sh <tenant>
#
# The subjects (all in the tenant's namespace):
# - omnia-identity-models: the Workspace cloud identity `models` (Omnia #4460).
#   No pod runs as it: the operator mints its token for every agent (those
#   made at run time too), the arena workers, the eval worker and memory-api,
#   after checking each is entitled to it, and logs each mint.
# - privacy-<tenant>: privacy-api reaches the account tools' Key Vault key with
#   native identity (Omnia #4466). Only where the tenant's profile seals tokens
#   under it (Poppy sign-in on, kmsProvider azure-keyvault).
# - memory-ingest: the chart's ingest CronJob reads the tenant's Blob container
#   with native identity. Only where memory is on.
#
# Every other credential whose subject is system:serviceaccount:<tenant>:* is
# legacy (per-agent <name>-facade, arena-worker, eval-worker,
# memory-<tenant>-default, omnia-identity-foundry) and is deleted, before
# anything is created: an identity holds at most 20 credentials. Credentials of
# any other subject are never touched. DRY_RUN=1 prints each write instead of
# running it.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

tenant="${1:-}"
if [ -z "$tenant" ]; then
  echo "usage: identity.sh <tenant>   (run by demos.sh and builder.sh)" >&2
  exit 1
fi

# shellcheck source=../lib/lib.sh
source "$here/../lib/lib.sh"
# shellcheck source=az.sh
source "$here/az.sh"

# Everything is read, and every required value resolved, before the first
# write. These run at the top level (not inside $(...) functions) so that a
# failure stops the script: bash clears errexit inside a command substitution.
rg="$(site_req azure.identityResourceGroup)"
aks_rg="$(site_req azure.aks.resourceGroup)"
aks_name="$(site_req azure.aks.name)"
mi="$(site_req azure.identityNamePrefix)-$tenant"

identity_lookup "$rg" "$mi" clientId "$tenant" >/dev/null || exit 1
issuer="$(azm aks show -g "$aks_rg" -n "$aks_name" --query oidcIssuerProfile.issuerUrl -o tsv)"
# Every credential on the identity, and those made for another issuer (an AKS
# cluster that was recreated keeps its identities, and its old credentials
# then trust a cluster that is gone). A failed list stops the script here:
# "could not list" is never read as "there are none".
all="$(azm identity federated-credential list -g "$rg" --identity-name "$mi" \
  --query '[].[name,subject]' -o tsv)"
stale="$(azm identity federated-credential list -g "$rg" --identity-name "$mi" \
  --query "[?issuer!='$issuer'].[name,subject]" -o tsv)"

# What the tenant's profile uses. Memory is on only where the profile turns it
# on and the site says where its documents are (site-values.sh turns it off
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

# memory-api's ServiceAccount (the operator makes it): its native workload
# identity annotations, which must go. No SA yet means nothing to strip.
sa_name="memory-$tenant-default"
strip=()
if sa_json="$("${KUBECTL[@]}" -n "$tenant" get sa "$sa_name" -o json 2>/dev/null)"; then
  keys="$(printf '%s\n' "$sa_json" | yq e -p=json '(.metadata.annotations // {}) | keys | .[] | select(test("^azure\.workload\.identity/"))' -)"
  for k in $keys; do strip+=("$k-"); done
fi

sa_prefix="system:serviceaccount:$tenant:"
is_wanted() {
  local s
  for s in "${wanted[@]}"; do
    [ "$1" = "$sa_prefix$s" ] && return 0
  done
  return 1
}

# Deletes first. A credential of this namespace made for another issuer goes
# (a wanted one is recreated below on the current issuer); so does every
# credential of this namespace that is not wanted. kept holds the subjects
# that stay, so the creates below skip them.
deleted=" "
kept=" "
while IFS=$'\t' read -r cname csubject; do
  [ -n "$cname" ] || continue
  case "$csubject" in "$sa_prefix"?*) ;; *) continue ;; esac
  echo "==> replacing $csubject (credential $cname trusts another issuer)"
  run azm identity federated-credential delete -g "$rg" --identity-name "$mi" \
    --name "$cname" --yes --output none </dev/null
  deleted="$deleted$cname "
done <<<"$stale"

while IFS=$'\t' read -r cname csubject; do
  [ -n "$cname" ] || continue
  case "$deleted" in *" $cname "*) continue ;; esac
  case "$csubject" in "$sa_prefix"?*) ;; *) continue ;; esac
  if is_wanted "$csubject"; then
    kept="$kept$csubject "
    continue
  fi
  echo "==> removing $csubject (credential $cname; the workspace cloud identity replaces it)"
  run azm identity federated-credential delete -g "$rg" --identity-name "$mi" \
    --name "$cname" --yes --output none </dev/null
done <<<"$all"

for sa in "${wanted[@]}"; do
  subject="$sa_prefix$sa"
  case "$kept" in *" $subject "*) continue ;; esac
  echo "==> federating $subject -> $mi"
  run azm identity federated-credential create -g "$rg" --identity-name "$mi" \
    --name "$tenant-$sa" --issuer "$issuer" --subject "$subject" \
    --audience api://AzureADTokenExchange --output none
done

# memory-api runs on the Workspace cloud identity: with native annotations on
# its ServiceAccount Omnia would refuse it the identity
# (MemoryCloudIdentitiesValid). Delete the pods, not a rollout restart: the
# operator owns the Deployment and reverts the restartedAt annotation.
if [ "${#strip[@]}" -gt 0 ]; then
  run "${KUBECTL[@]}" -n "$tenant" annotate sa "$sa_name" "${strip[@]}"
  run "${KUBECTL[@]}" -n "$tenant" delete pod -l app.kubernetes.io/component=memory-api --wait=false
  echo "==> $sa_name: native workload identity removed"
fi
