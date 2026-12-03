# Install the demo tenants into an Omnia install.
#
# One Workspace per company in the fictional cast, each an omnia-demo release
# in its own namespace. The values common to every tenant, and one file per
# tenant, live in profiles/. Your install is described by deploy/site.yaml
# (copy deploy/<cloud>/site.example.yaml): its top-level `cloud:` names the
# cloud, and `kubeContext:` the cluster every kubectl and helm here uses.
#
# A cloud step (tenant, poppy, memory, storage, ...) runs
# deploy/<cloud>/<step>.sh for the site's cloud; a cloud with no such script
# fails with "<step> is not available on cloud <cloud>". demos, builder,
# omnia-values and lint run the same scripts on every cloud (deploy/lib),
# which ask the cloud's deploy/<cloud>/hooks.sh what only it knows
# (deploy/README.md); a cloud without hooks.sh fails naming it. Everything else
# here (canary, research, smoke) is the same on every cloud.
#
#   make tenant WS=<tenant>             a tenant's cloud side, then its workspace chart
#   make demos                          every tenant
#   make demos TENANTS=wrenmoor-energy  one tenant
#   make builder                        the Arena builder, for Halvern Partners
#   make images                         build every image into the dev registry
#
# `make images` builds each demo image into your registry (site.yaml azure.images.*)
# with `az acr build`, tagged dev-<commit>, and records the registry and tag in
# .images.env. While that file exists, `make demos` runs
# every image from that build instead of the profile's pins; delete it to
# go back. Nothing is published from this repository.
#
# Requires deploy/site.yaml, mikefarah yq v4, and your cloud's CLI and
# kubectl/helm access to your cluster. SITE points at another site file
# (make lint SITE=...).

SHELL := bash

# ellens-assistant is not a company: it is the person's side of the Poppy demo
# (profiles/ellens-assistant.yaml). Its first install needs, in order:
# `make tenant WS=ellens-assistant` (the namespace),
# `CONTEXT=$(KUBE_CONTEXT) hack/personal-agent-keys.sh` (its keys) and
# `make images` (no personal-agent image is pinned yet); without the keys or
# the image, `make demos` waits out its 10m timeout.
# ellens-assistant before halvern-partners: the catalogue's nginx (in halvern-partners) resolves assistant-page.ellens-assistant at start and crashes if that Service doesn't exist yet.
TENANTS          ?= larkmere-mutual wrenmoor-energy ellens-assistant halvern-partners halvern-research
# Your install's description: its cloud and kubectl/helm context.
SITE             ?= deploy/site.yaml
export SITE
CHART            ?= charts/omnia-demo
BUILDER_TENANT   ?= halvern-partners
BUILDER_PROVIDER ?= llm-mini

# Where deploy/azure/site.yaml was before the site file moved up a level.
OLD_SITE ?= deploy/azure/site.yaml
ifeq ($(wildcard $(SITE)),)
ifneq ($(wildcard $(OLD_SITE)),)
$(error $(SITE) not found: move $(OLD_SITE) to deploy/site.yaml, nest its cloud fields under azure:, and add top-level cloud: azure and kubeContext: (see deploy/azure/site.example.yaml))
endif
$(error no site file: copy deploy/<cloud>/site.example.yaml to deploy/site.yaml)
endif

# The cloud and the cluster come from the site file. The canary, research and
# build-loop targets name their cluster by hand: KUBE_CONTEXT is kubeContext.
CLOUD        := $(shell yq e '.cloud | select(. != null)' $(SITE) 2>/dev/null)
KUBE_CONTEXT := $(shell yq e '.kubeContext | select(. != null)' $(SITE) 2>/dev/null)
ifeq ($(CLOUD),)
$(error cloud not found in $(SITE): copy deploy/<cloud>/site.example.yaml to deploy/site.yaml and fill it in)
endif
ifeq ($(KUBE_CONTEXT),)
$(error kubeContext not found in $(SITE): copy deploy/<cloud>/site.example.yaml to deploy/site.yaml and fill it in)
endif
KUBECTL := kubectl --context $(KUBE_CONTEXT)
# The tenant profiles: the same on every cloud (they name model roles, not models).
PROFILE_DIR := profiles

