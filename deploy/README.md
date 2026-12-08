# deploy/

The scripts behind `make tenant`, `make demos` and the rest of the Makefile's
install targets.

## Layout

| Path | What it is |
| --- | --- |
| `site.yaml` | Your install (gitignored): copy `deploy/<cloud>/site.example.yaml`. |
| `lib/` | The same on every cloud: `lib.sh` (site file, `run`/`DRY_RUN`, kubectl and helm pinned to `kubeContext`), `demos.sh`, `builder.sh`, `site-values.sh`, `omnia-values.sh`, `hosts.sh`. Nothing in them names a cloud. |
| `<cloud>/` | One cloud: its steps (`tenant.sh`, `poppy.sh`, `memory.sh`, ...), its `hooks.sh`, its `site.example.yaml` and its README. Only `azure/` exists so far. |
| `scripttest/` | The Go harness the tests run the scripts with, against fake `az`, `kubectl` and `helm`. |

## The site file

`deploy/site.yaml` (or `SITE=<path>`) has two top-level fields every script
reads, `cloud:` (`azure`, `aws`, `gcp`, `other`) and `kubeContext:`, the fields
every cloud shares (`dns`, `gateway`, `ownerGroups`, `models`, `poppy`, ...),
and one block for the cloud's own fields (`azure:`). A missing required field
stops a script with `site.yaml: <field> is required` before anything changes.

## The hook contract

The scripts in `lib/` ask the site's cloud what only it knows through
`deploy/<cloud>/hooks.sh`, which `lib.sh`'s `source_cloud_hooks` sources. A
cloud without one fails with `cloud <x> has no deploy/<x>/hooks.sh`, and so do
`make demos`, `make builder`, `make omnia-values` and `make lint`.

| Hook | Prints | Called by |
| --- | --- | --- |
| `cloud_tenant_values <tenant>` | YAML: the tenant's identity values for the demo chart (`workspace.cloudIdentity.<cloud>.*`, `workspace.privacyIdentity.*`, `memory.serviceAccountAnnotations`/`podLabels`) | `demos.sh`, after the tenant step |
| `cloud_kms_values <tenant>` | YAML: `poppy.account.encryption.*`, where the Poppy account tools' key is | `site-values.sh`, for the Poppy Companies |
| `cloud_memory_values <tenant>` | YAML: `memory.*`, where the tenant's documents are, or `memory.enabled: false` | `site-values.sh`, for a tenant whose profile turns memory on |
| `cloud_before_chart <tenant>` | nothing: makes the trust the chart's workloads need | `demos.sh`, `builder.sh`, before the chart |
| `cloud_after_chart <tenant>` | nothing: removes the trust the chart left unused | `demos.sh`, only after the chart is applied |

`demos.sh` runs, per tenant: `deploy/<cloud>/tenant.sh` →
`cloud_tenant_values` → `cloud_before_chart` → `helm upgrade --install --wait`
→ `cloud_after_chart`. A failure anywhere stops it; a failed install never
reaches `cloud_after_chart`, so the old trust stays. `builder.sh` calls
`cloud_before_chart` after its chart and never `cloud_after_chart`.

A YAML hook prints only YAML on stdout. A hook that fails says why on stderr
and returns non-zero.

## Adding a cloud

1. `deploy/<cloud>/hooks.sh`: the five hooks above (`deploy/azure/hooks.sh` is
   the worked example).
2. `deploy/<cloud>/tenant.sh`: the tenant's cloud side, then the
   `omnia-workspace` chart. The other steps (`poppy`, `memory`, `storage`)
   are optional: `make <step>` on a cloud without the script says
   it is not available there.
3. `deploy/<cloud>/site.example.yaml`, with `cloud: <cloud>` and the cloud's
   block, and a README.
4. Tests beside the scripts (`go test ./deploy/...`), with `scripttest`.
5. Make `make lint` and the golden test cloud-neutral. They still pass
   Azure-keyed identity values (`workspace.cloudIdentity.azure.*`, the
   `azure.workload.identity/*` annotations and labels) and render with the
   Azure fixture `deploy/azure/testdata/site-full.yaml`, which suits one cloud
   only. When a second cloud lands, take those values from the cloud's own
   `cloud_tenant_values` hook and give it a fixture and golden renders of its
   own.

Dev images are not built here (nothing is published from this repository):
`make demos IMAGE_REGISTRY=<registry> IMAGE_TAG=<tag>` runs every image from a
registry you built into, on every cloud, and no other target takes them.
