package siteseed

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name string, v any) string {
	t.Helper()
	raw, ok := v.([]byte)
	if !ok {
		var err error
		if raw, err = json.Marshal(v); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func manifest(digest string) map[string]any {
	value := "broker-a:9092"
	return map[string]any{"format": Format, "name": "site-a", "environments": []any{map[string]any{
		"code": "SIT", "name": "集成测试", "tier": "dev", "cluster": "开发集群",
		"baseline": map[string]any{"file": "baseline-sit.json", "sha256": digest},
		"shared": []any{
			map[string]any{"key": "KAFKA_SERVER", "file": GlobalFile, "value": value},
			map[string]any{"key": "KEYSTORE_PASSWORD", "file": GlobalFile, "secret": true},
			map[string]any{"key": "TLS_ENABLE", "value": "true"},
		},
		"projects": []any{map[string]any{"project": "p-a", "shared": []any{map[string]any{"key": "IAM_ACCOUNT", "file": GlobalFile, "value": "op_a"}}}},
		"slots":    map[string]any{"redis": "redis-a"},
	}}}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if b, err := Load(dir); b != nil || err != nil {
		t.Fatalf("a directory without a manifest must be skipped: %v %v", b, err)
	}
	digest := write(t, dir, "baseline-sit.json", []byte(`{"format":"swr-cce-baseline-input-v1"}`))
	write(t, dir, Manifest, manifest(digest))
	b, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := b.Environments[0]
	if len(b.Digest) != 64 || e.Code != "SIT" || len(e.Shared) != 3 || e.Shared[2].File != "" || e.Shared[1].Value != nil || !e.Shared[1].Secret || e.Projects[0].Shared[0].Key != "IAM_ACCOUNT" || e.Slots["redis"] != "redis-a" {
		t.Fatalf("unexpected bundle: %+v", b)
	}
	if raw, err := b.BaselineInput(e); err != nil || !strings.Contains(string(raw), "swr-cce-baseline-input-v1") {
		t.Fatalf("baseline input: %s %v", raw, err)
	}
	write(t, dir, "baseline-sit.json", []byte(`{"format":"changed"}`))
	if _, err := b.BaselineInput(e); err == nil {
		t.Fatal("a changed snapshot must not pass the digest check")
	}
}

func TestLoadRejectsUnsafeBundles(t *testing.T) {
	cases := map[string]func(m map[string]any){
		"format":        func(m map[string]any) { m["format"] = "other" },
		"tier":          func(m map[string]any) { env(m)["tier"] = "staging" },
		"code":          func(m map[string]any) { env(m)["code"] = "a b" },
		"baseline path": func(m map[string]any) { env(m)["baseline"].(map[string]any)["file"] = "../x.json" },
		"secret value":  func(m map[string]any) { env(m)["shared"].([]any)[1].(map[string]any)["value"] = "plain" },
		"missing value": func(m map[string]any) { delete(env(m)["shared"].([]any)[0].(map[string]any), "value") },
		"file": func(m map[string]any) {
			env(m)["shared"].([]any)[0].(map[string]any)["file"] = "application.properties"
		},
		"duplicate key": func(m map[string]any) {
			env(m)["shared"] = append(env(m)["shared"].([]any), env(m)["shared"].([]any)[0])
		},
		"project":          func(m map[string]any) { env(m)["projects"].([]any)[0].(map[string]any)["project"] = "P A" },
		"slot requirement": func(m map[string]any) { env(m)["slots"] = map[string]any{"Redis Cluster": "x"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			m := manifest(strings.Repeat("0", 64))
			mutate(m)
			write(t, dir, Manifest, m)
			if b, err := Load(dir); err == nil {
				t.Fatalf("expected a validation error, got %+v", b)
			}
		})
	}
}

func env(m map[string]any) map[string]any { return m["environments"].([]any)[0].(map[string]any) }
