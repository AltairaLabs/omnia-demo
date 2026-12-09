package azure

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

const workspaceChart = "../../charts/omnia-workspace"

// baseSets is the smallest values set that renders the chart in
// externalSecret mode with one model role, and the optional blocks (voice,
// content volume) off.
func baseSets(extra ...string) []string {
	s := []string{
		"name=larkmere-mutual",
		"postgres.host=pg.example.com",
		"postgres.adminLogin=pgadmin",
		"postgres.password.externalSecret.store=azure-kv",
		"azure.foundry.endpoint=https://foundry.example.com",
		"azure.foundry.region=eastus2",
		"models.main.model=gpt-4o",
	}
	return append(s, extra...)
}

// helmTemplate renders the workspace chart with the given --set values. It
// only renders: helm never talks to a cluster here.
func helmTemplate(t *testing.T, sets ...string) (string, error) {
	t.Helper()
	args := []string{"template", "workspace-larkmere-mutual", workspaceChart, "--namespace", "omnia"}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	b, err := exec.Command("helm", args...).CombinedOutput()
	return string(b), err
}

func mustTemplate(t *testing.T, sets ...string) string {
	t.Helper()
	out, err := helmTemplate(t, sets...)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	return out
}

var (
	kindRe = regexp.MustCompile(`(?m)^kind: (\S+)$`)
	nameRe = regexp.MustCompile(`(?m)^  name: (\S+)$`)
)

// docs maps "Kind/name" to each rendered document.
func docs(out string) map[string]string {
	m := map[string]string{}
	for _, d := range strings.Split(out, "\n---\n") {
		k := kindRe.FindStringSubmatch(d)
		n := nameRe.FindStringSubmatch(d)
		if k != nil && n != nil {
			m[k[1]+"/"+n[1]] = d
		}
	}
	return m
}

func countKind(out, kind string) int {
	n := 0
	for k := range docs(out) {
		if strings.HasPrefix(k, kind+"/") {
			n++
		}
	}
	return n
}

func TestWorkspaceChartNames(t *testing.T) {
	d := docs(mustTemplate(t, baseSets()...))
	for _, want := range []string{
		"Namespace/larkmere-mutual",
		"ConfigMap/omnia-workspace",
		"ExternalSecret/omnia-postgres",
		"ExternalSecret/omnia-postgres-memory",
		"ExternalSecret/omnia-postgres-privacy",
		"Job/workspace-larkmere-mutual-db",
	} {
		if _, ok := d[want]; !ok {
			t.Errorf("missing %s; have %v", want, keys(d))
		}
	}
	job := d["Job/workspace-larkmere-mutual-db"]
	for _, db := range []string{"omnia_sessions_larkmere_mutual", "omnia_memory_larkmere_mutual", "omnia_consent_larkmere_mutual"} {
		if !strings.Contains(job, db) {
			t.Errorf("db Job lacks %s", db)
		}
	}
	// The remote key defaults to the one the live deployment uses.
	if es := d["ExternalSecret/omnia-postgres"]; !strings.Contains(es, "key: omnia-postgres-admin-password") || !strings.Contains(es, "name: azure-kv") {
		t.Errorf("ExternalSecret store/key wrong:\n%s", es)
	}
}

