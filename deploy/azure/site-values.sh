#!/usr/bin/env bash
# One tenant's Helm values that come from site.yaml: the values the profiles in
# profiles/ leave out because they belong to your install (your DNS zone,
# Entra groups, Key Vault, sign-in provider, gateway). Writes YAML to stdout, to
# be layered after the profile:
#
#   helm upgrade --install <t> charts/omnia-demo -f profiles/common.yaml \
#     -f profiles/<t>.yaml -f <(deploy/azure/site-values.sh <t>)
#
#   deploy/azure/site-values.sh <tenant>
#
# Every tenant gets the owner groups. The Poppy Companies, Ellen's assistant and
# the Halvern catalogue also get the hosts built from dns.zone and the rest of
# what only they use. Larkmere also gets the scope guardrail when site.yaml has a
# `guardrail` block, and each Poppy Company the name of its upstream sign-in
# client Secret when site.yaml gives one. Every model role the profile's
# Providers need must be in site.yaml's `models`; a tenant whose profile has the
# card line on gets it turned off when there is no `models.realtime`. A required
# field that is missing stops the script before it prints anything.
#
# Assumes Azure's public cloud: the Key Vault URL is https://<name>.vault.azure.net/.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

tenant="${1:-}"
if [ -z "$tenant" ]; then
  echo "usage: site-values.sh <tenant>" >&2
  exit 1
fi

# shellcheck source=../lib/lib.sh
source "$here/../lib/lib.sh"
# shellcheck source=az.sh
source "$here/az.sh"

# Required values are resolved here, at the top level: inside $(...) helpers
# bash clears errexit, and a missing field would go unnoticed.
if [ "$(yq e '.ownerGroups | length' "$SITE")" -eq 0 ]; then
  echo "site.yaml: ownerGroups is required" >&2
  exit 1
fi

zone=""
case "$tenant" in
  larkmere-mutual | wrenmoor-energy | ellens-assistant) zone="$(site_req dns.zone)" ;;
esac

# The company's short name is its tenant's first word (larkmere, wrenmoor): the
# same names hosts.sh builds the DNS records from.
company="${tenant%%-*}"
case "$tenant" in
  larkmere-mutual | wrenmoor-energy)
    upstream_issuer="$(site_req poppy.upstream.issuer)"
    client_id="$(site_req "poppy.companies.$tenant.clientID")"
    # Optional: without it the profile's own Secret name stands.
    client_secret="$(site_get "poppy.companies.$tenant.clientSecretName")"
    vault="$(site_req azure.keyVault.name)"
    ;;
  halvern-partners)
    dashboard="$(site_req dashboardHost)"
    ;;
esac
# The Gateway every public route attaches to.
gw_name="" gw_ns="" gw_section=""
case "$tenant" in
  larkmere-mutual | wrenmoor-energy | ellens-assistant | halvern-partners)
    gw_name="$(site_req gateway.name)"
    gw_ns="$(site_req gateway.namespace)"
    gw_section="$(site_req gateway.sectionName)"
    ;;
esac

# Model roles. omnia-workspace makes one Provider per role in the site's
# `models` (llm-main, llm-long, llm-mini, embedding, voice-realtime, voice-stt,
# voice-tts), so every one the tenant uses needs its role there. A role is
# present when models.<role>.model is set, here and in the chart alike.
role_present() { [ -n "$(site_get "models.$1.model")" ]; }

profile_dir="${PROFILE_DIR:-$here/../../profiles}"
profile_files=()
for p in "$profile_dir/common.yaml" "$profile_dir/$tenant.yaml"; do
  if [ -f "$p" ]; then profile_files+=("$p"); fi
done
refs=""
if [ "${#profile_files[@]}" -gt 0 ]; then
  refs="$(yq ea '.. | select(tag == "!!str")' "${profile_files[@]}" | sort -u)"
fi

# The card line is a realtime voice agent. Without models.realtime the workspace
# has no voice Providers, so a profile's card line is turned off, not left
# pointing at a Provider that is not there. When it stays on, the Providers it
# runs on (the chart's defaults, or the profile's) are checked like the rest.
card_off=0
if [ "${#profile_files[@]}" -gt 0 ] &&
  [ "$(yq ea '. as $p ireduce ({}; . * $p) | .cardLine.enabled == true' "${profile_files[@]}")" = "true" ]; then
  if role_present realtime; then
    card_refs="$(yq ea '. as $p ireduce ({}; . * $p) | .cardLine | (.providerRef, .disclosureProviderRef) | select(. != null)' \
      "$here/../../charts/omnia-demo/values.yaml" "${profile_files[@]}")"
    refs="$refs"$'\n'"$card_refs"
  else
    card_off=1
  fi
fi

