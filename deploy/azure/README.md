# Deploying the demos onto your own Omnia on AKS

These scripts install the demo tenants onto an Omnia you already run on AKS.
They bring no Omnia and no cluster of their own. The demos were first run on
the maintainers' own deployment; everything that was specific to it is now a
field in `deploy/site.yaml`.

`deploy/azure/site.example.yaml` documents every field, with placeholders.
Copy it to `deploy/site.yaml` (gitignored) and fill it in; this page does
not repeat it. A required field that is missing stops a script with
`site.yaml: <field> is required`, before anything is changed.

`make demos`, `make builder` and `make omnia-values` run the cloud-neutral
scripts in `deploy/lib`; what only Azure knows (the tenant's identity, the Key
Vault URL, the Blob container, `identity.sh` around the chart) comes from
`deploy/azure/hooks.sh` (the contract is in [deploy/README.md](../README.md)).

## What it needs

Your install, ready before the first command:

| Need | Used for | `site.yaml` |
| --- | --- | --- |
| Omnia on AKS, with the OIDC issuer and workload identity on | each agent, arena worker, eval worker and memory-api runs as the tenant's managed identity through the Workspace cloud identity `models` (one federated subject, `omnia-identity-models`); privacy-api and the ingest CronJob keep native workload identity | `kubeContext`, `azure.aks.*`, `omnia.*` |
| A Postgres Flexible Server | each tenant gets sessions, memory and consent databases | `postgres.*` |
| An Azure AI Foundry account (and optionally a speech account) | the tenant identity is granted `Cognitive Services OpenAI User` on it; each role in `models` (deployment names) becomes a Provider | `azure.foundry.*` (endpoint, account ID), `azure.voice.*`, and the top-level `models` roles (`main`, `long`, `mini`, `embedding`, `realtime`, `stt`, `tts`; each names a deployment, and becomes the Provider `llm-main`, `llm-long`, `llm-mini`, `embedding`, `voice-realtime`, `voice-stt`, `voice-tts`) |
| An Azure DNS zone | A records for the Poppy hosts (`larkmere.<zone>`, `auth.larkmere.<zone>`, `assistant.<zone>`, ...) | `dns.*`, `azure.dns.*`, `dashboardHost` |
| A Gateway and a TLS source (cert-manager or another) | the hosts above are served from it; its certificate must cover them | `gateway.*` |
| A Key Vault | the key `omnia-connections`, which Poppy account tools seal tokens with | `azure.keyVault.*` |
| External Secrets, if the Postgres password lives in a vault | otherwise a plain Secret holds it. With External Secrets, the databases Job still reads a Secret `omnia-db-admin` (key `PGPASSWORD`) in the Omnia namespace, which you create (see below) | `postgres.adminPassword` |
| A ClusterSecretStore holding an AI gateway key (optional) | the scope guardrail on Larkmere's member assistant. Without it the guardrail is off | `guardrail.*` |
| NFS storage account (optional) | a shared content volume per tenant | `contentVolume.nfs.*` |
| A resource group for a Blob storage account (optional) | `make storage` creates the account in it (or uses one you already have): one private container per tenant, `<tenant>-documents`, holding the company's documents for institutional memory. Without an `azure.memory` block, memory is off for every tenant | `azure.memory.*` |
| A registry with your own dev image build (optional) | `make demos IMAGE_REGISTRY=... IMAGE_TAG=...` runs the images from it | not built here |

On your machine: `az`, `kubectl`, `helm`, `jq` and mikefarah `yq` v4, signed in
to the subscription, with a kubeconfig context for the cluster
(`kubeContext`). Every `kubectl` and `helm` call names that context, and
every `az` call names its subscription, so nothing depends on what is current.

## The rights you need

The scripts act as you. Nothing is granted to anyone but the identities and
ServiceAccounts they name. A tenant's identity trusts at most three subjects in
its namespace: `omnia-identity-models` (the Workspace cloud identity, minted by
the operator for entitled workloads only), `privacy-<tenant>` where the tenant
uses the Key Vault key, and `memory-ingest` where memory is on.