# dispatch,<step>: the shell to run deploy/$(CLOUD)/<step>.sh, which first
# fails clearly when the site's cloud has no such script.
define need
test -f deploy/$(CLOUD)/$(1).sh || { echo "$(1) is not available on cloud $(CLOUD) (no deploy/$(CLOUD)/$(1).sh)" >&2; exit 1; }
endef
define dispatch
$(call need,$(1)); deploy/$(CLOUD)/$(1).sh
endef
# neutral,<script>: the shell to run deploy/lib/<script>.sh, the same on every
# cloud, which first fails clearly when the site's cloud has no hooks.sh.
define need_hooks
test -f deploy/$(CLOUD)/hooks.sh || { echo "cloud $(CLOUD) has no deploy/$(CLOUD)/hooks.sh" >&2; exit 1; }
endef
define neutral
$(call need_hooks); deploy/lib/$(1).sh
endef

# The last `make images` build, if any, is in .images.env (IMAGE_REGISTRY and
# IMAGE_TAG). `make demos` reads it when its recipe runs, not when make starts,
# so `make images demos` deploys the build it just made.
IMAGE_ENV := .images.env

# name,build context,Dockerfile — the images publish.yml builds, by repository.
IMAGES := \
  omnia-demo-memory-ingestion,memory-ingestion,memory-ingestion/Dockerfile \
  omnia-demo-memory-seeder,.,services/memory-seeder/Dockerfile \
  omnia-demo-mortgage-underwriting,.,services/mortgage-underwriting/Dockerfile \
  omnia-demo-personal-agent,.,services/personal-agent/Dockerfile \
  omnia-demo-sharepoint-adapter,.,services/sharepoint-adapter/Dockerfile \
  omnia-demo-sites,.,services/demo-sites/Dockerfile \
  omnia-demo-analyst-sandbox,services/analyst-sandbox,services/analyst-sandbox/Dockerfile

.PHONY: demos builder lint images tenant tenant-remove poppy storage memory omnia-values

# A tenant's cloud side on your own Omnia install, described by
# deploy/site.yaml. DRY_RUN=1 prints every write.
#
#   make tenant WS=<tenant>          identity, model access, workspace chart
#   make tenant-remove WS=<tenant>   uninstall it; databases, content and identity stay
WS ?=

tenant:
	@test -n "$(WS)" || { echo "usage: make tenant WS=<tenant>" >&2; exit 1; }
	@$(call dispatch,tenant) $(WS)

tenant-remove:
	@test -n "$(WS)" || { echo "usage: make tenant-remove WS=<tenant>" >&2; exit 1; }
	@$(call dispatch,tenant) --remove $(WS)

# The Poppy demo's cloud side: DNS records for its hosts, the Key Vault key the
# account tools seal tokens with, and Key Vault Crypto User on it for each
# tenant whose profile uses it. Prints the vault URL for the profiles.
poppy:
	@$(call dispatch,poppy)

# The storage account for institutional memory (created when missing: Entra ID
# only, no public access) and Storage Blob Data Contributor on it for you, so
# that `make memory` can write. Run once, before `make memory`. If you cannot
# assign roles there, it prints the grants for someone who can.
storage:
	@$(call dispatch,storage)

# Institutional memory's cloud side: a private Blob container per memory tenant,
# its documents from memory-documents/<tenant>/ (only changed files upload; files
# removed here are deleted there), and Storage Blob Data Reader on the container
# for the tenant's identity. A no-op without a `memory` block in site.yaml. Run
# it before or after `make demos`; the CronJob it triggers comes from demos.
memory:
	@$(call dispatch,memory)

# The Omnia Helm values the demo needs on your install (trusted issuers, default
# exposure), from deploy/site.yaml into out/omnia-values.yaml. Prints the
# hosts your install's certificate must cover.
omnia-values:
	@$(call neutral,omnia-values)

