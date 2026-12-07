package azure

import (
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"

	"github.com/AltairaLabs/omnia-demo/deploy/scripttest"

	"gopkg.in/yaml.v3"
)

const demoChart = "../../charts/omnia-demo"

// renderDemoChart renders the omnia-demo chart with the given --set-string
// values and returns its documents by "Kind/name". helm only renders here.
func renderDemoChart(t *testing.T, sets ...string) (map[string]map[string]any, string) {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	args := []string{"template", "memtest", demoChart, "--set-string", "namespace=memtest"}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	out, err := exec.Command("helm", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return decodeDocs(t, string(out)), string(out)
}

func decodeDocs(t *testing.T, s string) map[string]map[string]any {
	t.Helper()
	m := map[string]map[string]any{}
	dec := yaml.NewDecoder(strings.NewReader(s))
	for {
		var d map[string]any
		err := dec.Decode(&d)
		if err == io.EOF {
			return m
		}
		if err != nil {
			t.Fatalf("render is not YAML: %v", err)
		}
		if d == nil {
			continue
		}
		md, _ := d["metadata"].(map[string]any)
		m[docKey(d["kind"], md["name"])] = d
	}
}

func docKey(kind, name any) string {
	return strings.TrimSpace(strings.Join([]string{asString(kind), asString(name)}, "/"))
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

// at walks nested maps and slices by key or index.
func at(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			s, _ := v.([]any)
			if k >= len(s) {
				return nil
			}
			v = s[k]
		}
	}
	return v
}

var memorySets = []string{
	"memory.enabled=true",
	"memory.intranet.site=larkmere-mutual",
	// Still emitted by deploy/lib/site-values.sh until the cloud memory hook
	// goes; the chart ignores them.
	"memory.blob.accountURL=https://stexample.blob.core.windows.net",
	"memory.blob.container=larkmere-mutual-documents",
}

func TestMemoryCronJobSpec(t *testing.T) {
	docs, _ := renderDemoChart(t, memorySets...)
	cj := docs["CronJob/memory-ingest"]
	if cj == nil {
		t.Fatalf("no CronJob/memory-ingest; got %v", keysOf(docs))
	}
	if got := at(cj, "spec", "schedule"); got != "0 * * * *" {
		t.Errorf("default schedule = %v", got)
	}
	if got := at(cj, "spec", "concurrencyPolicy"); got != "Forbid" {
		t.Errorf("concurrencyPolicy = %v", got)
	}
	pod := at(cj, "spec", "jobTemplate", "spec", "template")
	if got := at(pod, "metadata", "labels", "app.kubernetes.io/name"); got != "memory-ingest" {
		t.Errorf("pod name label = %v", got)
	}
	if got := at(pod, "spec", "serviceAccountName"); got != "memory-ingest" {
		t.Errorf("serviceAccountName = %v", got)
	}
	env := map[string]string{}
	for _, e := range at(pod, "spec", "containers", 0, "env").([]any) {
		env[asString(at(e, "name"))] = asString(at(e, "value"))
	}
	for k, want := range map[string]string{
		"CRAWL_START_URL":       "http://intranet.memtest.svc:8080/docs/",
		"CRAWL_MAX_PAGES":       "500",
		"MEMORY_SOURCE":         "intranet",
		"WAIT_EMBEDDED_TIMEOUT": "10m",
		"WORKSPACE_ID":          "memtest",
	} {
		if env[k] != want {
			t.Errorf("env %s = %q, want %q", k, env[k], want)
		}
	}
	if env["MEMORY_API_URL"] == "" {
		t.Error("MEMORY_API_URL is empty")
	}
	if env["MEMORY_TOKEN_PATH"] == "" {
		t.Error("MEMORY_TOKEN_PATH is empty: serviceAuth is on by default")
	}
	for k := range env {
		if strings.HasPrefix(k, "S3_") || strings.HasPrefix(k, "AWS_") || strings.HasPrefix(k, "BLOB_") || k == "SOURCE_DIR" {
			t.Errorf("env %s: the S3, Blob and directory paths are gone", k)
		}
	}
	sa := docs["ServiceAccount/memory-ingest"]
	if sa == nil {
		t.Fatalf("no ServiceAccount/memory-ingest; got %v", keysOf(docs))
	}
	if at(sa, "metadata", "annotations") != nil {
		t.Errorf("SA carries annotations: %v", at(sa, "metadata", "annotations"))
	}
}

