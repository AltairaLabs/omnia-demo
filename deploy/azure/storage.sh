#!/usr/bin/env bash
# The storage account that holds each tenant's documents for institutional
# memory, and your own right to write into it. Run once, before
# make azure-memory. Idempotent: an account that exists is left as it is, and a
# role you already hold is not granted again.
#
#   deploy/azure/storage.sh
#
# 1. Creates azure.memory.storageAccount in azure.memory.resourceGroup when it does not
#    exist: StorageV2, Entra ID only (shared key access off), no public blob
#    access, TLS 1.2. Its region is azure.memory.location, or the resource group's.
#    The resource group itself is yours to bring.
# 2. Grants you (the signed-in user or service principal) Storage Blob Data
#    Contributor on the account, unless you already hold it or Storage Blob
#    Data Owner there, directly, through a group, or inherited. Owner or
#    Contributor on the subscription is not enough: those are control-plane
#    roles, and make azure-memory writes blobs through the data plane.
#
# Granting needs the right to assign roles on the account (Owner, User Access
# Administrator or Role Based Access Control Administrator). Without it, the
# script stops and prints the commands for someone who has it.
#
# DRY_RUN=1 prints each write instead of running it.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# shellcheck source=../lib/lib.sh
source "$here/../lib/lib.sh"
# shellcheck source=az.sh
source "$here/az.sh"

if ! site_has azure.memory; then
  echo "no azure.memory block in site.yaml: nothing to do"
  exit 0
fi

acct="$(site_req azure.memory.storageAccount)"
rg="$(site_req azure.memory.resourceGroup)"
location="$(site_get azure.memory.location)"

# Role definition ids are the same in every tenant.
blob_reader_role=2a2b9908-6ea1-4ae2-8e65-a410df84e7d1

errf="$(mktemp)"
trap 'rm -f "$errf"' EXIT

# Who is running this: its object id, and whether it is a User or a
# ServicePrincipal (role assignment create needs to be told which).
user_type="$(azm account show --query user.type -o tsv)"
user_name="$(azm account show --query user.name -o tsv)"
case "$user_type" in
  user)
    principal_type=User
    me="$(az ad signed-in-user show --query id -o tsv)"
    ;;
  servicePrincipal)
    principal_type=ServicePrincipal
    me="$(az ad sp show --id "$user_name" --query id -o tsv)"
    ;;
  *)
    echo "cannot tell who is signed in (az account show: user.type '$user_type')" >&2
    exit 1
    ;;
esac
if [ -z "$me" ]; then
  echo "cannot read the object id of $user_name" >&2
  exit 1
fi

# The account.
if acct_id="$(azm storage account show -g "$rg" -n "$acct" --query id -o tsv 2>"$errf")"; then
  echo "storage account $acct exists in $rg"
else
  err="$(cat "$errf")"
  if ! is_not_found "$err"; then
    echo "looking up storage account $acct failed: $err" >&2
    exit 1
  fi
  if [ -z "$location" ]; then
    if ! location="$(azm group show -n "$rg" --query location -o tsv 2>"$errf")"; then
      echo "resource group $rg: $(cat "$errf")" >&2
      echo "create it, or set azure.memory.resourceGroup to one that exists" >&2
      exit 1
    fi
  fi
  echo "==> creating storage account $acct in $rg ($location)"
  run azm storage account create -g "$rg" -n "$acct" -l "$location" \
    --kind StorageV2 --sku Standard_LRS \
    --allow-shared-key-access false --allow-blob-public-access false \
    --min-tls-version TLS1_2 -o none
  # Built, not read back, so a dry run has a scope to print too.
  acct_id="/subscriptions/$AZ_SUB/resourceGroups/$rg/providers/Microsoft.Storage/storageAccounts/$acct"
fi

# Your data-plane role on it.
held="$(azm role assignment list --assignee "$me" --scope "$acct_id" --include-inherited --include-groups \
  --query "[?roleDefinitionName=='Storage Blob Data Contributor' || roleDefinitionName=='Storage Blob Data Owner'] | [0].id" \
  -o tsv)"
if [ -n "$held" ]; then
  echo "$user_name already holds a Blob data role on $acct"
  exit 0
fi

grant=(role assignment create --assignee-object-id "$me" --assignee-principal-type "$principal_type"
  --role 'Storage Blob Data Contributor' --scope "$acct_id" -o none)
echo "==> granting $user_name Storage Blob Data Contributor on $acct"
if ! run azm "${grant[@]}" 2>"$errf"; then
  cat "$errf" >&2
  cond="((!(ActionMatches{'Microsoft.Authorization/roleAssignments/write'})) OR (@Request[Microsoft.Authorization/roleAssignments:RoleDefinitionId] ForAnyOfAnyValues:GuidEquals {$blob_reader_role})) AND ((!(ActionMatches{'Microsoft.Authorization/roleAssignments/delete'})) OR (@Resource[Microsoft.Authorization/roleAssignments:RoleDefinitionId] ForAnyOfAnyValues:GuidEquals {$blob_reader_role}))"
  cat >&2 <<EOF

You cannot assign roles on $acct. Ask someone who can (Owner or User Access
Administrator there) to run these, then run make azure-memory:

  az role assignment create --assignee-object-id $me --assignee-principal-type $principal_type \\
    --role 'Storage Blob Data Contributor' --scope $acct_id --subscription $AZ_SUB

  # lets make azure-memory give each tenant identity read access to its own
  # container, and nothing else
  az role assignment create --assignee-object-id $me --assignee-principal-type $principal_type \\
    --role 'Role Based Access Control Administrator' --scope $acct_id --subscription $AZ_SUB \\
    --condition-version 2.0 --condition "$cond"
EOF
  exit 1
fi

echo "A new role takes a few minutes to reach the data plane: wait before make azure-memory."
