package azure

import (
	"regexp"
	"strings"
	"testing"
)

var (
	redisPasswordRe = regexp.MustCompile(`(?m)^  password: "([^"]*)"$`)
	redisURLRe      = regexp.MustCompile(`(?m)^  url: "([^"]*)"$`)
)

// Each tenant gets its own Redis with a password, so one tenant's agents
// can't read another's conversations, and none use the shared demo-redis.
func TestWorkspaceChartRedis(t *testing.T) {
	d := docs(mustTemplate(t, baseSets()...))

	sec, ok := d["Secret/workspace-redis"]
	if !ok {
		t.Fatalf("missing Secret/workspace-redis; have %v", keys(d))
	}
	if !strings.Contains(sec, "namespace: larkmere-mutual") {
		t.Errorf("Secret not in the tenant namespace:\n%s", sec)
	}
	// Kept on uninstall: a release that drops the template, or an uninstall
	// and reinstall, must not hand Redis a new password while the operator's
	// pods still hold the old one (WRONGPASS).
	if !strings.Contains(sec, "helm.sh/resource-policy: keep") {
		t.Errorf("Secret must carry helm.sh/resource-policy: keep:\n%s", sec)
	}
	pw := redisPasswordRe.FindStringSubmatch(sec)
	if pw == nil || len(pw[1]) != 32 {
		t.Fatalf("want a 32-character password:\n%s", sec)
	}
	url := redisURLRe.FindStringSubmatch(sec)
	want := "redis://:" + pw[1] + "@workspace-redis.larkmere-mutual.svc.cluster.local:6379"
	if url == nil || url[1] != want {
		t.Errorf("url: want %q, got %v", want, url)
	}

	dep, ok := d["Deployment/workspace-redis"]
	if !ok {
		t.Fatalf("missing Deployment/workspace-redis")
	}
	for _, s := range []string{`"--requirepass"`, "readOnlyRootFilesystem: true", "runAsNonRoot: true"} {
		if !strings.Contains(dep, s) {
			t.Errorf("Deployment lacks %s:\n%s", s, dep)
		}
	}
	if _, ok := d["Service/workspace-redis"]; !ok {
		t.Error("missing Service/workspace-redis")
	}
	if cm := d["ConfigMap/omnia-workspace"]; !strings.Contains(cm, "redisSecret: workspace-redis") {
		t.Errorf("ConfigMap must name the Redis Secret:\n%s", cm)
	}
}

func TestWorkspaceChartRedisOff(t *testing.T) {
	out := mustTemplate(t, baseSets("redis.enabled=false")...)
	if strings.Contains(out, "workspace-redis") {
		t.Errorf("redis.enabled=false still renders workspace-redis:\n%s", out)
	}
}