func TestIntranetResources(t *testing.T) {
	docs, out := renderDemoChart(t, memorySets...)
	for _, k := range []string{"Deployment/intranet", "Service/intranet", "PersistentVolumeClaim/intranet-pages", "NetworkPolicy/intranet"} {
		if docs[k] == nil {
			t.Errorf("no %s; got %v", k, keysOf(docs))
		}
	}
	dep := docs["Deployment/intranet"]
	pod := at(dep, "spec", "template", "spec")
	c := at(pod, "containers", 0)
	var args []string
	for _, a := range at(c, "args").([]any) {
		args = append(args, asString(a))
	}
	if got := strings.Join(args, " "); got != "--intranet --site larkmere-mutual --intranet-store /var/lib/intranet" {
		t.Errorf("args = %q", got)
	}
	if got := at(c, "readinessProbe", "httpGet", "path"); got != "/healthz" {
		t.Errorf("readiness path = %v", got)
	}
	if got := at(c, "securityContext", "readOnlyRootFilesystem"); got != true {
		t.Errorf("readOnlyRootFilesystem = %v", got)
	}
	if got := at(pod, "securityContext", "fsGroup"); got != 65532 {
		t.Errorf("fsGroup = %v: the PVC is not writable by uid 65532", got)
	}
	if got := at(c, "volumeMounts", 0, "mountPath"); got != "/var/lib/intranet" {
		t.Errorf("mountPath = %v", got)
	}
	if got := at(c, "image"); !strings.HasPrefix(asString(got), "ghcr.io/altairalabs/omnia-demo-sites:") {
		t.Errorf("image = %v", got)
	}
	pvc := docs["PersistentVolumeClaim/intranet-pages"]
	if got := at(pvc, "spec", "resources", "requests", "storage"); got != "64Mi" {
		t.Errorf("storage = %v", got)
	}
	if got := at(pvc, "spec", "accessModes", 0); got != "ReadWriteOnce" {
		t.Errorf("accessModes = %v", got)
	}
	if got := at(docs["Service/intranet"], "spec", "ports", 0, "port"); got != 8080 {
		t.Errorf("service port = %v", got)
	}
	// The only ingress: memory-ingest pods, TCP 8080.
	np := docs["NetworkPolicy/intranet"]
	ing := at(np, "spec", "ingress").([]any)
	if len(ing) != 1 {
		t.Fatalf("ingress rules = %d, want 1", len(ing))
	}
	from := at(ing[0], "from").([]any)
	if len(from) != 1 {
		t.Fatalf("from peers = %d, want 1", len(from))
	}
	if got := at(from[0], "podSelector", "matchLabels", "app.kubernetes.io/name"); got != "memory-ingest" {
		t.Errorf("peer = %v", from[0])
	}
	if at(from[0], "namespaceSelector") != nil || at(from[0], "ipBlock") != nil {
		t.Errorf("peer widens beyond the namespace's memory-ingest pods: %v", from[0])
	}
	if got := at(ing[0], "ports", 0, "port"); got != 8080 {
		t.Errorf("port = %v", got)
	}
	// Never served outside the namespace.
	for key, d := range docs {
		if strings.HasPrefix(key, "HTTPRoute/") && strings.Contains(fmt.Sprint(d), "intranet") {
			t.Errorf("%s routes to the intranet", key)
		}
	}
	if strings.Contains(out, "BLOB_") {
		t.Error("render still mentions BLOB_")
	}
}