# Per tenant: deploy/lib/demos.sh makes its cloud side (deploy/<cloud>/tenant.sh),
# the trust its workloads need, and installs the chart with the profile,
# site-values.sh's overlay and the cloud's tenant values.
demos:
	@set -euo pipefail; \
	$(call need_hooks); \
	for t in $(TENANTS); do \
	  CHART=$(CHART) PROFILE_DIR=$(PROFILE_DIR) IMAGE_ENV=$(IMAGE_ENV) deploy/lib/demos.sh "$$t"; \
	done; \
	echo "==> Demo tenants installed: $(TENANTS)"

images:
	@IMAGE_ENV=$(IMAGE_ENV) $(call dispatch,images) $(IMAGES)

# The eval-gated canary on Larkmere Mutual's member assistant (agent pii-chat,
# values piiChat.canary).
#
#   make canary VERSION=2.0   a good candidate: promotes
#   make canary VERSION=2.1   a regression (promises refunds): the judge fails it and it rolls back
#   make canary-status        where the rollout is
#   make canary-reset         back to 1.0.0, callers stopped
#
# The rollout runs on the namespace's ambient waypoint (mesh routing), so each
# step's weight is exact and each conversation, one WebSocket, stays on the
# version it opened on. At every weight an analysis step reads the candidate's
# average judge score (RolloutAnalysis card-support-gate), and a failed
# gate rolls back on its own. The rollout names the namespace's waypoint
# (mesh.waypoint, CANARY_WAYPOINT), so the controller labels the Service to use
# it, as Omnia's rollout docs intend; `make tenant` makes the
# waypoint and labels the namespace the same way. (Omnia #3952, which emptied
# the Service when this was set, is fixed in #3995.)
# Not in the chart: a promotion rewrites
# spec.promptPackRef, and a chart-owned rollout would restart on the next
# upgrade.
CANARY_NS    ?= larkmere-mutual
CANARY_AGENT ?= pii-chat
CANARY_WAYPOINT ?= waypoint
VERSION      ?= 2.0

.PHONY: canary canary-status canary-reset
canary:
	@set -euo pipefail; \
	slug=$$(tr . - <<< "$(VERSION)"); \
	$(KUBECTL) -n $(CANARY_NS) get promptpack "pii-chat-pack-v$$slug" -o name >/dev/null; \
	: "One gate for every version and run: it counts only this agent's candidate"; \
	: "results since the rollout started (Omnia #3997)."; \
	analysis="rolloutanalysis/card-support-gate"; \
	evaldef=$$($(KUBECTL) -n $(CANARY_NS) get $$analysis -o jsonpath='{.spec.metrics[0].provider.arenaEval.evalDef}'); \
	gate="{\"analysis\":{\"templateName\":\"card-support-gate\"}}"; \
	: "The candidate is the same pack (packName pii-chat-pack) at the new version."; \
	patch=$$(jq -n -c --arg ver "$(VERSION).0" --arg wp "$(CANARY_WAYPOINT)" --argjson gate "$$gate" '{spec: {rollout: { \
	  candidate: {promptPackRef: {name: "pii-chat-pack", version: $$ver}}, \
	  steps: [{setWeight: 20}, $$gate, {setWeight: 50}, $$gate, {setWeight: 100}, $$gate], \
	  rollback: {mode: "automatic"}, \
	  trafficRouting: {mode: "mesh", mesh: {waypoint: $$wp}}}}}'); \
	echo "==> Rolling out member assistant $(VERSION).0 to $(CANARY_AGENT): 20%, 50%, 100%, gated by the judge ($$evaldef)"; \
	$(KUBECTL) -n $(CANARY_NS) patch agentruntime $(CANARY_AGENT) --type merge -p "$$patch" >/dev/null; \
	$(KUBECTL) -n $(CANARY_NS) scale deploy card-callers --replicas=1 >/dev/null; \
	echo "==> Callers started. Watch: make canary-status, or the agent's rollout in the dashboard"

canary-status:
	@$(KUBECTL) -n $(CANARY_NS) get agentruntime $(CANARY_AGENT) -o json | jq '{ \
	  promptPack: .spec.promptPackRef, \
	  candidate: .spec.rollout.candidate.promptPackRef, \
	  rollout: .status.rollout, \
	  condition: (.status.conditions[]? | select(.type == "RolloutActive") | {status, reason, message})}'