while IFS= read -r ref; do
  case "$ref" in
    llm-main | llm-long | llm-mini) role="${ref#llm-}" ;;
    embedding) role=embedding ;;
    voice-realtime | voice-stt | voice-tts) role="${ref#voice-}" ;;
    *) continue ;;
  esac
  if ! role_present "$role"; then
    echo "site.yaml: models.$role is required ($tenant uses $ref)" >&2
    exit 1
  fi
done <<<"$refs"

# The scope guardrail's gateway key, from the install's secret store. Without a
# `guardrail` block the profile leaves it off, and the chart strips the validator.
guard_store="" guard_key=""
if [ "$tenant" = larkmere-mutual ] && site_has guardrail; then
  guard_store="$(site_req guardrail.clusterSecretStore)"
  guard_key="$(site_req guardrail.key)"
fi

yq e -n '.workspace.roleBindings = [{"groups": load(strenv(SITE)).ownerGroups, "role": "owner"}]'

if [ "$card_off" = 1 ]; then
  echo "card line: off for $tenant (site.yaml has no models.realtime)" >&2
  yq e -n '.cardLine.enabled = false'
fi

if [ -n "$guard_store" ]; then
  STORE="$guard_store" KEY="$guard_key" \
    yq e -n '.piiChat.guardrail.enabled = true | .piiChat.guardrail.clusterSecretStore = strenv(STORE) | .piiChat.guardrail.keyVaultSecret = strenv(KEY)'
fi

# Memory is optional. A tenant whose profile turns memory on reads its documents
# from the Blob container <tenant>-documents in the site's azure.memory.storageAccount;
# without a site `azure.memory` block it is turned off instead, and the chart renders
# no ingest CronJob. The block's fields are resolved here, at the top level,
# for the reason given above.
if [ -f "$profile_dir/$tenant.yaml" ] && [ "$(yq e '.memory.enabled' "$profile_dir/$tenant.yaml")" = "true" ]; then
  if site_has azure.memory; then
    account="$(site_req azure.memory.storageAccount)"
    ACCOUNT_URL="https://$account.blob.core.windows.net" CONTAINER="$tenant-documents" \
      yq e -n '.memory.blob.accountURL = strenv(ACCOUNT_URL) | .memory.blob.container = strenv(CONTAINER)'
  else
    echo "memory: off for $tenant (site.yaml has no azure.memory block)" >&2
    yq e -n '.memory.enabled = false'
  fi
fi

case "$tenant" in
  larkmere-mutual | wrenmoor-energy)
    DOMAIN="$company.$zone" ASSISTANT="https://assistant.$zone/agent.json" \
      ISSUER="https://auth.$company.$zone" UPSTREAM="$upstream_issuer" CLIENT_ID="$client_id" \
      VAULT="https://$vault.vault.azure.net/" GW_NAME="$gw_name" GW_NS="$gw_ns" GW_SECTION="$gw_section" \
      SECRET="$client_secret" \
      yq e -n '
        .poppy.domain = strenv(DOMAIN) |
        .poppy.allow = [strenv(ASSISTANT)] |
        .poppy.auth.issuer = strenv(ISSUER) |
        .poppy.auth.gateway.upstream.issuer = strenv(UPSTREAM) |
        .poppy.auth.gateway.upstream.clientID = strenv(CLIENT_ID) |
        (select(strenv(SECRET) != "") | .poppy.auth.gateway.upstream.clientSecretRef) = strenv(SECRET) |
        .poppy.auth.accessTokens.audiences = ["https://" + strenv(DOMAIN)] |
        .poppy.account.audience = "https://" + strenv(DOMAIN) + "/api" |
        .poppy.account.encryption.vaultURL = strenv(VAULT) |
        .poppy.gatewayName = strenv(GW_NAME) |
        .poppy.gatewayNamespace = strenv(GW_NS) |
        .poppy.gatewaySectionName = strenv(GW_SECTION)'
    ;;
  ellens-assistant)
    HOST="assistant.$zone" LARKMERE="larkmere.$zone" WRENMOOR="wrenmoor.$zone" \
      GW_NAME="$gw_name" GW_NS="$gw_ns" GW_SECTION="$gw_section" \
      yq e -n '
        .personalAgent.host = strenv(HOST) |
        .personalAgent.knownCompanies = [strenv(LARKMERE), strenv(WRENMOOR)] |
        .poppy.gatewayName = strenv(GW_NAME) |
        .poppy.gatewayNamespace = strenv(GW_NS) |
        .poppy.gatewaySectionName = strenv(GW_SECTION)'
    ;;
  halvern-partners)
    GW_NAME="$gw_name" GW_NS="$gw_ns" GW_SECTION="$gw_section" DASHBOARD="$dashboard" \
      yq e -n '
        .catalogue.route.parentRefs = [{"name": strenv(GW_NAME), "namespace": strenv(GW_NS)}] |
        .catalogue.route.parentRefs[0].sectionName = strenv(GW_SECTION) |
        .catalogue.route.hostnames = [strenv(DASHBOARD)]'
    ;;
esac
