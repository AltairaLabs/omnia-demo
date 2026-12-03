#!/usr/bin/env bash
# Install one demo tenant: its Azure side (tenant.sh), the federation of its
# identity (identity.sh), the omnia-demo chart with the profile, your site's
# values and the workspace's identity, then the removal of the trust the chart
# made unused (identity.sh --prune). What `make demos` runs for each tenant.
#
#   deploy/azure/demos.sh <tenant>
#
# Environment (make sets them): CHART (default charts/omnia-demo), PROFILE_DIR
# (default profiles), IMAGE_ENV (default .images.env; when the file
# exists its IMAGE_REGISTRY and IMAGE_TAG replace the chart's image pins).
# DRY_RUN=1 prints each write instead of running it.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

tenant="${1:-}"
if [ -z "$tenant" ]; then
  echo "usage: demos.sh <tenant>   (make demos)" >&2
  exit 1
fi

# shellcheck source=../lib/lib.sh
source "$here/../lib/lib.sh"
# shellcheck source=az.sh
source "$here/az.sh"

chart="${CHART:-charts/omnia-demo}"
profile_dir="${PROFILE_DIR:-profiles}"
image_env="${IMAGE_ENV:-.images.env}"

# The site's values first: a missing field stops here, before anything is made.
overlay="$(mktemp)"
trap 'rm -f "$overlay"' EXIT
bash "$here/site-values.sh" "$tenant" >"$overlay"

image_set=()
if [ -f "$image_env" ]; then
  reg="$(awk -F' *:?= *' '$1=="IMAGE_REGISTRY"{print $2}' "$image_env")"
  tag="$(awk -F' *:?= *' '$1=="IMAGE_TAG"{print $2}' "$image_env")"
  image_set=(--set-string "images.registry=$reg" --set-string "images.tag=$tag")
  echo "==> Images: $reg, tag $tag ($image_env)"
fi

echo "==> $tenant"
bash "$here/tenant.sh" "$tenant"

# The workspace's identity, from the ConfigMap tenant.sh wrote (YAML strings):
# cloudIdentity, the Workspace cloud identity `models` every agent and platform
# workload runs on; nativeIdentity, the annotations and labels of the two pods
# that keep native workload identity (privacy-api for the Key Vault key, the
# ingest CronJob for Blob). In a dry run nothing was written, so placeholders
# stand in.
if [ "${DRY_RUN:-0}" = "1" ]; then
  cloud=$'azure:\n  clientID: "<client-id>"\n  tenantID: "<tenant-id>"'
  native=$'serviceAccountAnnotations:\n  azure.workload.identity/client-id: "<client-id>"\n  azure.workload.identity/tenant-id: "<tenant-id>"\npodLabels:\n  azure.workload.identity/use: "true"'
else
  cloud="$("${KUBECTL[@]}" -n "$tenant" get configmap omnia-workspace -o jsonpath='{.data.cloudIdentity}')"
  native="$("${KUBECTL[@]}" -n "$tenant" get configmap omnia-workspace -o jsonpath='{.data.nativeIdentity}')"
fi
tenant_id="$(printf '%s\n' "$cloud" | yq e '.azure.tenantID // ""' -)"
client_id="$(printf '%s\n' "$cloud" | yq e '.azure.clientID // ""' -)"
if [ -z "$client_id" ] || [ -z "$tenant_id" ]; then
  echo "configmap omnia-workspace in $tenant has no azure ids in cloudIdentity (run make tenant WS=$tenant)" >&2
  exit 1
fi
native_entries="$(printf '%s\n' "$native" | yq e '(.serviceAccountAnnotations // {} | to_entries | .[] | "serviceAccountAnnotations\t" + .key + "\t" + .value), (.podLabels // {} | to_entries | .[] | "podLabels\t" + .key + "\t" + .value)' -)"
case "$native_entries" in *serviceAccountAnnotations*) ;; *)
  echo "configmap omnia-workspace in $tenant has no serviceAccountAnnotations in nativeIdentity (run make tenant WS=$tenant)" >&2
  exit 1
  ;;
esac
# The native entries go to privacy-api (workspace.privacyIdentity) and the
# ingest CronJob (memory.*). A key's dots are escaped for --set.
privacy_set=() memory_set=()
while IFS=$'\t' read -r kind key value; do
  [ -n "$kind" ] || continue
  key="${key//./\\.}"
  privacy_set+=(--set-string "workspace.privacyIdentity.$kind.$key=$value")
  memory_set+=(--set-string "memory.$kind.$key=$value")
done <<<"$native_entries"
identity_set=(--set-string "workspace.cloudIdentity.azure.tenantID=$tenant_id"
  --set-string "workspace.cloudIdentity.azure.clientID=$client_id"
  "${privacy_set[@]}" "${memory_set[@]}")

# Omnia's "Move from per-agent federation" order: federate the new subject
# (the old trust stays, so the workloads keep working), apply the Workspace,
# and only once it is applied remove the old trust. A failed or timed-out
# install stops here (set -e) and the old trust stays.
bash "$here/identity.sh" "$tenant"

quiet=/dev/null
if [ "${DRY_RUN:-0}" = "1" ]; then quiet=/dev/stdout; fi
run "${HELM[@]}" upgrade --install "$tenant" "$chart" -n "$tenant" \
  -f "$profile_dir/common.yaml" -f "$profile_dir/$tenant.yaml" -f "$overlay" \
  --set "namespace=$tenant" ${image_set[@]+"${image_set[@]}"} \
  "${identity_set[@]}" \
  --wait --timeout 10m >"$quiet"

bash "$here/identity.sh" --prune "$tenant"