canary-reset:
	@set -euo pipefail; \
	$(KUBECTL) -n $(CANARY_NS) scale deploy card-callers --replicas=0 >/dev/null; \
	: "End a live rollout the documented way: a candidate equal to the spec is a"; \
	: "rollback, and the controller returns its routing to stable and removes the"; \
	: "canary. Dropping spec.rollout instead leaves the operator-owned"; \
	: "VirtualService sending the last weight to a canary with no pods (503s)."; \
	if [[ -n "$$($(KUBECTL) -n $(CANARY_NS) get agentruntime $(CANARY_AGENT) -o jsonpath='{.spec.rollout.candidate}')" ]]; then \
	  ref=$$($(KUBECTL) -n $(CANARY_NS) get agentruntime $(CANARY_AGENT) -o jsonpath='{.spec.promptPackRef}'); \
	  $(KUBECTL) -n $(CANARY_NS) patch agentruntime $(CANARY_AGENT) --type merge \
	    -p "{\"spec\":{\"rollout\":{\"candidate\":{\"promptPackRef\":$$ref}}}}" >/dev/null; \
	  until ! $(KUBECTL) -n $(CANARY_NS) get deploy $(CANARY_AGENT)-canary >/dev/null 2>&1; do sleep 5; done; \
	fi; \
	$(KUBECTL) -n $(CANARY_NS) patch agentruntime $(CANARY_AGENT) --type merge \
	  -p '{"spec":{"rollout":null,"promptPackRef":{"name":"pii-chat-pack","version":"1.0.0"}}}' >/dev/null; \
	: "Wait for the stable Deployment to settle: a canary started while it is still"; \
	: "rolling (2.0.0 back to 1.0.0) raced it."; \
	sleep 3; \
	$(KUBECTL) -n $(CANARY_NS) rollout status deploy/$(CANARY_AGENT) --timeout=300s >/dev/null; \
	echo "==> $(CANARY_AGENT) back on 1.0.0, no rollout, callers stopped"

# Halvern's research run on a budget (demo 10): the ScheduledFunction
# research-run fires the function every 30s until the workspace's daily budget
# refuses it. Explicitly suspended at rest, so the budget isn't spent early.
RESEARCH_NS ?= halvern-research

.PHONY: research-start research-stop
research-start:
	@$(KUBECTL) -n $(RESEARCH_NS) patch scheduledfunction research-run --type merge -p '{"spec":{"suspend":false}}' >/dev/null; \
	echo "==> research-run firing every 30s; watch Costs (Halvern Partners Research). Stop: make research-stop"

research-stop:
	@$(KUBECTL) -n $(RESEARCH_NS) patch scheduledfunction research-run --type merge -p '{"spec":{"suspend":true}}' >/dev/null; \
	echo "==> research-run suspended"

# Build, test and ship an agent (demo 12): put Halvern back as it was before a
# take. Deletes the take's project (hosted, id contract-triage-<8 chars>, so
# not the contract-triage-dryrun or -seed fallbacks), everything Omnia made
# for it (dev agent, deployed packs, all labelled with the project id), and the
# deployed agent contract-triage. The same as Delete Project and deleting the
# agent in the dashboard. There is no cloud trust to prune: agents run on the
# Workspace cloud identity, federated once per tenant, not per agent.
BUILD_LOOP_NS    ?= halvern-partners
BUILD_LOOP_AGENT ?= contract-triage

