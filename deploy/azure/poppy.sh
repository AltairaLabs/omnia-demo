#!/usr/bin/env bash
# The Azure side of the Poppy demo, on your own install: the DNS records for
# its hosts, the Key Vault key the account tools seal exchanged tokens with,
# and the right to use that key for each tenant that needs it. Idempotent.
#
#   deploy/azure/poppy.sh
#
# It prints the vault URL to put in a profile's poppy.account.encryption.vaultURL.
# Which tenants get the key is read from the profiles in this repo
# (profiles/<tenant>.yaml), never from the cluster. DRY_RUN=1 prints each
# write instead of running it. PROFILES_DIR overrides the profiles directory
# (the tests point it at fixtures).
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# shellcheck source=../lib/lib.sh
source "$here/../lib/lib.sh"
# shellcheck source=az.sh
source "$here/az.sh"
# shellcheck source=../lib/hosts.sh
source "$here/../lib/hosts.sh"

profiles="${PROFILES_DIR:-$here/../../profiles}"

# Everything is read, and every required value resolved, before the first
# write. These run at the top level (not inside $(...) functions) so that a
# failure stops the script: bash clears errexit inside a command substitution.
dns_sub="$(site_req azure.dns.subscription)"
dns_rg="$(site_req azure.dns.resourceGroup)"
zone="$(site_req dns.zone)"
kv_name="$(site_req azure.keyVault.name)"
kv_rg="$(site_req azure.keyVault.resourceGroup)"
prefix="$(site_req azure.identityNamePrefix)"
id_rg="$(site_req azure.identityResourceGroup)"

# DNS lives in its own subscription, which may not be the install's: its
# calls use `az_in "$dns_sub"` rather than azm.

# The gateway's address: given directly, or read from its public IP resource
# (in azure.dns.gatewayPublicIP.subscription, default the install's subscription).
if site_has azure.dns.gatewayIP; then
  gateway_ip="$(site_get azure.dns.gatewayIP)"
elif site_has azure.dns.gatewayPublicIP.name; then
  pip_rg="$(site_req azure.dns.gatewayPublicIP.resourceGroup)"
  pip_name="$(site_req azure.dns.gatewayPublicIP.name)"
  pip_sub="$(site_get azure.dns.gatewayPublicIP.subscription)"
  gateway_ip="$(az_in "${pip_sub:-$AZ_SUB}" network public-ip show -g "$pip_rg" -n "$pip_name" --query ipAddress -o tsv)"
else
  site_req azure.dns.gatewayIP
fi
if [ -z "$gateway_ip" ]; then
  echo "gateway public IP has no address yet" >&2
  exit 1
fi

vault_id="$(azm keyvault show -g "$kv_rg" --name "$kv_name" --query id -o tsv)"
if [ -z "$vault_id" ]; then
  echo "key vault $kv_name not found" >&2
  exit 1
fi
key_scope="$vault_id/keys/omnia-connections"

# The tenants that seal exchanged tokens under this key: those whose profile
# turns Poppy and its sign-in on and names the Key Vault as the key provider.
# common.yaml holds shared values, not a tenant.
tenants=()
for f in "$profiles"/*.yaml; do
  t="$(basename "$f" .yaml)"
  [ "$t" = common ] && continue
  want="$(yq e '.poppy.enabled == true and .poppy.auth.enabled == true and .poppy.account.encryption.kmsProvider == "azure-keyvault"' "$f")"
  [ "$want" = "true" ] && tenants+=("$t")
done

# Principal ids, read now so a missing identity stops the script before any write.
principals=()
# (${#tenants[@]} guards below: an empty array trips set -u on bash 3.2.)
for ((i = 0; i < ${#tenants[@]}; i++)); do
  t="${tenants[$i]}"
  p="$(identity_lookup "$id_rg" "$prefix-$t" principalId "$t")" || exit 1
  principals+=("$p")
done

# DNS: point each host at the gateway. A record set is replaced, not edited:
# if it exists, delete it, then add the address. Whether it exists is asked,
# not guessed: a delete that failed quietly (no rights, throttling, the wrong
# zone) would leave the old address beside the new one. Only a not-found answer
# means "nothing to delete"; any other failure stops the script.
for h in $(poppy_dns_names); do
  if shown="$(az_in "$dns_sub" network dns record-set a show -g "$dns_rg" -z "$zone" -n "$h" -o none 2>&1)"; then
    run az_in "$dns_sub" network dns record-set a delete -g "$dns_rg" -z "$zone" -n "$h" --yes
  else
    if ! is_not_found "$shown"; then
      echo "looking up $h.$zone failed: $shown" >&2
      exit 1
    fi
  fi
  run az_in "$dns_sub" network dns record-set a add-record -g "$dns_rg" -z "$zone" -n "$h" \
    -a "$gateway_ip" --ttl 300 --output none
  echo "==> $h.$zone -> $gateway_ip"
done

# The key goes in through ARM (Microsoft.KeyVault/vaults/keys), not the vault's
# own key API: the vault is RBAC-only and the person running this holds no
# data-plane key role. ARM creates a key only if it is absent and never returns
# key material.
if ! azm resource show --ids "$key_scope" -o none 2>/dev/null; then
  echo "==> creating key omnia-connections in $kv_name"
  run azm rest --method put --url "https://management.azure.com$key_scope?api-version=2023-07-01" \
    --body '{"properties":{"kty":"RSA","keySize":3072,"keyOps":["wrapKey","unwrapKey"]}}' -o none
fi

# Key Vault Crypto User on the key, to the named tenant identities only.
for ((i = 0; i < ${#tenants[@]}; i++)); do
  mi="$prefix-${tenants[$i]}"
  held="$(azm role assignment list --assignee "${principals[$i]}" --scope "$key_scope" \
    --role 'Key Vault Crypto User' --query '[0].id' -o tsv)"
  if [ -z "$held" ]; then
    echo "==> granting $mi Key Vault Crypto User on omnia-connections"
    run azm role assignment create --assignee-object-id "${principals[$i]}" \
      --assignee-principal-type ServicePrincipal --role 'Key Vault Crypto User' \
      --scope "$key_scope" -o none
  fi
done

echo "==> vault-url https://$kv_name.vault.azure.net/ (a profile's poppy.account.encryption.vaultURL)"
