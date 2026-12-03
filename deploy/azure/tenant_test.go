package azure

import (
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

const tenantScript = `export SITE="$PWD/testdata/${SITEFILE}"; bash ./tenant.sh ${TENANT}
`

func tenantEnv(site string, extra map[string]string) map[string]string {
	env := map[string]string{"SITEFILE": site, "TENANT": "larkmere-mutual"}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

// A tenant whose identity, grants and cluster state are all new (the identity
// lookup fails; create answers with its ids).
var tenantNewFixtures = map[string]string{
	"*identity_create*":       `{"clientId":"cid-1","principalId":"pid-1"}`,
	"*account_show*":          "tenant-1",
	"*get_daemonset_ztunnel*": "ztunnel",
}

// The same tenant, already set up.
var tenantExistingFixtures = map[string]string{
	"*identity_show*":         `{"clientId":"cid-1","principalId":"pid-1"}`,
	"*account_show*":          "tenant-1",
	"*role_assignment_list*":  "/assignment/1",
	"*get_daemonset_ztunnel*": "ztunnel",
}

func count(log []string, parts ...string) int {
	n := 0
	for _, l := range log {
		ok := true
		for _, p := range parts {
			if !strings.Contains(l, p) {
				ok = false
			}
		}
		if ok {
			n++
		}
	}
	return n
}

func TestTenantCreatesIdentityAndGrants(t *testing.T) {
	r := scripttest.RunFull(t, tenantScript, tenantEnv("site-full.yaml", map[string]string{
		"FAKE_FAIL": "az identity show*", "FAKE_FAIL_MSG": identityNotFound,
	}), tenantNewFixtures)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	assertContexts(t, r.Log, testCtx, testSub)
	if count(r.Log, "identity create", "-n mi-demo-larkmere-mutual", "-g rg-identities", "-l westeurope") != 1 {
		t.Errorf("identity create missing: %v", r.Log)
	}
	// One grant on Foundry and one on voice: the site has both.
	if n := count(r.Log, "role assignment create", "--role Cognitive Services OpenAI User", "--assignee-object-id pid-1"); n != 2 {
		t.Errorf("want 2 grants, got %d: %v", n, r.Log)
	}
	if count(r.Log, "--scope /subscriptions/", "accounts/foundry") < 1 || count(r.Log, "role assignment create", "accounts/voice") != 1 {
		t.Errorf("grant scopes: %v", r.Log)
	}
	if n := count(r.Log, "helm", "upgrade --install workspace-larkmere-mutual", "-n omnia", "--wait --timeout 5m"); n != 1 {
		t.Errorf("helm call: %v", r.Log)
	}
	if count(r.Log, "kubectl", "label ns larkmere-mutual", "istio.io/dataplane-mode=ambient", "istio.io/use-waypoint=waypoint", "--overwrite") != 1 {
		t.Errorf("namespace not enrolled: %v", r.Log)
	}
	applied := false
	for i, l := range r.Log {
		if strings.HasSuffix(l, "apply -f -") {
			applied = true
			s := r.Stdin[i]
			if !strings.Contains(s, "namespace: larkmere-mutual") || strings.Contains(s, "__WORKSPACE_NS__") || !strings.Contains(s, "kind: Gateway") {
				t.Errorf("waypoint manifest: %q", s)
			}
		}
	}
	if !applied {
		t.Errorf("waypoint not applied: %v", r.Log)
	}
	// Order: grants, then helm, then label (enrol before agents install).
	idx := func(sub string) int {
		for i, l := range r.Log {
			if strings.Contains(l, sub) {
				return i
			}
		}
		return -1
	}
	if !(idx("identity create") < idx("role assignment create") && idx("role assignment create") < idx("upgrade --install") && idx("upgrade --install") < idx("label ns")) {
		t.Errorf("order: %v", r.Log)
	}
}

const identityNotFound = "(ResourceNotFound) The Resource 'Microsoft.ManagedIdentity/userAssignedIdentities/x' was not found."

// Only a not-found answer to `identity show` means "create it"; any other
// failure stops the script before a write.
func TestTenantIdentityLookupFailureStopsBeforeWrites(t *testing.T) {
	r := scripttest.RunFull(t, tenantScript, tenantEnv("site-full.yaml", map[string]string{
		"FAKE_FAIL":     "az identity show*",
		"FAKE_FAIL_MSG": "(AuthorizationFailed) The client does not have authorization to perform action.",
	}), tenantNewFixtures)
	if scripttest.ExitCode(r.Err) != 1 {
		t.Fatalf("want exit 1, got %v (%s)", r.Err, r.Out)
	}
	if !strings.Contains(r.Out, "AuthorizationFailed") {
		t.Errorf("error not shown: %q", r.Out)
	}
	if w := writesIn(r.Log); len(w) != 0 {
		t.Errorf("wrote after a failed lookup: %v", w)
	}
}

func TestTenantIdentityNotFoundCreates(t *testing.T) {
	r := scripttest.RunFull(t, tenantScript, tenantEnv("site-full.yaml", map[string]string{
		"FAKE_FAIL":     "az identity show*",
		"FAKE_FAIL_MSG": identityNotFound,
	}), tenantNewFixtures)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	if count(r.Log, "az identity create") != 1 {
		t.Errorf("want one identity create: %v", r.Log)
	}
}

func TestTenantIdentityExistsDoesNotCreate(t *testing.T) {
	log, out, err := scripttest.Run(t, tenantScript, tenantEnv("site-full.yaml", nil), tenantExistingFixtures)
	if err != nil {
		t.Fatal(err, out)
	}
	if count(log, "az identity create") != 0 {
		t.Errorf("created an identity that exists: %v", log)
	}
}

func TestTenantPassesSiteValuesToChart(t *testing.T) {
	// helm is faked and the values file is a temp file removed on exit, so
	// --values prints what would be passed (the render diff reads this too).
	r := scripttest.RunFull(t, `export SITE="$PWD/testdata/site-full.yaml"; bash ./tenant.sh --values larkmere-mutual cid-1 tenant-1`, nil, nil)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	for _, want := range []string{
		"name: larkmere-mutual",
		"host: pg.example.com",
		"adminLogin: pgadmin",
		"name: pg-admin",
		"endpoint: https://foundry.example.com",
		"region: swedencentral",
		"endpoint: https://voice.example.com",
		"cloud: azure",
		"server: stdemo.file.core.windows.net",
		"path: /stdemo/content",
		"rootClaim: content-root",
		"clientId: cid-1",
		"tenantId: tenant-1",
		"main:",
		"model: gpt-4o",
		"realtime:",
	} {
		if !strings.Contains(r.Out, want) {
			t.Errorf("values lack %q:\n%s", want, r.Out)
		}
	}
}

func TestTenantIdempotent(t *testing.T) {
	log, out, err := scripttest.Run(t, tenantScript, tenantEnv("site-full.yaml", nil), tenantExistingFixtures)
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	for _, l := range log {
		if strings.Contains(l, "create") {
			t.Errorf("re-run created something: %s", l)
		}
	}
	if count(log, "role assignment list") != 2 {
		t.Errorf("grants should be checked, foundry and voice: %v", log)
	}
}

func TestTenantNoVoiceNoAmbient(t *testing.T) {
	log, out, err := scripttest.Run(t, tenantScript, tenantEnv("site-tenant-min.yaml", map[string]string{
		"FAKE_FAIL": "kubectl * get daemonset ztunnel*",
	}), tenantExistingFixtures)
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	if count(log, "accounts/voice") != 0 {
		t.Errorf("voice touched: %v", log)
	}
	for _, l := range log {
		if strings.Contains(l, " label ") || strings.Contains(l, "apply") {
			t.Errorf("ambient step ran: %s", l)
		}
	}
	if count(log, "upgrade --install workspace-larkmere-mutual") != 1 {
		t.Errorf("helm missing: %v", log)
	}
}

func TestTenantDryRun(t *testing.T) {
	log, out, err := scripttest.Run(t, tenantScript, tenantEnv("site-full.yaml", map[string]string{
		"DRY_RUN":   "1",
		"FAKE_FAIL": "az identity show*", "FAKE_FAIL_MSG": identityNotFound,
	}), tenantNewFixtures)
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	assertNoWrites(t, log)
	for _, want := range []string{"DRY_RUN: az", "identity create", "DRY_RUN: helm", "DRY_RUN: kubectl"} {
		if !strings.Contains(out, want) {
			t.Errorf("out lacks %q:\n%s", want, out)
		}
	}
}

func TestTenantRemove(t *testing.T) {
	log, out, err := scripttest.Run(t, `export SITE="$PWD/testdata/site-full.yaml"; bash ./tenant.sh --remove larkmere-mutual`, nil, nil)
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	if len(log) != 1 || !strings.Contains(log[0], "uninstall workspace-larkmere-mutual -n omnia") {
		t.Errorf("log: %v", log)
	}
}

func TestTenantUsage(t *testing.T) {
	_, out, err := scripttest.Run(t, `export SITE="$PWD/testdata/site-full.yaml"; bash ./tenant.sh`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "usage") {
		t.Errorf("want usage error, got %v %q", err, out)
	}
}

func TestTenantMissingFieldNamed(t *testing.T) {
	_, out, err := scripttest.Run(t, `export SITE="$PWD/testdata/site-min.yaml"; bash ./tenant.sh x`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: omnia.namespace is required") {
		t.Errorf("got %v %q", err, out)
	}
}

func TestTenantMissingValueStopsBeforeAnyCall(t *testing.T) {
	log, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e 'del(.postgres.host)' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ./tenant.sh larkmere-mutual`, nil, tenantNewFixtures)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: postgres.host is required") {
		t.Errorf("want exit 1 naming the field, got %v %q", err, out)
	}
	if len(log) != 0 {
		t.Errorf("calls made before the check: %v", log)
	}
}

func TestTenantValuesWithSiteNotExported(t *testing.T) {
	// SITE unset takes lib.sh's default: deploy/site.yaml beside deploy/lib,
	// whatever the current directory is (a copy of the scripts is run from
	// another directory); models are loaded from it with yq.
	r := scripttest.RunFull(t, `orig="$PWD"; d="$(mktemp -d)"; mkdir -p "$d/deploy/azure" "$d/deploy/lib"
cp ../lib/lib.sh "$d/deploy/lib/"
cp az.sh tenant.sh "$d/deploy/azure/"
cp testdata/site-full.yaml "$d/deploy/site.yaml"
cd "$(mktemp -d)"; bash "$d/deploy/azure/tenant.sh" --values larkmere-mutual cid-1 tenant-1`, nil, nil)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	if !strings.Contains(r.Out, "model: gpt-4o") || !strings.Contains(r.Out, "main:") {
		t.Errorf("models missing:\n%s", r.Out)
	}
}

// Without the optional blocks there is no content volume and no voice account.
func TestTenantValuesMinimal(t *testing.T) {
	r := scripttest.RunFull(t, `export SITE="$PWD/testdata/site-tenant-min.yaml"; bash ./tenant.sh --values larkmere-mutual cid-1 tenant-1`, nil, nil)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	for _, bad := range []string{"contentVolume", "voice", "nfs"} {
		if strings.Contains(r.Out, bad) {
			t.Errorf("values carry %q:\n%s", bad, r.Out)
		}
	}
}

// A site file in the old shape, or one without models, is refused before any
// call: the chart no longer reads those keys, and an upgrade would delete the
// workspace's Providers or its content volume.
func TestTenantRefusesOldSiteKeys(t *testing.T) {
	for _, c := range []struct{ edit, want string }{
		{`.azure.foundry.providers = [{"name": "gpt", "role": "llm", "model": "gpt-4o"}]`, "azure.foundry.providers is no longer read: give the models by role in top-level models:"},
		{`.azure.voice.providers = [{"name": "v", "role": "tts", "model": "m"}]`, "azure.voice.providers is no longer read: give the models by role in top-level models:"},
		{`.azure.nfs = {"storageAccount": "stdemo", "shareName": "content"}`, "azure.nfs is no longer read: move it to top-level contentVolume.nfs:"},
		{`del(.models)`, "site.yaml: models is required"},
	} {
		for _, args := range []string{"larkmere-mutual", "--values larkmere-mutual cid-1 tenant-1"} {
			log, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e '`+c.edit+`' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ./tenant.sh `+args, nil, tenantExistingFixtures)
			if scripttest.ExitCode(err) != 1 || !strings.Contains(out, c.want) {
				t.Errorf("%s (%s): want exit 1 with %q, got %v %q", c.edit, args, c.want, err, out)
			}
			if len(log) != 0 {
				t.Errorf("%s (%s): calls made before the check: %v", c.edit, args, log)
			}
		}
	}
	// Removing a release needs none of it.
	log, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e '.azure.nfs = {"storageAccount": "s"} | del(.models)' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ./tenant.sh --remove larkmere-mutual`, nil, nil)
	if err != nil || len(log) != 1 {
		t.Errorf("remove with an old site: %v %q %v", err, out, log)
	}
}
