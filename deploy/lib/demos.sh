#!/usr/bin/env bash
# Install one demo tenant, on any cloud: the cloud's tenant step
# (deploy/<cloud>/tenant.sh), then the omnia-demo chart with the profile, your
# site's values (site-values.sh) and the tenant's values from the cloud
# (cloud_tenant_values), between the cloud's two trust hooks: the trust the
# chart needs is made before it (cloud_before_chart), and the trust it left
# unused removed only once it is applied (cloud_after_chart). The hooks are the
# cloud's deploy/<cloud>/hooks.sh (deploy/README.md). A tenant with memory on
# then gets one memory-ingest run, started but not waited for. What
# `make demos` runs for each tenant.
#
#   deploy/lib/demos.sh <tenant>
#
# Environment (make sets them): CHART (default charts/omnia-demo), PROFILE_DIR
# (default profiles), and IMAGE_REGISTRY with IMAGE_TAG (both or neither; both
# replace the chart's image pins).
# DRY_RUN=1 prints each write instead of running it.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

tenant="${1:-}"
if [ -z "$tenant" ]; then
  echo "usage: demos.sh <tenant>   (make demos)" >&2
  exit 1
fi

# shellcheck source=lib.sh
source "$here/lib.sh"
source_cloud_hooks
tenant_step="$(cloud_step tenant)"

chart="${CHART:-charts/omnia-demo}"
profile_dir="${PROFILE_DIR:-profiles}"

# Both or neither, before anything is made.
if [ -n "${IMAGE_REGISTRY:-}" ] || [ -n "${IMAGE_TAG:-}" ]; then
  if [ -z "${IMAGE_REGISTRY:-}" ] || [ -z "${IMAGE_TAG:-}" ]; then
    echo "set both IMAGE_REGISTRY and IMAGE_TAG" >&2
    exit 1
  fi
fi

# The site's values first: a missing field stops here, before anything is made.
overlay="$(mktemp)"
tenant_values="$(mktemp)"
trap 'rm -f "$overlay" "$tenant_values"' EXIT
bash "$here/site-values.sh" "$tenant" >"$overlay"

image_set=()
if [ -n "${IMAGE_REGISTRY:-}" ]; then
  image_set=(--set-string "images.registry=$IMAGE_REGISTRY" --set-string "images.tag=$IMAGE_TAG")
  echo "==> Images: $IMAGE_REGISTRY, tag $IMAGE_TAG"
fi

echo "==> $tenant"
bash "$tenant_step" "$tenant"

# The Secrets no chart or cloud can make (the Company sign-in's), from .env,
# now the namespace exists.
PROFILE_DIR="$profile_dir" bash "$here/secrets.sh" "$tenant"

# The tenant's values only the cloud knows (its identity, which the tenant
# step made), layered last.
cloud_tenant_values "$tenant" >"$tenant_values"

# The trust the chart's workloads need, before the chart; the old trust stays,
# so they keep working. A failed or timed-out install stops here (set -e) and
# cloud_after_chart does not run, so the old trust stays.
cloud_before_chart "$tenant"

quiet=/dev/null
if [ "${DRY_RUN:-0}" = "1" ]; then quiet=/dev/stdout; fi
run "${HELM[@]}" upgrade --install "$tenant" "$chart" -n "$tenant" \
  -f "$profile_dir/common.yaml" -f "$profile_dir/$tenant.yaml" -f "$overlay" \
  -f "$tenant_values" \
  --set "namespace=$tenant" ${image_set[@]+"${image_set[@]}"} \
  --wait --timeout 10m >"$quiet"

cloud_after_chart "$tenant"

# A tenant whose profile turns memory on gets its first crawl now: the
# memory-ingest CronJob runs hourly and is no Helm hook, so without this run
# memory would hold nothing (after an install) or only what the last run saw
# (after an upgrade) for up to an hour. It is started, not waited for.
memory_on="$(yq ea '. as $p ireduce ({}; . * $p) | .memory.enabled == true' \
  "$profile_dir/common.yaml" "$profile_dir/$tenant.yaml")"
if [ "$memory_on" = true ]; then
  ingest_job="memory-ingest-deploy-$(date +%s)"
  run "${KUBECTL[@]}" -n "$tenant" create job "$ingest_job" --from=cronjob/memory-ingest
  echo "==> first memory crawl started; follow it: ${KUBECTL[*]} -n $tenant logs -f job/$ingest_job"
fi
