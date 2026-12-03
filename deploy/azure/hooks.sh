#!/usr/bin/env bash
# Azure's answers to the cloud hooks that the cloud-neutral scripts in
# deploy/lib call (demos.sh, builder.sh, site-values.sh). lib.sh's
# source_cloud_hooks sources it after lib.sh; do not run it.
#
# The contract every deploy/<cloud>/hooks.sh implements (deploy/README.md):
#
#   cloud_tenant_values <tenant>  YAML for the demo chart: the tenant's cloud
#                                 identity (workspace.cloudIdentity.<cloud>.*)
#                                 and the native identity of the pods that keep
#                                 it (workspace.privacyIdentity.*, memory.*).
#                                 Runs after the tenant step, which made it.
#   cloud_kms_values <tenant>     YAML for a Poppy Company: where the account
#                                 tools' key is (poppy.account.encryption.*).
#   cloud_memory_values <tenant>  YAML for a tenant whose profile turns memory
#                                 on: where its documents are (memory.*), or
#                                 memory.enabled: false when the site has none.
#   cloud_before_chart <tenant>   make the trust the chart's workloads need,
#                                 before the chart (demos.sh, builder.sh).
#   cloud_after_chart <tenant>    remove the trust the chart left unused, once
#                                 it is applied (demos.sh only; never after a
#                                 failed install).
#
# The YAML hooks print only YAML on stdout. A hook that fails (a missing site
# field, a failed lookup) says why on stderr and returns non-zero; the callers
# run them at the top level, so the failure stops the script.
#
# shellcheck source=az.sh
source "$(dirname "${BASH_SOURCE[0]}")/az.sh"

# cloud_tenant_values: the workspace's identity, from the omnia-workspace
# ConfigMap tenant.sh wrote (YAML strings): cloudIdentity, the Workspace cloud
# identity `models` every agent and platform workload runs on; nativeIdentity,
# the annotations and labels of the two pods that keep native workload
# identity (privacy-api for the Key Vault key, the ingest CronJob for Blob).
# In a dry run nothing was written, so placeholders stand in.
cloud_tenant_values() {
  local tenant="$1" cloud native
  if [ "${DRY_RUN:-0}" = "1" ]; then
    cloud=$'azure:\n  clientID: "<client-id>"\n  tenantID: "<tenant-id>"'
    native=$'serviceAccountAnnotations:\n  azure.workload.identity/client-id: "<client-id>"\n  azure.workload.identity/tenant-id: "<tenant-id>"\npodLabels:\n  azure.workload.identity/use: "true"'
  else
    cloud="$("${KUBECTL[@]}" -n "$tenant" get configmap omnia-workspace -o jsonpath='{.data.cloudIdentity}')" || return 1
    native="$("${KUBECTL[@]}" -n "$tenant" get configmap omnia-workspace -o jsonpath='{.data.nativeIdentity}')" || return 1
  fi
  if [ "$(printf '%s\n' "$cloud" | yq e '(.azure.tenantID // "") != "" and (.azure.clientID // "") != ""' -)" != "true" ]; then
    echo "configmap omnia-workspace in $tenant has no azure ids in cloudIdentity (run make tenant WS=$tenant)" >&2
    return 1
  fi
  if [ "$(printf '%s\n' "$native" | yq e '(.serviceAccountAnnotations // {} | length) > 0' -)" != "true" ]; then
    echo "configmap omnia-workspace in $tenant has no serviceAccountAnnotations in nativeIdentity (run make tenant WS=$tenant)" >&2
    return 1
  fi
  # Every value a string, as the chart's annotations and labels need.
  CLOUD_ID="$cloud" NATIVE="$native" yq e -n '
    (strenv(CLOUD_ID) | from_yaml) as $c |
    (strenv(NATIVE) | from_yaml) as $n |
    (($n.serviceAccountAnnotations // {}) | map_values(tostring)) as $sa |
    (($n.podLabels // {}) | map_values(tostring)) as $pl |
    .workspace.cloudIdentity.azure.tenantID = ($c.azure.tenantID | tostring) |
    .workspace.cloudIdentity.azure.clientID = ($c.azure.clientID | tostring) |
    .workspace.privacyIdentity.serviceAccountAnnotations = $sa |
    .workspace.privacyIdentity.podLabels = $pl |
    .memory.serviceAccountAnnotations = $sa |
    .memory.podLabels = $pl |
    (.. | select(tag == "!!str")) style="double"'
}

# cloud_kms_values: the account tools seal tokens under a key in the site's
# Key Vault. Assumes Azure's public cloud: https://<name>.vault.azure.net/.
cloud_kms_values() {
  local vault
  vault="$(site_req azure.keyVault.name)" || return 1
  VAULT="https://$vault.vault.azure.net/" yq e -n '.poppy.account.encryption.vaultURL = strenv(VAULT)'
}

# cloud_memory_values: the tenant's documents are in the Blob container
# <tenant>-documents of the site's azure.memory.storageAccount; without an
# azure.memory block memory is turned off, and the chart renders no ingest
# CronJob.
cloud_memory_values() {
  local tenant="$1" account
  if site_has azure.memory; then
    account="$(site_req azure.memory.storageAccount)" || return 1
    ACCOUNT_URL="https://$account.blob.core.windows.net" CONTAINER="$tenant-documents" \
      yq e -n '.memory.blob.accountURL = strenv(ACCOUNT_URL) | .memory.blob.container = strenv(CONTAINER)'
  else
    echo "memory: off for $tenant (site.yaml has no azure.memory block)" >&2
    yq e -n '.memory.enabled = false'
  fi
}

# cloud_before_chart: federate the workspace's subjects (identity.sh). The old
# trust stays, so the workloads keep working until the chart moves them.
cloud_before_chart() {
  bash "$(dirname "${BASH_SOURCE[0]}")/identity.sh" "$1"
}

# cloud_after_chart: Omnia's "Move from per-agent federation" order: only once
# the chart has applied the Workspace is the old trust removed.
cloud_after_chart() {
  bash "$(dirname "${BASH_SOURCE[0]}")/identity.sh" --prune "$1"
}
