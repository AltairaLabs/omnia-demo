package azure

import (
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

const storageScript = `export SITE="$PWD/testdata/${SITEFILE}"; bash ./storage.sh
`

const storageBuiltID = "/subscriptions/" + testSub + "/resourceGroups/rg-docs/providers/Microsoft.Storage/storageAccounts/stdocs"

// storageFixtures: a signed-in user, an existing account, no Blob data role yet.
func storageFixtures() map[string]string {
	return map[string]string{
		"*account_show*user.type*":      "user",
		"*account_show*user.name*":      "someone@example.test",
		"*signed-in-user_show*":         "oid-me",
		"*sp_show*":                     "oid-sp",
		"*storage_account_show*":        memAcctID,
		"*group_show*--query_location*": "uksouth",
		"*role_assignment_list*":        "",
	}
}

// azCallsOutsideGraph drops `az ad ...`: Microsoft Graph calls take no
// subscription, so they are exempt from assertContexts.
func azCallsOutsideGraph(log []string) []string {
	var out []string
	for _, l := range log {
		if !strings.HasPrefix(l, "az ad ") {
			out = append(out, l)
		}
	}
	return out
}

func TestStorageWithoutAMemoryBlockIsANoOp(t *testing.T) {
	log, out, err := scripttest.Run(t, storageScript, siteEnv("site-min.yaml"), nil)
	if err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out, "nothing to do") || len(log) != 0 {
		t.Errorf("want no calls: %v (%s)", log, out)
	}
}

func TestStorageCreatesAMissingAccountLockedDown(t *testing.T) {
	log, out, err := scripttest.Run(t, storageScript, map[string]string{
		"SITEFILE": "site-full.yaml", "FAKE_FAIL": "az storage account show*",
		"FAKE_FAIL_MSG": "(ResourceNotFound) The Resource 'stdocs' was not found.",
	}, storageFixtures())
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, azCallsOutsideGraph(log), testCtx, testSub)
	if count(log, "storage account create", "-g rg-docs", "-n stdocs", "-l uksouth", "--kind StorageV2",
		"--allow-shared-key-access false", "--allow-blob-public-access false", "--min-tls-version TLS1_2") != 1 {
		t.Errorf("account create shape: %v", log)
	}
	if count(log, "role assignment create", "--scope "+storageBuiltID+" ") != 1 {
		t.Errorf("grant on the new account: %v", log)
	}
}

func TestStorageDefaultsToTheResourceGroupsLocation(t *testing.T) {
	log, out, err := scripttest.Run(t, storageScript, map[string]string{
		"SITEFILE": "site-full.yaml", "FAKE_FAIL": "az storage account show*",
		"FAKE_FAIL_MSG": "(ResourceNotFound) not found",
	}, storageFixtures())
	if err != nil {
		t.Fatal(err, out)
	}
	// site-full.yaml names no memory.location: the resource group's is used.
	if count(log, "group show", "-n rg-docs") != 1 {
		t.Errorf("want the resource group's location read: %v", log)
	}
}

func TestStorageStopsWhenTheAccountLookupIsRefused(t *testing.T) {
	log, out, err := scripttest.Run(t, storageScript, map[string]string{
		"SITEFILE": "site-full.yaml", "FAKE_FAIL": "az storage account show*",
		"FAKE_FAIL_MSG": "(AuthorizationFailed) no rights",
	}, storageFixtures())
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "AuthorizationFailed") {
		t.Fatalf("want exit 1 showing the error, got %v (%s)", err, out)
	}
	assertNoWrites(t, log)
}

func TestStorageLeavesAnExistingAccountAlone(t *testing.T) {
	log, out, err := scripttest.Run(t, storageScript, siteEnv("site-full.yaml"), storageFixtures())
	if err != nil {
		t.Fatal(err, out)
	}
	if count(log, "storage account create") != 0 || count(log, "storage account update") != 0 {
		t.Errorf("an existing account must not be changed: %v", log)
	}
}

func TestStorageGrantsTheSignedInUserBlobDataContributor(t *testing.T) {
	log, out, err := scripttest.Run(t, storageScript, siteEnv("site-full.yaml"), storageFixtures())
	if err != nil {
		t.Fatal(err, out)
	}
	assertContexts(t, azCallsOutsideGraph(log), testCtx, testSub)
	if count(log, "role assignment list", "--assignee oid-me", "--scope "+memAcctID+" ", "--include-inherited", "--include-groups") != 1 {
		t.Errorf("held check: %v", log)
	}
	if len(writesIn(log)) != 1 || count(log, "role assignment create", "--assignee-object-id oid-me",
		"--assignee-principal-type User", "--role Storage Blob Data Contributor", "--scope "+memAcctID+" ") != 1 {
		t.Errorf("want only the grant: %v", writesIn(log))
	}
	if !strings.Contains(out, "few minutes") {
		t.Errorf("should say the role takes minutes: %q", out)
	}
}

func TestStorageAHeldRoleIsNotGrantedAgain(t *testing.T) {
	fx := storageFixtures()
	fx["*role_assignment_list*"] = "/assignment/1"
	log, out, err := scripttest.Run(t, storageScript, siteEnv("site-full.yaml"), fx)
	if err != nil {
		t.Fatal(err, out)
	}
	assertNoWrites(t, log)
}

func TestStorageAServicePrincipalIsGrantedAsOne(t *testing.T) {
	fx := storageFixtures()
	fx["*account_show*user.type*"] = "servicePrincipal"
	fx["*account_show*user.name*"] = "app-id-1"
	log, out, err := scripttest.Run(t, storageScript, siteEnv("site-full.yaml"), fx)
	if err != nil {
		t.Fatal(err, out)
	}
	if count(log, "az ad sp show", "--id app-id-1") != 1 || count(log, "signed-in-user") != 0 {
		t.Errorf("principal lookup: %v", log)
	}
	if count(log, "role assignment create", "--assignee-object-id oid-sp", "--assignee-principal-type ServicePrincipal") != 1 {
		t.Errorf("grant: %v", log)
	}
}

func TestStoragePrintsTheGrantsWhenYouCannotAssignRoles(t *testing.T) {
	log, out, err := scripttest.Run(t, storageScript, map[string]string{
		"SITEFILE": "site-full.yaml", "FAKE_FAIL": "az role assignment create*",
		"FAKE_FAIL_MSG": "(AuthorizationFailed) does not have authorization to perform action 'Microsoft.Authorization/roleAssignments/write'",
	}, storageFixtures())
	if scripttest.ExitCode(err) != 1 {
		t.Fatalf("want exit 1, got %v (%s)", err, out)
	}
	for _, want := range []string{
		"AuthorizationFailed",
		"--role 'Storage Blob Data Contributor' --scope " + memAcctID + " --subscription " + testSub,
		"--role 'Role Based Access Control Administrator'",
		"GuidEquals {2a2b9908-6ea1-4ae2-8e65-a410df84e7d1}",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q: %s", want, out)
		}
	}
	_ = log
}

func TestStorageDryRunWritesNothing(t *testing.T) {
	log, out, err := scripttest.Run(t, storageScript, map[string]string{
		"SITEFILE": "site-full.yaml", "DRY_RUN": "1", "FAKE_FAIL": "az storage account show*",
		"FAKE_FAIL_MSG": "(ResourceNotFound) not found",
	}, storageFixtures())
	if err != nil {
		t.Fatal(err, out)
	}
	assertNoWrites(t, log)
	for _, want := range []string{"DRY_RUN: az storage account create", "DRY_RUN: az role assignment create"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry-run output lacks %q: %s", want, out)
		}
	}
}
