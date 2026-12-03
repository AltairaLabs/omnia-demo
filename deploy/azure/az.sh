#!/usr/bin/env bash
# Azure helpers for the deploy/azure scripts. Source it after ../lib/lib.sh;
# do not run it. Reads azure.subscription from the site file.

# az_in <subscription> <az args...>: run az pinned to a subscription. The real
# az rejects a global argument before the command group, so --subscription goes
# last. With RUN_PRINT=1 it prints the command instead (used by `run`).
az_in() {
  local sub="$1"
  shift
  if [ "${RUN_PRINT:-0}" = "1" ]; then
    echo az "$@" --subscription "$sub"
  else
    az "$@" --subscription "$sub"
  fi
}

# azm is az in the install's subscription; a script that needs another uses
# az_in <sub> directly. A missing subscription stops the sourcing script here.
AZ_SUB="$(site_req azure.subscription)" || exit 1
azm() { az_in "$AZ_SUB" "$@"; }

# identity_lookup <resource-group> <identity> <field> <tenant>: print one field of
# a tenant's managed identity (clientId, principalId). A missing identity says to
# run make azure-tenant; any other failure is shown as it is. Call it at the top
# level as `x="$(identity_lookup ...)" || exit 1`: bash clears errexit inside
# the $(...), so this function returns explicitly.
identity_lookup() {
  local rg="$1" name="$2" field="$3" tenant="$4" out err msg
  err="$(mktemp)"
  if out="$(azm identity show -g "$rg" -n "$name" --query "$field" -o tsv 2>"$err")"; then
    rm -f "$err"
    if [ -z "$out" ]; then
      echo "identity $name not found in $rg (run make azure-tenant WS=$tenant first)" >&2
      return 1
    fi
    printf '%s\n' "$out"
    return 0
  fi
  msg="$(cat "$err")"
  rm -f "$err"
  if is_not_found "$msg"; then
    echo "identity $name not found in $rg (run make azure-tenant WS=$tenant first)" >&2
  else
    echo "looking up identity $name failed: $msg" >&2
  fi
  return 1
}