func TestWorkspaceChartPasswordModes(t *testing.T) {
	ext := mustTemplate(t, baseSets()...)
	if n := countKind(ext, "ExternalSecret"); n != 3 {
		t.Errorf("externalSecret mode: want 3 ExternalSecrets, got %d", n)
	}
	if _, ok := docs(ext)["Job/workspace-larkmere-mutual-secrets"]; ok {
		t.Error("externalSecret mode must not render the secrets Job")
	}

	ref := mustTemplate(t,
		"name=larkmere-mutual", "postgres.host=pg.example.com", "postgres.adminLogin=pgadmin",
		"postgres.password.secretRef.name=omnia-db-admin", "postgres.password.secretRef.key=PGPASSWORD",
		"azure.foundry.endpoint=https://foundry.example.com", "azure.foundry.region=eastus2", "models.main.model=gpt-4o")
	if n := countKind(ref, "ExternalSecret"); n != 0 {
		t.Errorf("secretRef mode: want no ExternalSecret, got %d", n)
	}
	d := docs(ref)
	job, ok := d["Job/workspace-larkmere-mutual-secrets"]
	if !ok {
		t.Fatalf("secretRef mode: secrets Job missing; have %v", keys(d))
	}
	for _, want := range []string{
		"helm.sh/hook: post-install,post-upgrade",
		"omnia-postgres-memory", "omnia-postgres-privacy",
		"omnia_sessions_larkmere_mutual", "omnia_consent_larkmere_mutual",
		"POSTGRES_CONN", "omnia-db-admin",
	} {
		if !strings.Contains(job, want) {
			t.Errorf("secrets Job lacks %q:\n%s", want, job)
		}
	}
	if !strings.Contains(job, "namespace: omnia\n") || !strings.Contains(job, "secretKeyRef: { name: \"omnia-db-admin\", key: \"PGPASSWORD\" }") {
		t.Errorf("secrets Job should run in the release namespace with env secretKeyRef:\n%s", job)
	}
	if strings.Contains(job, "--from-literal") || strings.Contains(job, "jsonpath") || strings.Contains(job, "get secret") {
		t.Errorf("password must not travel in args or via kubectl get:\n%s", job)
	}
	if !strings.Contains(job, "jq -sRr @uri") || !strings.Contains(job, "${pw}@pg.example.com") {
		t.Errorf("password must be URL-encoded into POSTGRES_CONN:\n%s", job)
	}
	if !strings.Contains(job, "kubectl apply -f - <<EOF") {
		t.Errorf("Secrets should be applied from stdin:\n%s", job)
	}
	// Rights: a Role in the tenant namespace limited to Secrets; nothing
	// read in the release namespace.
	role := d["Role/workspace-larkmere-mutual-secrets"]
	if !strings.Contains(role, "namespace: larkmere-mutual") || !strings.Contains(role, "secrets") ||
		strings.Contains(role, "'*'") || strings.Contains(role, `"*"`) {
		t.Errorf("tenant Role wrong:\n%s", role)
	}
	if _, ok := d["Role/workspace-larkmere-mutual-read-admin"]; ok {
		t.Error("no Role in the release namespace is needed")
	}
	// The databases Job reads the same Secret and key as the tenant Secrets.
	if db := d["Job/workspace-larkmere-mutual-db"]; !strings.Contains(db, `name: omnia-db-admin, key: PGPASSWORD`) {
		t.Errorf("db Job should use secretRef:\n%s", db)
	}
	other := mustTemplate(t, "name=larkmere-mutual", "postgres.host=h", "postgres.adminLogin=a",
		"postgres.password.secretRef.name=pg-pass", "postgres.password.secretRef.key=pw.v1")
	if db := docs(other)["Job/workspace-larkmere-mutual-db"]; !strings.Contains(db, `name: pg-pass, key: pw.v1`) || strings.Contains(db, "omnia-db-admin") {
		t.Errorf("db Job must follow secretRef name/key:\n%s", db)
	}
	if db := docs(ext)["Job/workspace-larkmere-mutual-db"]; !strings.Contains(db, `name: omnia-db-admin, key: PGPASSWORD`) {
		t.Errorf("externalSecret mode keeps dbBootstrap.adminSecret:\n%s", db)
	}
	for _, bad := range []string{"a b", "x;rm", "k'y", "a/b"} {
		out, err := helmTemplate(t, "name=larkmere-mutual", "postgres.host=h", "postgres.adminLogin=a",
			"postgres.password.secretRef.name=n", "postgres.password.secretRef.key="+strings.ReplaceAll(bad, ";", "\\;"))
		if err == nil || !strings.Contains(out, "must be a Kubernetes Secret key") {
			t.Errorf("key %q should fail: %v\n%s", bad, err, out)
		}
	}

	both, err := helmTemplate(t, baseSets("postgres.password.secretRef.name=x", "postgres.password.secretRef.key=k")...)
	if err == nil || !strings.Contains(both, "exactly one") {
		t.Errorf("both forms should fail with 'exactly one': %v\n%s", err, both)
	}
	none, err := helmTemplate(t, "name=larkmere-mutual", "postgres.host=h", "postgres.adminLogin=a")
	if err == nil || !strings.Contains(none, "exactly one") {
		t.Errorf("neither form should fail with 'exactly one': %v\n%s", err, none)
	}
}

