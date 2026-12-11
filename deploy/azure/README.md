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
Vault URL, `identity.sh` around the chart) comes from
`deploy/azure/hooks.sh` (the contract is in [deploy/README.md](../README.md)).

## What it needs

Your install, ready before the first command:

| Need | Used for | `site.yaml` |
| --- | --- | --- |
| Omnia on AKS, with the OIDC issuer and workload identity on | each agent, arena worker, eval worker and memory-api runs as the tenant's managed identity through the Workspace cloud identity `models` (one federated subject, `omnia-identity-models`); privacy-api keeps native workload identity | `kubeContext`, `azure.aks.*`, `omnia.*` |
| A Postgres Flexible Server | each tenant gets sessions, memory and consent databases | `postgres.*` |
| An Azure AI Foundry account (and optionally a speech account) | the tenant identity is granted `Cognitive Services OpenAI User` on it; each role in `models` (deployment names) becomes a Provider | `azure.foundry.*` (endpoint, account ID), `azure.voice.*`, and the top-level `models` roles (`main`, `long`, `mini`, `embedding`, `realtime`, `stt`, `tts`; each names a deployment, and becomes the Provider `llm-main`, `llm-long`, `llm-mini`, `embedding`, `voice-realtime`, `voice-stt`, `voice-tts`) |
| An Azure DNS zone | A records for the Poppy hosts (`larkmere.<zone>`, `auth.larkmere.<zone>`, `assistant.<zone>`, ...) | `dns.*`, `azure.dns.*`, `dashboardHost` |
| A Gateway and a TLS source (cert-manager or another) | the hosts above are served from it; its certificate must cover them | `gateway.*` |
| A Key Vault | the key `omnia-connections`, which Poppy account tools seal tokens with | `azure.keyVault.*` |
| External Secrets, if the Postgres password lives in a vault | otherwise a plain Secret holds it. With External Secrets, the databases Job still reads a Secret `omnia-db-admin` (key `PGPASSWORD`) in the Omnia namespace, which you create (see below) | `postgres.adminPassword` |
| A ClusterSecretStore holding an AI gateway key (optional) | the scope guardrail on Larkmere's member assistant. Without it the guardrail is off | `guardrail.*` |
| NFS storage account (optional) | a shared content volume per tenant | `contentVolume.nfs.*` |
| A registry with your own dev image build (optional) | `make demos IMAGE_REGISTRY=... IMAGE_TAG=...` runs the images from it | not built here |

On your machine: `az`, `kubectl`, `helm`, `jq` and mikefarah `yq` v4, signed in
to the subscription, with a kubeconfig context for the cluster
(`kubeContext`). Every `kubectl` and `helm` call names that context, and
every `az` call names its subscription, so nothing depends on what is current.

## The rights you need

The scripts act as you. Nothing is granted to anyone but the identities and
ServiceAccounts they name. A tenant's identity trusts at most two subjects in
its namespace: `omnia-identity-models` (the Workspace cloud identity, minted by
the operator for entitled workloads only) and `privacy-<tenant>` where the
tenant uses the Key Vault key. The memory ingest crawls an in-cluster intranet
and needs no cloud identity.

