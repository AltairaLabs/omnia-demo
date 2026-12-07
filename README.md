# Omnia demos

Public demo content and deployable examples for [Omnia](https://github.com/AltairaLabs/Omnia).

This repository contains synthetic data, PromptKit/Arena content, and optional
Helm add-ons. Omnia itself remains in the platform repository. Each add-on
documents its prerequisites and can be enabled or disabled through values.

## Examples

- [`demos/`](demos/) — PromptArena sources (kits, pack patches, canary evals)
  and runbooks for the demo cast's agents: Larkmere Mutual (mortgage
  underwriting, claims triage, card support) and Wrenmoor Energy (on-call
  incident agent, grid data analyst, field-service copilot, and an on-site
  grid-operations agent that dials home to Omnia from a network that accepts
  no inbound connections).
- [`services/`](services/) — the synthetic back-end services and stand-ins
  those agents call: the demo sites, the demo identity provider, the claims,
  account and case stubs, the Personal Agent, the SharePoint adapter and the
  memory seeder.
- [`docs/testing-agents.md`](docs/testing-agents.md) — the PromptArena kits
  that measure every demo agent, and turning a bad live session into a scenario.
- [`memory-ingestion/`](memory-ingestion/) — a public Azure Blob source
  connector that sends documents to Omnia institutional memory.
- [`memory-documents/`](memory-documents/) — each company's synthetic documents,
  one directory per tenant. `make memory` seeds them into that tenant's
  private Blob container.
- [`charts/omnia-demo/`](charts/omnia-demo/) — the Helm add-on that deploys the
  demos, one release per tenant, with the memory ingestion example (a CronJob
  that reads the tenant's Blob container).

- [`profiles/`](profiles/) — values for the demo tenants (one Workspace per
  company in the cast). They are the same on every cloud: they name model
  roles, and your site file says which models fill them.
- [`deploy/`](deploy/) — the install scripts: cloud-neutral ones in
  `deploy/lib`, one directory per cloud (only [`azure/`](deploy/azure/) so
  far). See [`deploy/README.md`](deploy/README.md).

## Installing the demo tenants

The demos deploy onto an Omnia you already run. Describe your install in
`deploy/site.yaml` (copy your cloud's `deploy/<cloud>/site.example.yaml`, for
example [`deploy/azure/site.example.yaml`](deploy/azure/site.example.yaml)): its
`cloud:` and `kubeContext:`, the models for each role, and the cloud's own
block. Then:

```bash
make omnia-values                 # values to add to your Omnia install, and its TLS hosts
make tenant WS=ellens-assistant   # the assistant's namespace ...
hack/personal-agent-keys.sh             # ... then its keys
make demos                        # every tenant (larkmere-mutual, wrenmoor-energy, ellens-assistant, halvern-partners, halvern-research)
make demos TENANTS=larkmere-mutual
make poppy                  # DNS records and the Key Vault key (after demos: it reads the tenants' identities)
make memory                 # the company documents (optional; needs a memory block)
make builder                      # the Arena builder, in Halvern Partners
```

For each tenant, `make demos`:
1. makes the workspace's cloud side (`make tenant WS=<tenant>`): its
   namespace, databases, one Provider per model role, content volume and
   cloud identity;
2. federates that identity's one subject for the workspace's cloud identity
   `models`, once;
3. installs `charts/omnia-demo` with `profiles/common.yaml`, the tenant's file
   and your site's values; the Workspace declares `models` as the default
   identity of every agent and platform workload;
4. once the install succeeds, removes the per-agent credentials of an older
   install.

Dev images are not built here. If you built your own,
`make demos IMAGE_REGISTRY=<registry> IMAGE_TAG=<tag>` runs them.

The order of a first install, the Azure resources and rights it needs, and the
day-two operations are in [`deploy/azure/README.md`](deploy/azure/README.md).
The demos were first run on the maintainers' own deployment; nothing in this
repository is specific to it.

More public-safe examples will be added as independent packages. Enterprise
examples may require an Omnia Enterprise installation; they will not copy
private Omnia platform code into this repository.

## Safety and scope

All examples use fictional names, synthetic documents, and development-only
defaults. Supply real credentials through Kubernetes Secrets or environment
variables; never commit them. See [CONTRIBUTING.md](CONTRIBUTING.md) for the
public-content rules and review requirements.

## License

Unless a file states otherwise, the original content in this repository is
Apache-2.0. Third-party assets retain their respective licenses.