func TestWorkspaceChartOptional(t *testing.T) {
	base := mustTemplate(t, baseSets()...)
	for _, k := range []string{"PersistentVolume", "PersistentVolumeClaim"} {
		if countKind(base, k) != 0 {
			t.Errorf("no contentVolume still renders %s", k)
		}
	}
	if _, ok := docs(base)["Job/workspace-larkmere-mutual-subtree"]; ok {
		t.Error("no contentVolume still renders the subtree Job")
	}
	if strings.Contains(docs(base)["ConfigMap/omnia-workspace"], "storageClass") {
		t.Error("no contentVolume, no storageClass in the ConfigMap")
	}

	nfs := mustTemplate(t, baseSets("contentVolume.nfs.server=acct.file.core.windows.net", "contentVolume.nfs.path=/acct/content")...)
	d := docs(nfs)
	for _, want := range []string{"PersistentVolume/workspace-larkmere-mutual-content-nfs", "PersistentVolumeClaim/workspace-larkmere-mutual-content", "Job/workspace-larkmere-mutual-subtree"} {
		if _, ok := d[want]; !ok {
			t.Errorf("contentVolume.nfs: missing %s", want)
		}
	}
	pv := d["PersistentVolume/workspace-larkmere-mutual-content-nfs"]
	for _, want := range []string{`server: "acct.file.core.windows.net"`, `path: "/acct/content/larkmere-mutual/larkmere-mutual"`,
		"storageClassName: omnia-nfs-static", "storage: 100Gi"} {
		if !strings.Contains(pv, want) {
			t.Errorf("PV lacks %q:\n%s", want, pv)
		}
	}
	if !strings.Contains(d["Job/workspace-larkmere-mutual-subtree"], "chown 65532:65532") {
		t.Error("subtree Job must chown to 65532")
	}
	if !strings.Contains(d["Job/workspace-larkmere-mutual-subtree"], "claimName: omnia-workspace-content-nfs") {
		t.Error("subtree Job uses the default root claim")
	}
	noRoot := mustTemplate(t, baseSets("contentVolume.nfs.server=s", "contentVolume.nfs.path=/p", "contentVolume.nfs.rootClaim=")...)
	if _, ok := docs(noRoot)["Job/workspace-larkmere-mutual-subtree"]; ok {
		t.Error(`rootClaim "" still renders the subtree Job`)
	}
}

// The four text and embedding roles, as Providers on the Foundry account.
func textRoles(extra ...string) []string {
	return baseSets(append([]string{
		"models.long.model=gpt-4o",
		"models.mini.model=gpt-5.4-mini",
		"models.embedding.model=text-embedding-3-small",
	}, extra...)...)
}

// voiceRoles adds the voice account and the three voice roles.
func voiceRoles(extra ...string) []string {
	return textRoles(append([]string{
		"azure.voice.endpoint=https://voice.example.com",
		"azure.voice.region=swedencentral",
		"models.realtime.model=gpt-realtime",
		"models.stt.model=whisper",
		"models.tts.model=gpt-4o-mini-tts",
	}, extra...)...)
}

func TestWorkspaceChartProvidersFromRoles(t *testing.T) {
	d := docs(mustTemplate(t, textRoles()...))
	for name, model := range map[string]string{"llm-main": "gpt-4o", "llm-long": "gpt-4o", "llm-mini": "gpt-5.4-mini", "embedding": "text-embedding-3-small"} {
		p, ok := d["Provider/"+name]
		if !ok {
			t.Errorf("Provider %s missing; have %v", name, keys(d))
			continue
		}
		for _, want := range []string{"model: " + model, "type: azure", `endpoint: "https://foundry.example.com"`, `region: "eastus2"`, "type: workloadIdentity"} {
			if !strings.Contains(p, want) {
				t.Errorf("Provider %s lacks %q:\n%s", name, want, p)
			}
		}
	}
	if long := d["Provider/llm-long"]; !strings.Contains(long, "maxTokens: 16384") || !strings.Contains(long, "streamIdleTimeout: 120s") {
		t.Errorf("llm-long lacks its defaults:\n%s", long)
	}
	if main := d["Provider/llm-main"]; strings.Contains(main, "maxTokens") || !strings.Contains(main, "role: llm") ||
		!strings.Contains(main, "capabilities: [text, streaming, tools, json, vision]") {
		t.Errorf("llm-main wrong:\n%s", main)
	}
	if e := d["Provider/embedding"]; !strings.Contains(e, "role: embedding") || strings.Contains(e, "capabilities") {
		t.Errorf("embedding wrong:\n%s", e)
	}
	if n := countKind(mustTemplate(t, textRoles()...), "Provider"); n != 4 {
		t.Errorf("want 4 Providers, got %d", n)
	}
	cm := d["ConfigMap/omnia-workspace"]
	if !strings.Contains(cm, `providers: "llm-main,llm-long,llm-mini,embedding"`) {
		t.Errorf("ConfigMap providers wrong:\n%s", cm)
	}
	// A site's defaults are laid over the role's own.
	tuned := docs(mustTemplate(t, textRoles("models.long.defaults.maxTokens=8192")...))["Provider/llm-long"]
	if !strings.Contains(tuned, "maxTokens: 8192") || !strings.Contains(tuned, "streamIdleTimeout: 120s") {
		t.Errorf("site defaults not laid over the role's:\n%s", tuned)
	}
	// A role that is not one fails the render, naming it.
	out, err := helmTemplate(t, baseSets("models.large.model=x")...)
	if err == nil || !strings.Contains(out, "models.large is not a model role") {
		t.Errorf("unknown role should fail naming it: %v\n%s", err, out)
	}
}

