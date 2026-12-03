package azure

import (
	"fmt"
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

const identityScript = `export SITE="$PWD/testdata/${SITEFILE}"; bash ./identity.sh ${TENANT}
`

func identityEnv(extra map[string]string) map[string]string {
	return tenantEnv("site-full.yaml", extra)
}

const identityPrefix = "system:serviceaccount:larkmere-mutual:"

// allCredsQuery answers the list of every credential on the identity
// (--query [].[name,subject]); a glob, so ? stands for each bracket.
// staleQuery answers the list of those made for another issuer.
const (
	allCredsQuery = "*federated-credential_list*--query_??.?name,subject?_-o_tsv*"
	staleQuery    = "*federated-credential_list*issuer!=*"
	memorySAQuery = "*get_sa_memory-*"
)

// identityFixtures: the identity and cluster answers. creds is the tsv of the
// identity's credentials (name, subject), sa the JSON of memory-api's
// ServiceAccount. Agents are listed too: the script must not federate them.
func identityFixtures(creds, sa string) map[string]string {
	return map[string]string{
		"*identity_show*":    "cid-1",
		"*account_show*":     "tenant-1",
		"*aks_show*":         "https://oidc.example.com/",
		allCredsQuery:        creds,
		"*get_agentruntime*": "a-facade b-facade ",
		memorySAQuery:        sa,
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

const noNativeSA = `{"metadata":{"name":"memory-larkmere-mutual-default","annotations":{"other":"x"}}}`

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
	// The cluster's agents are not federated, nor even listed.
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

// An identity holds at most 20 credentials: a full one (19 agents and the old
// workspace identity) must lose every legacy credential before anything is
// created, or the first create would be refused.
func TestIdentityDeletesLegacyBeforeCreating(t *testing.T) {
	var legacy []string
	for i := 0; i < 19; i++ {
		legacy = append(legacy, fmt.Sprintf("agent%d-facade", i))
	}
	legacy = append(legacy, "omnia-identity-foundry")
	log, out, err := scripttest.Run(t, identityScript, identityEnv(nil), identityFixtures(creds(legacy...), noNativeSA))
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	for _, sa := range legacy {
		if count(log, "federated-credential delete", "-g rg-identities", "--identity-name mi-demo-larkmere-mutual", "--name cred-"+sa+" ") != 1 {
			t.Errorf("legacy %s not deleted: %v", sa, log)
		}
	}
	lastDelete, firstCreate := -1, -1
	for i, l := range log {
		if strings.Contains(l, "federated-credential delete") {
			lastDelete = i
		}
		if firstCreate < 0 && strings.Contains(l, "federated-credential create") {
			firstCreate = i
		}
	}
	if lastDelete < 0 || firstCreate < 0 || lastDelete > firstCreate {
		t.Errorf("every delete (last %d) must precede the first create (%d): %v", lastDelete, firstCreate, log)
	}
	if n := count(log, "federated-credential create"); n != len(larkmereWanted) {
		t.Errorf("want %d creates, got %d: %v", len(larkmereWanted), n, log)
	}
}

// Every legacy subject of the tenant goes: the per-agent and per-workload ones.
func TestIdentityDeletesEveryLegacyKind(t *testing.T) {
	legacy := []string{"a-facade", "arena-worker", "eval-worker", "memory-larkmere-mutual-default", "omnia-identity-foundry"}
	log, out, err := scripttest.Run(t, identityScript, identityEnv(nil),
		identityFixtures(creds(append(legacy, larkmereWanted...)...), noNativeSA))
	if err != nil {
		t.Fatal(err, out)
	}
	if n := count(log, "federated-credential delete"); n != len(legacy) {
		t.Errorf("want %d deletes, got %d: %v", len(legacy), n, log)
	}
	for _, sa := range legacy {
		if count(log, "federated-credential delete", "--name cred-"+sa+" ") != 1 {
			t.Errorf("legacy %s not deleted: %v", sa, log)
		}
	}
	if count(log, "federated-credential create") != 0 {
		t.Errorf("the wanted credentials exist: %v", log)
	}
}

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
	log, out, err := scripttest.Run(t, identityScript, identityEnv(nil), identityFixtures(have, noNativeSA))
	if err != nil {
		t.Fatal(err, out)
	}
	if count(log, "federated-credential delete") != 0 {
		t.Errorf("deleted a subject it does not own: %v", log)
	}
}

// A failed credential list stops the script before any write.
func TestIdentityAbortsWhenCredentialListFails(t *testing.T) {
	log, out, err := scripttest.Run(t, identityScript, identityEnv(map[string]string{
		"FAKE_FAIL": "az identity federated-credential list*",
	}), identityFixtures(creds("a-facade"), noNativeSA))
	if err == nil {
		t.Fatalf("want non-zero exit, got success: %s", out)
	}
	assertNoWrites(t, log)
}

// memory-api runs on the Workspace cloud identity: native annotations on its
// ServiceAccount would make Omnia refuse it (MemoryCloudIdentitiesValid).
func TestIdentityStripsNativeFromMemoryAPI(t *testing.T) {
	sa := `{"metadata":{"name":"memory-larkmere-mutual-default","annotations":{` +
		`"azure.workload.identity/client-id":"cid-1","azure.workload.identity/tenant-id":"tenant-1","other":"x"}}}`
	log, out, err := scripttest.Run(t, identityScript, identityEnv(nil), identityFixtures(creds(larkmereWanted...), sa))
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

func TestIdentityLeavesMemoryWhenSAAbsent(t *testing.T) {
	log, out, err := scripttest.Run(t, identityScript, identityEnv(map[string]string{
		"FAKE_FAIL": "kubectl * get sa*",
	}), identityFixtures(creds(larkmereWanted...), ""))
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	assertNoWrites(t, log)
}

func TestIdentityIdempotent(t *testing.T) {
	log, out, err := scripttest.Run(t, identityScript, identityEnv(nil),
		identityFixtures(creds(larkmereWanted...), noNativeSA))
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	assertNoWrites(t, log)
}

func TestIdentityDryRun(t *testing.T) {
	sa := `{"metadata":{"annotations":{"azure.workload.identity/client-id":"cid-1"}}}`
	log, out, err := scripttest.Run(t, identityScript, identityEnv(map[string]string{"DRY_RUN": "1"}),
		identityFixtures(creds("a-facade"), sa))
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, log, testCtx, testSub)
	assertNoWrites(t, log)
	for _, want := range []string{"DRY_RUN: az", "federated-credential create", "federated-credential delete",
		"DRY_RUN: kubectl", "azure.workload.identity/client-id-"} {
		if !strings.Contains(out, want) {
			t.Errorf("out lacks %q:\n%s", want, out)
		}
	}
}

func TestIdentityUsage(t *testing.T) {
	_, out, err := scripttest.Run(t, `export SITE="$PWD/testdata/site-full.yaml"; bash ./identity.sh`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "usage") {
		t.Errorf("want usage error, got %v %q", err, out)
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
