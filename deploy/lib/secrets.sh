#!/usr/bin/env bash
# Make the Secrets one demo tenant needs that no chart or cloud can make, on any
# cloud. What `make demos` runs for each tenant, after the tenant step (the
# namespace exists) and before the chart.
#
#   deploy/lib/secrets.sh <tenant>
#
# Only the Company sign-in (profile poppy.auth.enabled with
# poppy.auth.gateway.enabled) needs any:
#
# - The upstream client secret: this Company's client secret at your upstream
#   sign-in provider, which only you have. It comes from .env at the repo root
#   (ENV_FILE names another), variable <TENANT>_GATEWAY_CLIENT_SECRET (tenant in
#   upper case, "-" as "_"; .env.example lists them). Set, it is written to the
#   Secret every run, so changing .env changes the cluster. Unset, an existing
#   Secret is kept; with none, a warning says what to set and the rest of the
#   tenant still installs, without that Company's sign-in.
# - The token-exchange client secret (poppy.account.clientSecretRef): random
#   bytes the gateway and the account tools share. Made once when missing,
#   with the label privacy-api requires, and never replaced.
#
# Values never go on a command line: each Secret is a manifest piped to
# `kubectl apply -f -`. DRY_RUN=1 says what it would write, without values.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

tenant="${1:-}"
if [ -z "$tenant" ]; then
  echo "usage: secrets.sh <tenant>   (make demos)" >&2
  exit 1
fi

# shellcheck source=lib.sh
source "$here/lib.sh"

profile_dir="${PROFILE_DIR:-profiles}"
env_file="${ENV_FILE:-$DEPLOY_DIR/../.env}"

# profile_get <expr>: the expression on the tenant's merged profile, or nothing.
profile_get() {
  yq ea ". as \$p ireduce ({}; . * \$p) | $1 | select(. != null)" \
    "$profile_dir/common.yaml" "$profile_dir/$tenant.yaml"
}

# env_get <name>: the value of NAME=value in the .env file, or nothing. The
# file is read, never sourced, so nothing in it runs. One pair of matching
# quotes around the value is removed.
env_get() {
  [ -f "$env_file" ] || return 0
  local line v
  line="$(awk -v k="$1" 'index($0, k "=") == 1 { l = $0 } END { print l }' "$env_file")"
  [ -n "$line" ] || return 0
  v="${line#*=}"
  case "$v" in
    \"*\") v="${v#\"}"; v="${v%\"}" ;;
    \'*\') v="${v#\'}"; v="${v%\'}" ;;
  esac
  printf '%s' "$v"
}

# secret_exists <name>: succeed when the Secret is in the tenant's namespace.
# Only "not found" means absent; any other failure stops the script.
secret_exists() {
  local err
  if err="$("${KUBECTL[@]}" -n "$tenant" get secret "$1" -o name 2>&1 >/dev/null)"; then
    return 0
  fi
  if is_not_found "$err"; then
    return 1
  fi
  printf '%s\n' "$err" >&2
  exit 1
}

# apply_secret <name> <value> [label]: write the Secret, key clientSecret.
apply_secret() {
  if [ "${DRY_RUN:-0}" = "1" ]; then
    echo "DRY_RUN: ${KUBECTL[*]} -n $tenant apply -f - (Secret $1, key clientSecret${3:+, label $3})"
    return 0
  fi
  {
    printf 'apiVersion: v1\nkind: Secret\nmetadata:\n  name: %s\n  namespace: %s\n' "$1" "$tenant"
    if [ -n "${3:-}" ]; then
      printf '  labels:\n    %s: "true"\n' "$3"
    fi
    printf 'type: Opaque\ndata:\n  clientSecret: %s\n' "$(printf '%s' "$2" | base64 | tr -d '\n')"
  } | "${KUBECTL[@]}" -n "$tenant" apply -f - >/dev/null
}

if [ "$(profile_get '.poppy.auth.enabled')" != true ] ||
  [ "$(profile_get '.poppy.auth.gateway.enabled')" != true ]; then
  exit 0
fi

# The upstream client secret.
upstream="$(site_get "poppy.companies.$tenant.clientSecretName")"
upstream="${upstream:-$(profile_get '.poppy.auth.gateway.upstream.clientSecretRef')}"
if [ -n "$upstream" ]; then
  var="$(printf '%s' "$tenant" | tr '[:lower:]-' '[:upper:]_')_GATEWAY_CLIENT_SECRET"
  value="$(env_get "$var")"
  if [ -n "$value" ]; then
    apply_secret "$upstream" "$value"
    echo "==> Secret $upstream: from $var in .env"
  elif secret_exists "$upstream"; then
    echo "==> Secret $upstream: kept ($var is not set in .env)"
  else
    echo "WARNING: $tenant's sign-in is off until Secret $upstream exists: set $var in .env (see .env.example) and run make demos again" >&2
  fi
fi

# The token-exchange client secret.
exchange="$(profile_get '.poppy.account.clientSecretRef')"
if [ -n "$exchange" ] && ! secret_exists "$exchange"; then
  apply_secret "$exchange" "$(openssl rand -base64 48 | tr -d '\n')" \
    omnia.altairalabs.ai/token-exchange-client-secret
  echo "==> Secret $exchange: made (random)"
fi