func TestWorkspaceChartVoiceRolesUseVoiceAccount(t *testing.T) {
	d := docs(mustTemplate(t, voiceRoles()...))
	for name, want := range map[string][]string{
		"voice-realtime": {"role: llm", "model: gpt-realtime", "capabilities: [text, streaming, tools, audio, duplex]"},
		"voice-stt":      {"role: stt", "model: whisper"},
		"voice-tts":      {"role: tts", "model: gpt-4o-mini-tts"},
	} {
		p, ok := d["Provider/"+name]
		if !ok {
			t.Errorf("Provider %s missing; have %v", name, keys(d))
			continue
		}
		for _, w := range append(want, `endpoint: "https://voice.example.com"`, `region: "swedencentral"`, "type: azure") {
			if !strings.Contains(p, w) {
				t.Errorf("Provider %s lacks %q:\n%s", name, w, p)
			}
		}
	}
	// Without a realtime model there is no voice: stt and tts are not made.
	noRT := mustTemplate(t, textRoles("azure.voice.endpoint=https://voice.example.com", "azure.voice.region=swedencentral",
		"models.stt.model=whisper", "models.tts.model=gpt-4o-mini-tts")...)
	if strings.Contains(noRT, "voice-") {
		t.Errorf("voice Providers rendered without models.realtime:\n%s", noRT)
	}
	// A voice role needs the voice account.
	out, err := helmTemplate(t, textRoles("models.realtime.model=gpt-realtime")...)
	if err == nil || !strings.Contains(out, "azure.voice.endpoint is required for models.realtime") {
		t.Errorf("realtime without a voice account should fail naming it: %v\n%s", err, out)
	}
}

func TestWorkspaceChartRejectsOtherCloud(t *testing.T) {
	out, err := helmTemplate(t, baseSets("cloud=aws")...)
	if err == nil || !strings.Contains(out, "cloud aws is not supported by this chart yet") {
		t.Errorf("cloud aws should fail: %v\n%s", err, out)
	}
}

// The ConfigMap carries the Workspace cloud identity's azure block, and the
// native identity of the pods that keep their own.
func TestWorkspaceChartConfigMapIdentity(t *testing.T) {
	cm := docs(mustTemplate(t, baseSets("identity.clientId=cid-1", "identity.tenantId=tenant-1")...))["ConfigMap/omnia-workspace"]
	for _, want := range []string{
		"cloudIdentity: |\n    azure:\n      clientID: cid-1\n      tenantID: tenant-1\n",
		"nativeIdentity: |\n    podLabels:\n      azure.workload.identity/use: \"true\"\n    serviceAccountAnnotations:\n" +
			"      azure.workload.identity/client-id: cid-1\n      azure.workload.identity/tenant-id: tenant-1\n",
	} {
		if !strings.Contains(cm, want) {
			t.Errorf("ConfigMap lacks %q:\n%s", want, cm)
		}
	}
	if strings.Contains(cm, "workloadIdentity") {
		t.Errorf("the old keys are gone:\n%s", cm)
	}
}