func TestIntranetImageFollowsImagesOverride(t *testing.T) {
	docs, _ := renderDemoChart(t, append([]string{"images.registry=reg.example/x", "images.tag=v9"}, memorySets...)...)
	if got := at(docs["Deployment/intranet"], "spec", "template", "spec", "containers", 0, "image"); got != "reg.example/x/omnia-demo-sites:v9" {
		t.Errorf("image = %v", got)
	}
}

func TestMemoryCronJobScheduleOverride(t *testing.T) {
	docs, _ := renderDemoChart(t, append([]string{"memory.schedule=*/15 * * * *"}, memorySets...)...)
	if got := at(docs["CronJob/memory-ingest"], "spec", "schedule"); got != "*/15 * * * *" {
		t.Errorf("schedule = %v", got)
	}
}

// Review Focus 5: nothing ingests on upgrade, so no ingest resource is a Helm
// hook, and the old hook Job is gone.
func TestMemoryIngestHasNoHelmHook(t *testing.T) {
	docs, out := renderDemoChart(t, memorySets...)
	for key, d := range docs {
		if !strings.Contains(key, "memory-ingest") {
			continue
		}
		if got := at(d, "metadata", "annotations", "helm.sh/hook"); got != nil {
			t.Errorf("%s carries helm.sh/hook %v", key, got)
		}
	}
	if _, ok := docs["Job/omnia-demo-memory-ingest"]; ok {
		t.Error("the hook Job omnia-demo-memory-ingest still renders")
	}
	for _, gone := range []string{"memory-s3", "omnia-demo-memory-fixtures", "versitygw"} {
		if strings.Contains(out, gone) {
			t.Errorf("render still mentions %q", gone)
		}
	}
}

// Review Focus 4: memory is optional.
func TestMemoryOffRendersNoIngest(t *testing.T) {
	docs, _ := renderDemoChart(t, "memory.enabled=false")
	for key := range docs {
		if strings.Contains(key, "memory-ingest") || strings.Contains(key, "intranet") {
			t.Errorf("memory off still renders %s", key)
		}
	}
}

func TestMemoryOnWithoutSiteFailsLoudly(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	out, err := exec.Command("helm", "template", "memtest", demoChart,
		"--set-string", "namespace=memtest", "--set", "memory.enabled=true").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "memory.intranet.site") {
		t.Errorf("want a failure naming memory.intranet.site, got %v\n%s", err, out)
	}
}

func keysOf(m map[string]map[string]any) []string {
	var k []string
	for key := range m {
		k = append(k, key)
	}
	return k
}

// Azure's cloud_memory_values: the documents are in the Blob container
// <tenant>-documents of the site's azure.memory.storageAccount.
func TestSiteValuesMemoryBlock(t *testing.T) {
	for _, tenant := range []string{"larkmere-mutual", "wrenmoor-energy"} {
		out, err := siteValues(t, "testdata/site-full.yaml", tenant)
		if err != nil {
			t.Fatal(err, out)
		}
		for _, want := range []string{
			"accountURL: https://stdocs.blob.core.windows.net",
			"container: " + tenant + "-documents",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("%s overlay lacks %q:\n%s", tenant, want, out)
			}
		}
		if strings.Contains(out, "enabled: false") {
			t.Errorf("%s: memory stays on with a memory block:\n%s", tenant, out)
		}
	}
}

// Without an azure.memory block, Azure's cloud_memory_values turns memory off.
func TestSiteValuesWithoutMemoryBlockTurnsMemoryOff(t *testing.T) {
	for _, tenant := range []string{"larkmere-mutual", "wrenmoor-energy"} {
		_, out, err := scripttest.Run(t, `d="$(mktemp -d)"; yq e 'del(.azure.memory)' "$PWD/testdata/site-full.yaml" > "$d/site.yaml"
export SITE="$d/site.yaml"; bash ../lib/site-values.sh `+tenant, nil, nil)
		if err != nil {
			t.Fatal(err, out)
		}
		if !strings.Contains(out, "memory:") || !strings.Contains(out, "enabled: false") ||
			strings.Contains(out, "blob") {
			t.Errorf("%s: want memory.enabled false and no blob values:\n%s", tenant, out)
		}
	}
}
