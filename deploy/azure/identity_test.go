package azure

import (
	"fmt"
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

// identityScript runs the federate phase (before the chart), pruneScript the
// prune phase (after it).
const (
	identityScript = `export SITE="$PWD/testdata/${SITEFILE}"; bash ./identity.sh ${TENANT}
`
	pruneScript = `export SITE="$PWD/testdata/${SITEFILE}"; bash ./identity.sh --prune ${TENANT}
`
)

func identityEnv(extra map[string]string) map[string]string {
	return tenantEnv("site-full.yaml", extra)
}

const identityPrefix = "system:serviceaccount:larkmere-mutual:"

// allCredsQuery answers the list of every credential on the identity
// (--query [].[name,subject]); a glob, so ? stands for each bracket.
// staleQuery answers the list of those made for another issuer.
const (
	allCredsQuery  = "*federated-credential_list*--query_??.?name,subject?_-o_tsv*"
	staleQuery     = "*federated-credential_list*issuer!=*"
	memorySAQuery  = "*get_sa_memory-*"
	workspaceQuery = "*get_workspace_*"
	agentsQuery    = "*get_agentruntime*"
)

// identityFixtures: the identity and cluster answers. creds is the tsv of the
// identity's credentials (name, subject), sa the JSON of memory-api's
// ServiceAccount. The Workspace declares no cloud identity yet, and two agents
// exist: the script must not federate them.
func identityFixtures(creds, sa string) map[string]string {
	return map[string]string{
		"*identity_show*": "cid-1",
		"*account_show*":  "tenant-1",
		"*aks_show*":      "https://oidc.example.com/",
		allCredsQuery:     creds,
		agentsQuery:       "a-facade b-facade ",
		memorySAQuery:     sa,
		workspaceQuery:    "",
	}
}

// creds builds the credential tsv: one "<name>\t<prefix><sa>" line per sa,
// named cred-<sa>.
func creds(sas ...string) string {
	var s []string
	for _, n := range sas {
		s = append(s, "cred-"+n+"\t"+identityPrefix+n)
	}
	return strings.Join(s, "\n")
}

// The subjects Larkmere (memory on, Key Vault for the account tools) keeps.
var larkmereWanted = []string{"omnia-identity-models", "privacy-larkmere-mutual", "memory-ingest"}

// Every kind of legacy subject an older install federated.
var legacyKinds = []string{"a-facade", "arena-worker", "eval-worker", "memory-larkmere-mutual-default", "omnia-identity-foundry"}

const (
	noNativeSA = `{"metadata":{"name":"memory-larkmere-mutual-default","annotations":{"other":"x"}}}`
	nativeSA   = `{"metadata":{"name":"memory-larkmere-mutual-default","annotations":{` +
		`"azure.workload.identity/client-id":"cid-1","azure.workload.identity/tenant-id":"tenant-1","other":"x"}}}`
	saNotFound = `Error from server (NotFound): serviceaccounts "memory-larkmere-mutual-default" not found`
)

// firstAndLast returns the index of the first call matching first and of the
// last call matching last, or -1.
func firstAndLast(log []string, first, last string) (int, int) {
	f, l := -1, -1
	for i, s := range log {
		if f < 0 && strings.Contains(s, first) {
			f = i
		}
		if strings.Contains(s, last) {
			l = i
		}
	}
	return f, l
}

// --- federate ----------------------------------------------------------------

func TestIdentityFederatesOnlyFixedSubjects(t *testing.T) {
	log, out, err := scripttest.Run(t, identityScript, identityEnv(nil), identityFixtures("", noNativeSA))
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	if n := count(log, "federated-credential create"); n != len(larkmereWanted) {
		t.Errorf("want %d creates, got %d: %v", len(larkmereWanted), n, log)
	}
	for _, sa := range larkmereWanted {
		if count(log, "federated-credential create", "-g rg-identities", "--identity-name mi-demo-larkmere-mutual",
			"--name larkmere-mutual-"+sa+" ", "--issuer https://oidc.example.com/",
			"--subject "+identityPrefix+sa+" ", "--audience api://AzureADTokenExchange") != 1 {
			t.Errorf("no create for %s: %v", sa, log)
		}
	}
	// The cluster's agents are not federated; with room to spare they are not
	// even listed.
	if count(log, "facade") != 0 || count(log, "get agentruntime") != 0 {
		t.Errorf("agents federated or listed: %v", log)
	}
	if count(log, "aks show", "-g rg-aks", "-n aks-demo", "oidcIssuerProfile.issuerUrl") != 1 {
		t.Errorf("issuer lookup: %v", log)
	}
	if count(log, "delete") != 0 {
		t.Errorf("nothing to delete: %v", log)
	}
}

// Only the tenants whose profile seals tokens under the Key Vault key (Poppy
// sign-in on, kmsProvider azure-keyvault) federate privacy-<tenant>, and only
// memory tenants memory-ingest.
func TestIdentityPrivacyAndMemoryOnlyWhereUsed(t *testing.T) {
	for tenant, want := range map[string][]string{
		"halvern-research": {"omnia-identity-models"},
		"halvern-partners": {"omnia-identity-models"},
		"ellens-assistant": {"omnia-identity-models"},
		"wrenmoor-energy":  {"omnia-identity-models", "privacy-wrenmoor-energy", "memory-ingest"},
	} {
		log, out, err := scripttest.Run(t, identityScript, identityEnv(map[string]string{"TENANT": tenant}),
			identityFixtures("", ""))
		if err != nil {
			t.Fatal(tenant, err, out)
		}
		if n := count(log, "federated-credential create"); n != len(want) {
			t.Errorf("%s: want %d creates, got %d: %v", tenant, len(want), n, log)
		}
		for _, sa := range want {
			if count(log, "federated-credential create", "--subject system:serviceaccount:"+tenant+":"+sa+" ") != 1 {
				t.Errorf("%s: no create for %s: %v", tenant, sa, log)
			}
		}
	}
}

// Before the chart the workloads still run on the old trust: federate keeps
// every legacy credential while there is room, and leaves memory-api alone.
func TestIdentityFederateKeepsLegacyUntilPrune(t *testing.T) {
	log, out, err := scripttest.Run(t, identityScript, identityEnv(nil), identityFixtures(creds(legacyKinds...), nativeSA))
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	if count(log, "delete") != 0 || count(log, "annotate") != 0 {
		t.Errorf("federate removed old trust: %v", log)
	}
	if n := count(log, "federated-credential create"); n != len(larkmereWanted) {
		t.Errorf("want %d creates, got %d: %v", len(larkmereWanted), n, log)
	}
}

// A full identity (19 agents and the workspace's current cloud identity,
// omnia-identity-foundry) loses only as many legacy credentials as the wanted
// ones need, before anything is created: facades of AgentRuntimes that are
// gone first, and never the subject the Workspace uses now.
func TestIdentityFederateMakesRoomAtTheLimit(t *testing.T) {
	var legacy []string
	agents := ""
	for i := 0; i < 19; i++ {
		legacy = append(legacy, fmt.Sprintf("agent%d-facade", i))
		if i < 17 { // agent17 and agent18 are gone
			agents += fmt.Sprintf("agent%d-facade ", i)
		}
	}
	legacy = append(legacy, "omnia-identity-foundry")
	fx := identityFixtures(creds(legacy...), nativeSA)
	fx[workspaceQuery] = "foundry"
	fx[agentsQuery] = agents
	log, out, err := scripttest.Run(t, identityScript, identityEnv(nil), fx)
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	if n := count(log, "federated-credential delete"); n != len(larkmereWanted) {
		t.Fatalf("want %d deletes (just enough to fit), got %d: %v", len(larkmereWanted), n, log)
	}
	for _, gone := range []string{"agent17-facade", "agent18-facade"} {
		if count(log, "federated-credential delete", "--name cred-"+gone+" ") != 1 {
			t.Errorf("the gone agent's %s should go first: %v", gone, log)
		}
	}
	if count(log, "federated-credential delete", "omnia-identity-foundry") != 0 {
		t.Errorf("deleted the cloud identity the Workspace uses now: %v", log)
	}
	_, lastDelete := firstAndLast(log, "federated-credential delete", "federated-credential delete")
	firstCreate, _ := firstAndLast(log, "federated-credential create", "federated-credential create")
	if lastDelete < 0 || firstCreate < 0 || lastDelete > firstCreate {
		t.Errorf("every delete (last %d) must precede the first create (%d): %v", lastDelete, firstCreate, log)
	}
	if n := count(log, "federated-credential create"); n != len(larkmereWanted) {
		t.Errorf("want %d creates, got %d: %v", len(larkmereWanted), n, log)
	}
	if count(log, "annotate") != 0 {
		t.Errorf("federate touched memory-api: %v", log)
	}
}

// With no legacy credential that may go, federate stops before any write.
func TestIdentityFederateStopsWhenNoRoom(t *testing.T) {
	var have []string
	for i := 0; i < 19; i++ {
		have = append(have, fmt.Sprintf("c%d\tsystem:serviceaccount:other-ns:x%d", i, i))
	}
	have = append(have, "cred-foundry\t"+identityPrefix+"omnia-identity-foundry")
	fx := identityFixtures(strings.Join(have, "\n"), noNativeSA)
	fx[workspaceQuery] = "foundry"
	log, out, err := scripttest.Run(t, identityScript, identityEnv(nil), fx)
	if err == nil || !strings.Contains(out, "limit 20") {
		t.Fatalf("want a failure naming the limit, got %v %q", err, out)
	}
	assertNoWrites(t, log)
}

// A Workspace that cannot be read (other than not found) stops the script.
func TestIdentityStopsWhenWorkspaceUnreadable(t *testing.T) {
	log, out, err := scripttest.Run(t, identityScript, identityEnv(map[string]string{
		"FAKE_FAIL": "kubectl * get workspace*", "FAKE_FAIL_MSG": "Error from server (Forbidden): no",
	}), identityFixtures("", noNativeSA))
	if err == nil || !strings.Contains(out, "Forbidden") {
		t.Fatalf("want a failure showing the error, got %v %q", err, out)
	}
	assertNoWrites(t, log)
}

// --- prune ---------------------------------------------------------------------

// After the chart: memory-api loses its native identity, then every legacy
// credential of the namespace goes; nothing is created.
func TestIdentityPruneRemovesEveryLegacyKind(t *testing.T) {
	fx := identityFixtures(creds(append(legacyKinds, larkmereWanted...)...), nativeSA)
	fx[workspaceQuery] = "models"
	log, out, err := scripttest.Run(t, pruneScript, identityEnv(nil), fx)
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	if n := count(log, "federated-credential delete"); n != len(legacyKinds) {
		t.Errorf("want %d deletes, got %d: %v", len(legacyKinds), n, log)
	}
	for _, sa := range legacyKinds {
		if count(log, "federated-credential delete", "--name cred-"+sa+" ") != 1 {
			t.Errorf("legacy %s not deleted: %v", sa, log)
		}
	}
	if count(log, "create") != 0 {
		t.Errorf("prune created: %v", log)
	}
	annotate, _ := firstAndLast(log, "annotate sa", "annotate sa")
	firstDelete, _ := firstAndLast(log, "federated-credential delete", "federated-credential delete")
	if annotate < 0 || firstDelete < 0 || annotate > firstDelete {
		t.Errorf("memory-api is stripped (%d) before the credentials go (%d): %v", annotate, firstDelete, log)
	}
}

// Prune never deletes a subject the Workspace still uses as a cloud identity.
func TestIdentityPruneKeepsTheWorkspaceIdentity(t *testing.T) {
	fx := identityFixtures(creds(legacyKinds...), noNativeSA)
	fx[workspaceQuery] = "foundry"
	log, out, err := scripttest.Run(t, pruneScript, identityEnv(nil), fx)
	if err != nil {
		t.Fatal(err, out)
	}
	if count(log, "federated-credential delete", "omnia-identity-foundry") != 0 {
		t.Errorf("deleted the cloud identity the Workspace uses: %v", log)
	}
	if count(log, "federated-credential delete") != len(legacyKinds)-1 {
		t.Errorf("the other legacy credentials go: %v", log)
	}
}

// memory-api runs on the Workspace cloud identity: native annotations on its
// ServiceAccount would make Omnia refuse it (MemoryCloudIdentitiesValid).
func TestIdentityStripsNativeFromMemoryAPI(t *testing.T) {
	log, out, err := scripttest.Run(t, pruneScript, identityEnv(nil), identityFixtures(creds(larkmereWanted...), nativeSA))
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	if count(log, "annotate sa memory-larkmere-mutual-default", "-n larkmere-mutual",
		"azure.workload.identity/client-id-", "azure.workload.identity/tenant-id-") != 1 {
		t.Errorf("annotations not removed: %v", log)
	}
	if count(log, "annotate", "other") != 0 {
		t.Errorf("removed an annotation that is not workload identity's: %v", log)
	}
	if count(log, "delete pod", "-l app.kubernetes.io/component=memory-api", "-n larkmere-mutual") != 1 {
		t.Errorf("pod delete: %v", log)
	}
	if count(log, "rollout") != 0 {
		t.Errorf("rollout restart used: %v", log)
	}
}

// No memory-api SA yet (NotFound) is nothing to strip.
func TestIdentityPruneLeavesMemoryWhenSAAbsent(t *testing.T) {
	log, out, err := scripttest.Run(t, pruneScript, identityEnv(map[string]string{
		"FAKE_FAIL": "kubectl * get sa*", "FAKE_FAIL_MSG": saNotFound,
	}), identityFixtures(creds(larkmereWanted...), ""))
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	assertNoWrites(t, log)
}

// Any other failure reading the SA stops prune before it writes anything.
func TestIdentityPruneStopsWhenSAUnreadable(t *testing.T) {
	log, out, err := scripttest.Run(t, pruneScript, identityEnv(map[string]string{
		"FAKE_FAIL": "kubectl * get sa*", "FAKE_FAIL_MSG": "Error from server (Forbidden): no",
	}), identityFixtures(creds(legacyKinds...), ""))
	if err == nil || !strings.Contains(out, "Forbidden") {
		t.Fatalf("want a failure showing the error, got %v %q", err, out)
	}
	assertNoWrites(t, log)
}

// --- both phases ---------------------------------------------------------------

// A credential whose subject is outside system:serviceaccount:<tenant>: is
// never this script's to delete, whatever it looks like.
func TestIdentityLeavesOtherNamespacesAlone(t *testing.T) {
	have := strings.Join([]string{
		"c1\tsystem:serviceaccount:other-ns:x-facade",
		"c2\tsystem:serviceaccount:other-ns:omnia-identity-models",
		"c3\tsystem:serviceaccount:larkmere-mutual-evil:omnia-identity-foundry",
		"c4\tsystem:serviceaccount:larkmere-mutual",
		"c5\trepo:example/repo:ref:refs/heads/main",
	}, "\n")
	for _, script := range []string{identityScript, pruneScript} {
		log, out, err := scripttest.Run(t, script, identityEnv(nil), identityFixtures(have, noNativeSA))
		if err != nil {
			t.Fatal(err, out)
		}
		if count(log, "federated-credential delete") != 0 {
			t.Errorf("deleted a subject it does not own: %v", log)
		}
	}
}

// A failed credential list stops the script before any write.
func TestIdentityAbortsWhenCredentialListFails(t *testing.T) {
	for _, script := range []string{identityScript, pruneScript} {
		log, out, err := scripttest.Run(t, script, identityEnv(map[string]string{
			"FAKE_FAIL": "az identity federated-credential list*",
		}), identityFixtures(creds("a-facade"), nativeSA))
		if err == nil {
			t.Fatalf("want non-zero exit, got success: %s", out)
		}
		assertNoWrites(t, log)
	}
}

func TestIdentityIdempotent(t *testing.T) {
	fx := identityFixtures(creds(larkmereWanted...), noNativeSA)
	fx[workspaceQuery] = "models"
	for _, script := range []string{identityScript, pruneScript} {
		log, out, err := scripttest.Run(t, script, identityEnv(nil), fx)
		if err != nil {
			t.Fatal(err, out)
		}
		assertContexts(t, log, testCtx, testSub)
		assertNoWrites(t, log)
	}
}

func TestIdentityDryRun(t *testing.T) {
	env := identityEnv(map[string]string{"DRY_RUN": "1"})
	log, out, err := scripttest.Run(t, identityScript, env, identityFixtures(creds("a-facade"), nativeSA))
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	assertNoWrites(t, log)
	if !strings.Contains(out, "DRY_RUN: az identity federated-credential create") {
		t.Errorf("federate dry run lacks the create:\n%s", out)
	}
	log, out, err = scripttest.Run(t, pruneScript, env, identityFixtures(creds("a-facade"), nativeSA))
	if err != nil {
		t.Fatal(err, out)
	}
	assertNoWrites(t, log)
	for _, want := range []string{"DRY_RUN: az identity federated-credential delete", "DRY_RUN: kubectl", "azure.workload.identity/client-id-"} {
		if !strings.Contains(out, want) {
			t.Errorf("prune dry run lacks %q:\n%s", want, out)
		}
	}
}

func TestIdentityUsage(t *testing.T) {
	for _, args := range []string{"", "--prune"} {
		_, out, err := scripttest.Run(t, `export SITE="$PWD/testdata/site-full.yaml"; bash ./identity.sh `+args, nil, nil)
		if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "usage") {
			t.Errorf("%q: want usage error, got %v %q", args, err, out)
		}
	}
}

func TestIdentityMissingFieldStopsBeforeAnyCall(t *testing.T) {
	log, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e 'del(.azure.aks.name)' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ./identity.sh larkmere-mutual`, nil, identityFixtures("", ""))
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: azure.aks.name is required") {
		t.Errorf("want exit 1 naming the field, got %v %q", err, out)
	}
	if len(log) != 0 {
		t.Errorf("calls made before the check: %v", log)
	}
}