| Step | Azure calls | Right |
| --- | --- | --- |
| `tenant` | `az identity create` in `azure.identityResourceGroup`; `az role assignment create` of `Cognitive Services OpenAI User` on the Foundry (and speech) account | Managed Identity Contributor on the resource group; Role Based Access Control Administrator on the Foundry and speech accounts (conditioned to assign only `Cognitive Services OpenAI User` if you like) |
| `demos`, `builder` (`identity.sh`) | `az aks show` (reads the OIDC issuer); `az identity federated-credential list/create/delete` | Reader on the cluster; Managed Identity Contributor on the identity resource group |
| `poppy` | `az network dns record-set a show/add-record/delete` in the zone (its subscription is `azure.dns.subscription`); `az network public-ip show` if you name a public IP (in `azure.dns.gatewayPublicIP.subscription` if set); `az keyvault show`; `az rest --method put` of the Key Vault key `omnia-connections` through ARM; `az role assignment create` of `Key Vault Crypto User` on that key | DNS Zone Contributor on the zone; Reader on the vault, the public IP and the identity resource group (it reads each tenant identity's principal); Key Vault Contributor on the vault; Role Based Access Control Administrator on the key (conditioned to assign only `Key Vault Crypto User` if you like) |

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
   TENANTS=larkmere-mutual` does one. For a tenant whose profile sets
   `memory.enabled`, it also deploys the company's intranet and the
   `memory-ingest` CronJob that crawls it into memory hourly, and starts the
   first crawl at once (it prints the command to follow it; it does not wait
   for it): nothing else to run for memory (the `make storage` and
   `make memory` targets are gone).
7. **`make poppy`** makes the DNS records, the Key Vault key and the right
   to use it. It reads each Poppy tenant's identity, which `make demos` made,
   so it comes after it; the DNS records and the key are not needed for the
   helm install. It is safe to run again.

### Install brand

Optional. Set `installBrand: brands/halvern-cloud.yaml` in `site.yaml`, run
`make omnia-values`, then the install's `make install`. The brand is merged
into `out/omnia-values.yaml` (under `valuesRoot`) and white-labels the whole
install: it changes the sign-in page for everyone on it. Leave it unset for
Omnia's own look.

## Secrets and accounts you create

The scripts make no account on a vendor's side. These you bring before the
step that needs them. No value goes in a tracked file: the ones the scripts
read come from your gitignored `.env` (template: `.env.example`).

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
  `https://auth.<company>.<zone>/oauth/callback`. Then copy `.env.example`
  to `.env` (gitignored) and set each application's client secret there
  (`LARKMERE_MUTUAL_GATEWAY_CLIENT_SECRET`, `WRENMOOR_ENERGY_GATEWAY_CLIENT_SECRET`).
  `make demos` writes them to `larkmere-gateway-upstream` and
  `wrenmoor-gateway-upstream` (or the name in
  `poppy.companies.<tenant>.clientSecretName`), and makes the token-exchange
  client Secrets (`larkmere-exchange-client`, `wrenmoor-exchange-client`)
  itself, so a reinstall that recreates the namespaces brings them all back.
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
- **Upgrading an install from before the intranet.** Institutional memory used
  to be read from an Azure Blob container, set up by `make storage` and
  `make memory`; it is now crawled from the intranet `make demos` deploys, and
  the `azure.memory` block in `site.yaml` is no longer read (delete it). The
  next `make demos` removes the ingest's old federated credential
  (`memory-ingest`) with the rest of the legacy trust. The documents stored
  from the Blob source stay in memory until you forget that source, once per
  memory tenant (`larkmere-mutual`, `wrenmoor-energy`). The order is: forget
  `blob` first, as soon as `make demos` has applied the chart (the forget runs
  from the new `memory-ingest` CronJob, so the CronJob must be the new one);
  the intranet's pages are then stored under the source `intranet` by the
  crawl `make demos` starts for each memory tenant (the line it prints shows
  how to follow it), or by the next `make demos`. Forgetting is scoped to one
  source, so the forget never removes what the crawl stored, whichever Job
  finishes first. Do not leave the forget for later: until it runs, recall
  returns the Blob copies beside the intranet's. The forget makes a one-off Job
  from the `memory-ingest` CronJob with `FORGET_SOURCE=blob` added to its
  container env; it removes every document stored for the source `blob` and
  exits (it needs `yq` v4):

  ```bash
  kubectl --context <kube-context> -n <tenant> create job memory-forget-blob \
    --from=cronjob/memory-ingest --dry-run=client -o yaml \
    | yq '.spec.template.spec.containers[0].env += [{"name":"FORGET_SOURCE","value":"blob"}]' \
    | kubectl --context <kube-context> -n <tenant> apply -f -
  kubectl --context <kube-context> -n <tenant> wait --for=condition=complete job/memory-forget-blob --timeout=5m
  kubectl --context <kube-context> -n <tenant> logs job/memory-forget-blob
  kubectl --context <kube-context> -n <tenant> delete job memory-forget-blob
  ```

  The scripts never delete the storage account: delete it by hand if you no
  longer want it.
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
| claims-triage (Larkmere) | verified (make smoke, 2026-12-07, 0.0.0-dev.56d16ece7f79) |
| claims-triage flood guidance, published to the intranet (Larkmere) | verified (make smoke, 5 of 5, 2026-12-07, 0.0.0-dev.56d16ece7f79) |
| card-line (Larkmere) | unverified |
| wren (Wrenmoor) | unverified |
| analyst-workbench (Wrenmoor) | verified (make smoke, 2026-12-04, 0.0.0-dev.14bf9e8c7017); failed 2026-12-07: the SandboxClass's NetworkPolicy probe is inconclusive (`NetworkPolicyEnforced=False`), so no sandbox binds |
| field-service (Wrenmoor) | verified (make smoke, 2026-12-07, 0.0.0-dev.56d16ece7f79) |
| mortgage-underwriting | verified (make smoke, 2026-12-07, 0.0.0-dev.56d16ece7f79) |
| data-analyst | unverified |
| incident-agent | verified (make smoke, 2026-12-07, 0.0.0-dev.56d16ece7f79) |
| research (Halvern Research) | unverified |
| build-loop (Halvern Partners) | unverified |
| personal-agent (Ellen's assistant, Poppy) | unverified |