.PHONY: build-loop-reset
build-loop-reset:
	@set -euo pipefail; \
	ids=$$($(KUBECTL) -n $(BUILD_LOOP_NS) get arenaprojects -o name | sed 's|.*/||' | grep -E '^$(BUILD_LOOP_AGENT)-[a-z0-9]{8}$$' || true); \
	for id in $$ids; do \
	  echo "==> deleting project $$id and what Omnia made for it"; \
	  $(KUBECTL) -n $(BUILD_LOOP_NS) delete agentruntime,promptpacksource,promptpack -l "omnia.altairalabs.ai/arena-project=$$id" --ignore-not-found >/dev/null; \
	  $(KUBECTL) -n $(BUILD_LOOP_NS) delete arenaproject "$$id" --ignore-not-found >/dev/null; \
	done; \
	if $(KUBECTL) -n $(BUILD_LOOP_NS) get agentruntime $(BUILD_LOOP_AGENT) >/dev/null 2>&1; then \
	  echo "==> deleting agent $(BUILD_LOOP_AGENT)"; \
	  $(KUBECTL) -n $(BUILD_LOOP_NS) delete agentruntime $(BUILD_LOOP_AGENT) >/dev/null; \
	fi; \
	echo "==> $(BUILD_LOOP_NS) ready for a take"

# The Arena builder (chart and version from site.yaml builder.*), then the
# trust it needs (the cloud's cloud_before_chart).
builder:
	@$(call neutral,builder) $(BUILDER_TENANT) $(BUILDER_PROVIDER)

# The live smoke test (smoke/): each demo's runbook beats, driven through the
# real dashboard Console in a browser and checked on what a person would see,
# plus the policy and stub logs that prove the mechanism. Run it after every
# deploy; a kit pass says the agent behaves, this says the demo works.
#
#   make smoke-login                      sign in once (you, in a real browser)
#   make smoke                            every demo with a smoke test
#   make smoke SMOKE_ARGS=incident-agent  just one
DASHBOARD_HOST ?= $(or $(shell yq e '.dashboardHost | select(. != null)' $(SITE) 2>/dev/null),$(error dashboardHost not found in $(SITE)))
SMOKE_ARGS     ?=
.PHONY: smoke smoke-login smoke-deps arena-incident

smoke-deps:
	@test -d smoke/node_modules || npm --prefix smoke ci

smoke-login: smoke-deps
	@cd smoke && SMOKE_BASE_URL=https://$(DASHBOARD_HOST) node login.mjs

smoke: smoke-deps
	@cd smoke && SMOKE_BASE_URL=https://$(DASHBOARD_HOST) KUBE_CONTEXT=$(KUBE_CONTEXT) npx playwright test $(SMOKE_ARGS)

# The incident agent's kit against the real ops stub, a fresh stub per run.
# REPEAT runs each scenario that many times; any failure fails. Needs
# OPENAI_API_KEY.
REPEAT ?= 1
arena-incident:
	@hack/arena-with-ops-stub.sh demos/incident-agent/arena/config.test.arena.yaml --repeat $(REPEAT)

# Every tenant must render with the profile and the site's values, so lint needs a
# site file: make lint SITE=deploy/azure/testdata/site-full.yaml
LINT_VALUES := out/lint-site-values.yaml
lint:
	@helm lint $(CHART)
	@set -euo pipefail; mkdir -p out; \
	for t in $(TENANTS); do \
	  $(call neutral,site-values) "$$t" > "$(LINT_VALUES)"; \
	  helm template "$$t" $(CHART) -f $(PROFILE_DIR)/common.yaml -f "$(PROFILE_DIR)/$$t.yaml" -f "$(LINT_VALUES)" --set namespace="$$t" \
	    --set-string "workspace.cloudIdentity.azure.tenantID=lint" \
	    --set-string "workspace.cloudIdentity.azure.clientID=lint" \
	    --set-string "workspace.privacyIdentity.serviceAccountAnnotations.azure\.workload\.identity/client-id=lint" \
	    --set-string "workspace.privacyIdentity.serviceAccountAnnotations.azure\.workload\.identity/tenant-id=lint" \
	    --set-string "workspace.privacyIdentity.podLabels.azure\.workload\.identity/use=true" \
	    --set-string "memory.serviceAccountAnnotations.azure\.workload\.identity/client-id=lint" \
	    --set-string "memory.serviceAccountAnnotations.azure\.workload\.identity/tenant-id=lint" \
	    --set-string "memory.podLabels.azure\.workload\.identity/use=true" >/dev/null; \
	  echo "$$t renders"; \
	done
