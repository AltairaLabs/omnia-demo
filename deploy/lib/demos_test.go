package lib

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"
)

// inTree returns a script that runs script in a copy of deploy/ whose cloud
// is the fake one in testdata/fakecloud (copied to deploy/fake): this
// directory's scripts, and links to the repo's charts and profiles. $SITE is
// testdata/site-tenants.yaml with the yq expression edit applied ("." for
// none). The fake hooks log to $FAKE_LOG beside the fake CLIs.
func inTree(edit, script string) string {
	return `root="$(cd ../.. && pwd)"; d="$(mktemp -d)"; mkdir -p "$d/deploy/lib"
cp ./*.sh "$d/deploy/lib/"; cp -R testdata/fakecloud "$d/deploy/fake"
ln -s "$root/charts" "$d/charts"; ln -s "$root/profiles" "$d/profiles"; ln -s "$root/brands" "$d/brands"
yq e '` + edit + `' testdata/site-tenants.yaml > "$d/deploy/site.yaml"; export SITE="$d/deploy/site.yaml"
cd "$d/deploy/lib"
` + script
}

const demosRun = `export CHART=../../charts/omnia-demo PROFILE_DIR=../../profiles
bash ./demos.sh larkmere-mutual`

// indexOf is the index of the first logged call containing every part, or -1.
func indexOf(log []string, parts ...string) int {
	for i, l := range log {
		ok := true
		for _, p := range parts {
			if !strings.Contains(l, p) {
				ok = false
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

// A cloud without hooks stops demos.sh before anything is made or installed.
func TestDemosNeedsCloudHooks(t *testing.T) {
	log, out, err := scripttest.Run(t, `export SITE="$PWD/testdata/site-min.yaml"; bash ./demos.sh larkmere-mutual`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "cloud other has no deploy/other/hooks.sh") {
		t.Errorf("want exit 1 naming deploy/other/hooks.sh, got %v %q", err, out)
	}
	if indexOf(log, "helm") >= 0 || len(log) != 0 {
		t.Errorf("nothing runs without the hooks: %v", log)
	}
}

// A cloud with hooks but no tenant step stops before the chart.
func TestDemosNeedsTenantStep(t *testing.T) {
	log, out, err := scripttest.Run(t, inTree(".", `rm ../fake/tenant.sh; `+demosRun), nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "tenant is not available on cloud fake (no deploy/fake/tenant.sh)") {
		t.Errorf("want exit 1 naming deploy/fake/tenant.sh, got %v %q", err, out)
	}
	if indexOf(log, "helm") >= 0 {
		t.Errorf("installed without a tenant step: %v", log)
	}
}

// The hook contract's order: the tenant step, the tenant's values, the trust
// the chart needs, the chart (waited for), and only then the old trust's
// removal.
func TestDemosOrder(t *testing.T) {
	r := scripttest.RunFull(t, inTree(".", demosRun), nil, nil)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	log := r.Log
	tenantAt := indexOf(log, "tenant.sh larkmere-mutual")
	valuesAt := indexOf(log, "hook cloud_tenant_values larkmere-mutual")
	beforeAt := indexOf(log, "hook cloud_before_chart larkmere-mutual")
	chartAt := indexOf(log, "helm --kube-context kind-demo upgrade --install larkmere-mutual ")
	afterAt := indexOf(log, "hook cloud_after_chart larkmere-mutual")
	if tenantAt < 0 || valuesAt < 0 || beforeAt < 0 || chartAt < 0 || afterAt < 0 ||
		!(tenantAt < valuesAt && valuesAt < beforeAt && beforeAt < chartAt && chartAt < afterAt) {
		t.Fatalf("order tenant=%d values=%d before=%d chart=%d after=%d: %v", tenantAt, valuesAt, beforeAt, chartAt, afterAt, log)
	}
	// Only the memory tenant's first crawl follows cloud_after_chart.
	if afterAt != len(log)-2 || !strings.Contains(log[len(log)-1], " create job memory-ingest-deploy-") {
		t.Errorf("only the first memory crawl runs after cloud_after_chart: %v", log)
	}
	chart := log[chartAt]
	for _, s := range []string{"-n larkmere-mutual", "profiles/common.yaml", "profiles/larkmere-mutual.yaml",
		"--set namespace=larkmere-mutual", "--wait --timeout 10m"} {
		if !strings.Contains(chart, s) {
			t.Errorf("chart install lacks %q: %s", s, chart)
		}
	}
	// common, tenant, the site's overlay, then the cloud's tenant values last.
	if n := strings.Count(chart, " -f "); n != 4 {
		t.Errorf("want 4 -f (common, tenant, site overlay, tenant values), got %d: %s", n, chart)
	}
	// The overlay holds the cloud's KMS values for this Poppy Company
	// (site-values.sh asks the hook); memory needs nothing from the cloud.
	if indexOf(log, "hook cloud_kms_values larkmere-mutual") < 0 || indexOf(log, "cloud_memory_values") >= 0 {
		t.Errorf("site-values did not ask the cloud for the key alone: %v", log)
	}
}

// A site without postgres.cidr (a pre-isolation site file) stops demos.sh
// before the tenant step or any hook: no call at all, so no write.
func TestDemosMissingPostgresCIDRWritesNothing(t *testing.T) {
	log, out, err := scripttest.Run(t, inTree(`del(.postgres)`, demosRun), nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: postgres.cidr is required") {
		t.Errorf("want exit 1 naming postgres.cidr, got %v %q", err, out)
	}
	if len(log) != 0 {
		t.Errorf("nothing may run before the check: %v", log)
	}
}

// A failed install leaves the old trust: cloud_after_chart does not run.
func TestDemosChartFailureSkipsAfterChart(t *testing.T) {
	log, out, err := scripttest.Run(t, inTree(".", demosRun), map[string]string{
		"FAKE_FAIL": "helm * upgrade --install larkmere-mutual *",
	}, nil)
	if err == nil {
		t.Fatalf("want the failed install to fail demos.sh: %s", out)
	}
	if indexOf(log, "cloud_after_chart") >= 0 {
		t.Errorf("cloud_after_chart ran after a failed install: %v", log)
	}
}

// A failing hook stops demos.sh before the chart.
func TestDemosHookFailureStops(t *testing.T) {
	for _, hook := range []string{"cloud_tenant_values", "cloud_before_chart"} {
		log, out, err := scripttest.Run(t, inTree(".", demosRun), map[string]string{"FAKE_HOOK_FAIL": hook}, nil)
		if err == nil {
			t.Fatalf("%s failed, yet demos.sh succeeded: %s", hook, out)
		}
		if indexOf(log, "upgrade --install larkmere-mutual ") >= 0 {
			t.Errorf("%s failed, yet the chart installed: %v", hook, log)
		}
	}
}

// A tenant whose profile turns memory on gets its first crawl once the chart
// and cloud_after_chart have succeeded: one Job from the memory-ingest
// CronJob, on the site's context and in the tenant's namespace, not waited for.
func TestDemosStartsFirstMemoryCrawl(t *testing.T) {
	r := scripttest.RunFull(t, inTree(".", demosRun), nil, nil)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	chartAt := indexOf(r.Log, "upgrade --install larkmere-mutual ")
	afterAt := indexOf(r.Log, "hook cloud_after_chart larkmere-mutual")
	jobAt := indexOf(r.Log, "kubectl --context kind-demo -n larkmere-mutual create job memory-ingest-deploy-", "--from=cronjob/memory-ingest")
	if chartAt < 0 || afterAt < 0 || jobAt < 0 || !(chartAt < afterAt && afterAt < jobAt) {
		t.Fatalf("want the crawl after the chart and cloud_after_chart (chart=%d after=%d job=%d): %v", chartAt, afterAt, jobAt, r.Log)
	}
	if indexOf(r.Log, " wait") >= 0 || indexOf(r.Log, " logs ") >= 0 {
		t.Errorf("the crawl is started, not waited for: %v", r.Log)
	}
	if !strings.Contains(r.Out, "kubectl --context kind-demo -n larkmere-mutual logs -f job/memory-ingest-deploy-") {
		t.Errorf("want one line telling how to follow the crawl:\n%s", r.Out)
	}
}

// A tenant whose profile leaves memory off gets no crawl.
func TestDemosNoCrawlWithoutMemory(t *testing.T) {
	script := `cp -RL ../../profiles ../../profiles-off; yq -i '.memory.enabled = false' ../../profiles-off/larkmere-mutual.yaml
export CHART=../../charts/omnia-demo PROFILE_DIR=../../profiles-off
bash ./demos.sh larkmere-mutual`
	r := scripttest.RunFull(t, inTree(".", script), nil, nil)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	if indexOf(r.Log, "upgrade --install larkmere-mutual ") < 0 {
		t.Fatalf("the chart did not install: %v", r.Log)
	}
	if indexOf(r.Log, "create job") >= 0 || strings.Contains(r.Out, "memory crawl") {
		t.Errorf("no crawl for a tenant without memory: %v\n%s", r.Log, r.Out)
	}
}

// A failed install starts no crawl.
func TestDemosChartFailureStartsNoCrawl(t *testing.T) {
	log, _, err := scripttest.Run(t, inTree(".", demosRun), map[string]string{
		"FAKE_FAIL": "helm * upgrade --install larkmere-mutual *",
	}, nil)
	if err == nil || indexOf(log, "create job") >= 0 {
		t.Errorf("want a failure and no crawl: %v %v", err, log)
	}
}

// DRY_RUN prints the crawl's Job instead of creating it.
func TestDemosDryRunPrintsFirstCrawl(t *testing.T) {
	r := scripttest.RunFull(t, inTree(".", demosRun), map[string]string{"DRY_RUN": "1"}, nil)
	if r.Err != nil {
		t.Fatal(r.Err, r.Out)
	}
	if indexOf(r.Log, "create job") >= 0 {
		t.Errorf("a dry run must not create the Job: %v", r.Log)
	}
	if !strings.Contains(r.Out, "DRY_RUN: kubectl --context kind-demo -n larkmere-mutual create job memory-ingest-deploy-") {
		t.Errorf("want the crawl's Job printed:\n%s", r.Out)
	}
}

// IMAGE_REGISTRY and IMAGE_TAG together replace the chart's image pins.
func TestDemosImageOverride(t *testing.T) {
	log, out, err := scripttest.Run(t, inTree(".", demosRun), map[string]string{
		"IMAGE_REGISTRY": "r.example.com", "IMAGE_TAG": "dev-1",
	}, nil)
	if err != nil {
		t.Fatal(err, out)
	}
	at := indexOf(log, "upgrade --install larkmere-mutual ")
	if at < 0 || !strings.Contains(log[at], "--set-string images.registry=r.example.com --set-string images.tag=dev-1") {
		t.Errorf("image override not passed: %v", log)
	}
}

// One without the other fails before anything is made or installed.
func TestDemosImageOverrideNeedsBoth(t *testing.T) {
	for _, env := range []map[string]string{{"IMAGE_REGISTRY": "r.example.com"}, {"IMAGE_TAG": "dev-1"}} {
		log, out, err := scripttest.Run(t, inTree(".", demosRun), env, nil)
		if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "set both IMAGE_REGISTRY and IMAGE_TAG") {
			t.Errorf("%v: want exit 1 naming both variables, got %v %q", env, err, out)
		}
		if len(log) != 0 {
			t.Errorf("%v: nothing may run first: %v", env, log)
		}
	}
}

const builderRun = `bash ./builder.sh larkmere-mutual llm-mini`

// The builder installs its chart, then makes the trust it needs; it never
// removes old trust (this chart does not apply the Workspace).
func TestBuilderUsesSiteChart(t *testing.T) {
	log, out, err := scripttest.Run(t, inTree(".", builderRun), nil, nil)
	if err != nil {
		t.Fatal(err, out)
	}
	if len(log) != 2 {
		t.Fatalf("want the chart then cloud_before_chart, got %v", log)
	}
	want := "helm --kube-context kind-demo upgrade --install arena-builder oci://registry.example.com/charts/omnia-arena-builder --version 0.0.0 "
	if !strings.HasPrefix(log[0], want) {
		t.Errorf("helm call = %q, want prefix %q", log[0], want)
	}
	for _, s := range []string{"-n larkmere-mutual", "--set provider.name=llm-mini",
		"--set sandbox.image.repository=registry.example.com/sandbox",
		"--set-string sandbox.image.tag=dev", "--set-string sandbox.image.digest=sha256:abc"} {
		if !strings.Contains(log[0], s) {
			t.Errorf("helm call lacks %q: %s", s, log[0])
		}
	}
	if log[1] != "hook cloud_before_chart larkmere-mutual" {
		t.Errorf("after the chart: %q, want cloud_before_chart", log[1])
	}
}

func TestBuilderWithoutSandboxImage(t *testing.T) {
	log, out, err := scripttest.Run(t, inTree("del(.builder.sandboxImage)", builderRun), nil, nil)
	if err != nil {
		t.Fatal(err, out)
	}
	if strings.Contains(log[0], "sandbox") {
		t.Errorf("no sandboxImage, no sandbox flags: %s", log[0])
	}
}

func TestBuilderNeedsChart(t *testing.T) {
	log, out, err := scripttest.Run(t, inTree("del(.builder.chart)", builderRun), nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "site.yaml: builder.chart is required") {
		t.Errorf("want exit 1 naming builder.chart, got %v %q", err, out)
	}
	if len(log) != 0 {
		t.Errorf("nothing runs before the field is checked: %v", log)
	}
}

func TestBuilderNeedsCloudHooks(t *testing.T) {
	log, out, err := scripttest.Run(t, `export SITE="$PWD/testdata/site-min.yaml"; bash ./builder.sh larkmere-mutual llm-mini`, nil, nil)
	if scripttest.ExitCode(err) != 1 || !strings.Contains(out, "cloud other has no deploy/other/hooks.sh") || len(log) != 0 {
		t.Errorf("want exit 1 naming deploy/other/hooks.sh and no calls, got %v %q %v", err, out, log)
	}
}

// The scripts in deploy/lib run on every cloud, so no line of them, comments
// aside, names Azure: what is Azure's is in deploy/azure (hooks.sh).
func TestSiteValuesHasNoAzureText(t *testing.T) {
	files, err := filepath.Glob("*.sh")
	if err != nil || len(files) == 0 {
		t.Fatalf("no scripts: %v", err)
	}
	azure := regexp.MustCompile(`(?i)azure`)
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(fh)
		for n := 1; sc.Scan(); n++ {
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "#") {
				continue
			}
			if azure.MatchString(line) {
				t.Errorf("%s:%d names Azure: %s", f, n, line)
			}
		}
		fh.Close()
	}
}