// A role the tenant's profile refers to (Larkmere's mortgage agent runs on
// llm-long) and the site lacks stops the demo chart's render, naming the role.
func TestWorkspaceChartMissingRoleNamed(t *testing.T) {
	_, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e 'del(.models.long)' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"
bash ../lib/site-values.sh larkmere-mutual > "$d/overlay.yaml"
helm template larkmere-mutual ../../charts/omnia-demo -f ../../`+profileDir+`/common.yaml -f ../../`+profileDir+`/larkmere-mutual.yaml -f "$d/overlay.yaml" --set namespace=larkmere-mutual >/dev/null`, nil, nil)
	if err == nil || !strings.Contains(out, "models.long") {
		t.Errorf("want a failure naming models.long, got %v %q", err, out)
	}
	// With every role, the same pipeline renders.
	if _, out, err := scripttest.Run(t, `d="$(mktemp -d)"; export SITE="$PWD/testdata/site-full.yaml"
bash ../lib/site-values.sh larkmere-mutual > "$d/overlay.yaml"
helm template larkmere-mutual ../../charts/omnia-demo -f ../../`+profileDir+`/common.yaml -f ../../`+profileDir+`/larkmere-mutual.yaml -f "$d/overlay.yaml" --set namespace=larkmere-mutual >/dev/null`, nil, nil); err != nil {
		t.Errorf("full site should render: %v %q", err, out)
	}
}

// A site with no realtime model has no voice Providers, so Larkmere's card line
// (a realtime voice agent) is turned off rather than left pointing at none.
func TestSiteValuesNoVoiceTurnsCardLineOff(t *testing.T) {
	_, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e 'del(.models.realtime)' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ../lib/site-values.sh larkmere-mutual 2>/dev/null | yq e '.cardLine.enabled' -`, nil, nil)
	if err != nil || strings.TrimSpace(out) != "false" {
		t.Errorf("no models.realtime: want cardLine.enabled false, got %v %q", err, out)
	}
	ov, err := siteValues(t, "testdata/site-full.yaml", "larkmere-mutual")
	if err != nil || strings.Contains(ov, "cardLine") {
		t.Errorf("with models.realtime the profile's cardLine stands: %v\n%s", err, ov)
	}
}

// The card line's own Providers (the chart's defaults: voice-realtime and
// voice-tts) are checked when it stays on.
func TestSiteValuesCardLineNeedsItsRoles(t *testing.T) {
	_, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e 'del(.models.tts)' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ../lib/site-values.sh larkmere-mutual`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: models.tts is required (larkmere-mutual uses voice-tts)") {
		t.Errorf("want exit 1 naming models.tts, got %v %q", err, out)
	}
	// A tenant without the card line does not need it.
	if _, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e 'del(.models.tts)' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ../lib/site-values.sh wrenmoor-energy`, nil, nil); err != nil {
		t.Errorf("wrenmoor has no card line: %v %q", err, out)
	}
}

// A role is present only when it has a model, in site-values.sh and in the
// chart alike: realtime: {} is no voice, and long: {} is no llm-long.
func TestRolePresentMeansModel(t *testing.T) {
	_, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e '.models.realtime = {}' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ../lib/site-values.sh larkmere-mutual 2>/dev/null | yq e '.cardLine.enabled' -`, nil, nil)
	if err != nil || strings.TrimSpace(out) != "false" {
		t.Errorf("realtime: {}: want the card line off, got %v %q", err, out)
	}
	_, out, err = scripttest.Run(t, `d="$(mktemp -d)"; yq e '.models.long = {}' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ../lib/site-values.sh larkmere-mutual`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "models.long is required") {
		t.Errorf("long: {}: want exit 1 naming models.long, got %v %q", err, out)
	}
	r := mustTemplate(t, voiceRoles("models.realtime.model=", "models.long.model=")...)
	if strings.Contains(r, "voice-") || strings.Contains(r, "llm-long") {
		t.Errorf("roles without a model rendered Providers:\n%s", r)
	}
}

// Halvern's workspace gets the public templates repo as an ArenaTemplateSource,
// so Arena's "From template" gallery lists its templates. No other tenant has
// one: a source is visible only in its own workspace.
func TestArenaTemplateSourceHalvernOnly(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, tenant := range demoTenants {
		out := lintRender(t, root, tenant)
		n := strings.Count(out, "kind: ArenaTemplateSource")
		if tenant != "halvern-partners" {
			if n != 0 {
				t.Errorf("%s renders %d ArenaTemplateSource, want none", tenant, n)
			}
			continue
		}
		if n != 1 {
			t.Fatalf("halvern-partners renders %d ArenaTemplateSource, want 1", n)
		}
		for _, d := range strings.Split(out, "\n---\n") {
			if !strings.Contains(d, "kind: ArenaTemplateSource") {
				continue
			}
			for _, want := range []string{
				"name: promptkit-templates",
				"namespace: halvern-partners",
				"type: git",
				"url: https://github.com/AltairaLabs/promptkit-templates.git",
				"ref:\n      branch: main",
				`templatesPath: ""`,
				"syncInterval: 1h",
				"timeout: 2m",
				"featured:\n    - iot-maintenance-demo",
			} {
				if !strings.Contains(d, want) {
					t.Errorf("ArenaTemplateSource lacks %q:\n%s", want, d)
				}
			}
			if strings.Contains(d, "trust") {
				t.Errorf("trust needs the curate verb, must not be set:\n%s", d)
			}
		}
	}
}

func keys(m map[string]string) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	return k
}