| Step | Azure calls | Right |
| --- | --- | --- |
| `tenant` | `az identity create` in `azure.identityResourceGroup`; `az role assignment create` of `Cognitive Services OpenAI User` on the Foundry (and speech) account | Managed Identity Contributor on the resource group; Role Based Access Control Administrator on the Foundry and speech accounts (conditioned to assign only `Cognitive Services OpenAI User` if you like) |
| `demos`, `builder` (`identity.sh`) | `az aks show` (reads the OIDC issuer); `az identity federated-credential list/create/delete` | Reader on the cluster; Managed Identity Contributor on the identity resource group |
| `poppy` | `az network dns record-set a show/add-record/delete` in the zone (its subscription is `azure.dns.subscription`); `az network public-ip show` if you name a public IP (in `azure.dns.gatewayPublicIP.subscription` if set); `az keyvault show`; `az rest --method put` of the Key Vault key `omnia-connections` through ARM; `az role assignment create` of `Key Vault Crypto User` on that key | DNS Zone Contributor on the zone; Reader on the vault, the public IP and the identity resource group (it reads each tenant identity's principal); Key Vault Contributor on the vault; Role Based Access Control Administrator on the key (conditioned to assign only `Key Vault Crypto User` if you like) |
| `storage` | `az storage account show/create`; `az group show` (the region); `az account show`, `az ad signed-in-user show` or `az ad sp show` (who you are); `az role assignment list/create` of `Storage Blob Data Contributor` on the account, for you | Contributor on the resource group (to create the account); Owner, User Access Administrator or Role Based Access Control Administrator on the account (to grant yourself the data role). Without the latter it stops and prints the grants (this data role, and the conditioned Role Based Access Control Administrator `memory` needs) for someone who has it |
| `memory` | `az storage container/blob ...` with `--auth-mode login` (data plane); `az role assignment create` of `Storage Blob Data Reader` on one container; `az storage account show`, `az identity show` | Storage Blob Data Contributor on the storage account (a control-plane Owner or Contributor is not enough: the data plane needs its own role); Role Based Access Control Administrator on the account, conditioned to assign only `Storage Blob Data Reader`; Reader on the account and on the identity resource group |

`memory` uses Entra ID only: no account key, connection string or SAS, and
no public access. The tenant's identity gets `Storage Blob Data Reader` on its
own container, never the account.

In the cluster, `tenant` and `make demos` run `helm upgrade --install`,
which creates namespaces and the chart's Workspace, ServiceAccounts, Roles and
Jobs, so the context needs rights to do that and to read AgentRuntimes. It
also needs to read Secrets in the tenant namespaces: the chart keeps each
workspace's Redis password by looking up its `workspace-redis` Secret, and
without that right every upgrade generates a new password, which the
running session-api, memory-api and privacy-api pods don't pick up
(Redis answers them `WRONGPASS`).

## First install, in order

1. **Write `deploy/site.yaml`** from `site.example.yaml`.
2. **`make omnia-values`** writes `out/omnia-values.yaml` and prints
   `TLS hosts: ...`. Merge the file into the values of the install that runs
   Omnia (default exposure on your Gateway, and the trusted token issuers),
   upgrade it, and make its certificate cover the printed hosts. `valuesRoot`
   in `site.yaml` places the values under your umbrella chart if you have one.
   The trusted issuers it lists are the demo's stand-in identity edges
   (docs/stand-ins.md); a real install lists its own identity provider.
3. **Create the Secrets** the demos read ("Secrets and accounts you create"
   below), except the Poppy ones, which need the tenants' namespaces: those go
   in after step 5.
4. **`make tenant WS=ellens-assistant`**, then
   **`hack/personal-agent-keys.sh`**. The assistant's namespace must exist
   before its keys, and its Deployment cannot start without them. The script
   reads the kube context from `CONTEXT`, `KUBE_CONTEXT` or `kubeContext`.
5. **Dev images** (optional) are not built here. If you built your own into a
   registry, pass `IMAGE_REGISTRY` and `IMAGE_TAG` (both) to `make demos`
   (no other target takes them);
   otherwise the profiles' published pins are used. Nothing is published from
   this repository.
6. **`make demos`** installs every tenant: its Azure side, the federation of
   its identity (`identity.sh`), the chart, then, once the chart is applied,
   the removal of the old per-agent trust (`identity.sh --prune`). `make demos
   TENANTS=larkmere-mutual` does one.
7. **`make poppy`** makes the DNS records, the Key Vault key and the right
   to use it. It reads each Poppy tenant's identity, which `make demos` made,
   so it comes after it; the DNS records and the key are not needed for the
   helm install. It is safe to run again.
8. **`make storage`** (optional; needs the `azure.memory` block in `site.yaml`)
   creates the storage account if it does not exist (Entra ID only: shared key
   access and public blob access off) and grants you `Storage Blob Data
   Contributor` on it, which `make memory` needs to write documents. Run
   it once; give a new grant a few minutes before the next step.
9. **`make memory`** (optional; needs the `azure.memory` block in `site.yaml`,
   `make storage`, and `make demos` first, which installs the CronJob). For each tenant whose
   profile sets `memory.enabled`, it creates the private container
   `<tenant>-documents` in `azure.memory.storageAccount`, uploads
   `memory-documents/<tenant>/` (subfolders become blob folders; only files
   whose MD5 changed, and it deletes blobs with no file), grants the tenant identity `Storage Blob Data Reader`
   on that container, and starts a first run of the `memory-ingest` CronJob when
   it has never run. **A new grant needs a few minutes** to apply, so that
   first run is not started then: run `make memory` again. Edit a
   document and run it again to update memory; the CronJob also reads the
   container hourly. With no `azure.memory` block it does nothing.

## Secrets and accounts you create

The scripts make no Secret and no account on a vendor's side. These you bring,
by hand, before the step that needs them. None of the values go in a file in
this repository.

- **External Secrets mode only: the databases Job's admin Secret.** The
  `omnia-workspace` chart's databases Job reads the Postgres admin password from
  a Secret in the Omnia namespace (`omnia.namespace`), key `PGPASSWORD`. The
  default name is `omnia-db-admin`; `postgres.adminPassword.externalSecret.dbAdminSecret`
  names another. In plain Secret mode the Job reads the Secret you name in
  `postgres.adminPassword.secret` (also in `omnia.namespace`) instead, and
  nothing more is needed.
- **The Poppy sign-in** (only to turn the account tools on; milestone 2 in
  `demos/personal-agent/RUNBOOK.md`). One OpenID Connect application at your
  upstream sign-in provider per Company (its issuer is `poppy.upstream.issuer`,
  its client ID `poppy.companies.<tenant>.clientID`), with the callback
  `https://auth.<company>.<zone>/oauth/callback`. Then, in each Company's
  namespace (`larkmere-mutual`, `wrenmoor-energy`), after `make demos`:
  - `larkmere-gateway-upstream` / `wrenmoor-gateway-upstream` (or the name in
    `poppy.companies.<tenant>.clientSecretName`), key `clientSecret`: the
    application's client secret.
  - `larkmere-exchange-client` / `wrenmoor-exchange-client`, key `clientSecret`
    (at least 32 random bytes), labelled
    `omnia.altairalabs.ai/token-exchange-client-secret=true`.
- **The scope guardrail's key** (optional): the AI gateway's API key, stored in
  the secret store behind `guardrail.clusterSecretStore` under `guardrail.key`.
  An ExternalSecret in Larkmere's namespace reads it. No `guardrail` block, no
  guardrail.
- **The personal assistant's keys:** `hack/personal-agent-keys.sh` makes them
  (`personal-agent-identity`, `personal-agent-token-key`) in `ellens-assistant`
  once its namespace exists.

`make builder` adds the Arena builder to Halvern Partners. `make lint
SITE=deploy/azure/testdata/site-full.yaml` renders every tenant against a
fixture site file, with no cluster.

## Day two

- **A new agent needs nothing.** Every agent, including one made at run time
  (Try it, a Dreaming replay, a deploy through the API), runs on the Workspace
  cloud identity `models`, whose one subject `identity.sh` federated. The
  per-agent and per-workload credentials of an older install go only after
  the chart has moved the workloads off them (`identity.sh --prune`); before
  that, `identity.sh` deletes just enough of them to fit an identity's 20,
  never the cloud identity the Workspace uses at the time.
- **Upgrading an install from before workspace isolation.** Add
  `postgres.cidr` (the Postgres server's subnet) to `deploy/site.yaml`.
  Every workspace is network-isolated by default, and this is the one private
  range it may send to; without it `make demos` stops, naming the field,
  before it writes anything.
- **Upgrading an install from before the `models` roles.** The embedding
  Provider's name changes (`azure-foundry-embedding` → `embedding`), and
  memory-api records its model as `<Provider name>/<model>`. After
  `make demos`, a memory-api with a store refuses to start with
  `memory_meta does not match configuration`. For each such tenant, run
  `hack/rename-embedding-provider.sh <kube-context> <tenant>`. It runs Omnia's
  documented model change: recall stays online while the store re-embeds,
  paced by the embedding deployment's rate limit (about 200 vectors a
  minute). Rerunning it resumes a change already under way, and on a tenant
  whose store is already on `embedding` it says so and changes nothing. It
  forwards a free local port to memory-api for each run, so tenants can run
  in parallel; `PORT=<n>` picks the port instead. Don't run `make demos` on
  a tenant while its move runs: the chart puts back `providerRef: embedding`
  without `nextProviderRef`, and memory-api refuses to start until the
  script is rerun. To stop a move that has not swapped yet, run it with
  `--cancel` first (`hack/rename-embedding-provider.sh --cancel
  <kube-context> <tenant>`): it calls memory-api's cancel route, puts the
  Workspace back as the chart has it and deletes the temporary Provider.
  memory-api then refuses to start again until the move is rerun.
- **`make tenant-remove WS=<tenant>`** uninstalls the workspace release.
  The tenant namespace goes with it, and everything in it (its Secrets
  included); its databases, the content on the NFS share and its identity
  stay.
- **`DRY_RUN=1`** before any target prints each write as `DRY_RUN: <command>`
  and runs none; reads still run.
- Every step checks before it writes, so running again changes nothing.

## What has been run

Each demo's runbook beats are driven through the real Console by `make smoke`
after a deploy. A demo is `verified` only with a run behind it, in the form
`verified (make smoke, <date>, 0.0.0-dev.<sha>)`; until then it is
`unverified`. The rest have no smoke spec yet.

| Demo | Azure |
| --- | --- |
| pii-chat (Larkmere) | unverified |
| claims-triage (Larkmere) | verified (make smoke, 2026-12-04, 0.0.0-dev.14bf9e8c7017) |
| card-line (Larkmere) | unverified |
| wren (Wrenmoor) | unverified |
| analyst-workbench (Wrenmoor) | verified (make smoke, 2026-12-04, 0.0.0-dev.14bf9e8c7017) |
| field-service (Wrenmoor) | verified (make smoke, 2026-12-04, 0.0.0-dev.14bf9e8c7017) |
| mortgage-underwriting | verified (make smoke, 2026-12-04, 0.0.0-dev.14bf9e8c7017) |
| data-analyst | unverified |
| incident-agent | verified (make smoke, 2026-12-04, 0.0.0-dev.14bf9e8c7017) |
| research (Halvern Research) | unverified |
| build-loop (Halvern Partners) | unverified |
| personal-agent (Ellen's assistant, Poppy) | unverified |
