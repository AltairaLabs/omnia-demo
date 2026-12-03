#!/usr/bin/env bash
# Helpers shared by every cloud's deploy scripts. Source it; do not run it.
#
# Reads the site file (path in $SITE, default deploy/site.yaml) with mikefarah
# yq v4. Every write goes through `run`, so DRY_RUN=1 prints instead of acting.
# A cloud's own helpers (deploy/azure/az.sh) are sourced after this file.
set -euo pipefail

# The default site file is deploy/site.yaml, found from this file's place, so
# it does not depend on the directory a script is run from.
_lib_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# DEPLOY_DIR is deploy/: lib/ and one directory per cloud.
DEPLOY_DIR="$(dirname "$_lib_dir")"
SITE="${SITE:-$DEPLOY_DIR/site.yaml}"
unset _lib_dir
# Exported: yq load(strenv(SITE)) in the scripts reads it from the environment.
export SITE

# site_get <dotted.path>: print the value, or nothing when absent or null.
site_get() {
  yq e ".$1 | select(. != null)" "$SITE"
}

# site_has <dotted.path>: succeed when the key is present and non-null.
site_has() {
  [ "$(yq e "(.$1 != null)" "$SITE")" = "true" ]
}

# site_req <dotted.path>: print the value, or fail naming the field.
site_req() {
  local v
  v="$(site_get "$1")"
  if [ -z "$v" ]; then
    echo "site.yaml: $1 is required" >&2
    return 1
  fi
  printf '%s\n' "$v"
}

# is_not_found <message>: succeed when a CLI error says the thing is absent.
# Only that answer means "create it" or "run the step that makes it"; any other
# failure (no rights, throttling) stops the script rather than acting on a guess.
is_not_found() {
  case "$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')" in
    *notfound* | *"not found"* | *"does not exist"* | *"not exist"*) return 0 ;;
    *) return 1 ;;
  esac
}

# run <cmd...>: execute, or print "DRY_RUN: <cmd>" when DRY_RUN=1.
run() {
  if [ "${DRY_RUN:-0}" = "1" ]; then
    case "$(type -t "$1")" in
      # A wrapper function (az.sh's az_in, azm) prints the command it would
      # run when RUN_PRINT=1, so the dry run shows that, not the wrapper's name.
      function) echo "DRY_RUN: $(RUN_PRINT=1 "$@")" ;;
      *) echo "DRY_RUN: $*" ;;
    esac
  else
    "$@"
  fi
}

# The cloud the site runs on (azure, aws, gcp, other), and kubectl and helm,
# each pinned to the site's cluster. A missing field stops the sourcing script
# here, naming the field.
CLOUD="$(site_req cloud)" || exit 1
export CLOUD
_ctx="$(site_req kubeContext)" || exit 1
KUBECTL=(kubectl --context "$_ctx")
HELM=(helm --kube-context "$_ctx")
unset _ctx

# source_cloud_hooks: source deploy/$CLOUD/hooks.sh, the cloud's answers to
# the hooks the scripts in deploy/lib call (the contract is in
# deploy/README.md), or fail naming the file. Call it at the top level, so its
# definitions and a failure reach the calling script.
source_cloud_hooks() {
  local hooks="$DEPLOY_DIR/$CLOUD/hooks.sh"
  if [ ! -f "$hooks" ]; then
    echo "cloud $CLOUD has no deploy/$CLOUD/hooks.sh" >&2
    return 1
  fi
  # shellcheck source=/dev/null
  source "$hooks"
}

# cloud_step <step>: print the path of deploy/$CLOUD/<step>.sh, a step only a
# cloud can do, or fail naming it.
cloud_step() {
  local step="$DEPLOY_DIR/$CLOUD/$1.sh"
  if [ ! -f "$step" ]; then
    echo "$1 is not available on cloud $CLOUD (no deploy/$CLOUD/$1.sh)" >&2
    return 1
  fi
  printf '%s\n' "$step"
}
