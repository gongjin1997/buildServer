package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRegistryV2FileEnvironmentAndLogin(t *testing.T) {
	const derived = "e3758479ddcfdb4b5f25b8f061ad6fa38049469e6838086320d9ab87ecec6c91"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "registry.pem"), []byte("test certificate"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(file, []byte("registry:\n  address: registry.example/\n  project: site\n  ak: example-access\n  sk: example-secret\n  insecure: true\n  ca_file: registry.pem\n  timeout: 1.5\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUILDER_DATABASE_URL", "postgres://localhost/sample")
	c, err := Load(file)
	if err != nil || c.Registry.Username != "site@example-access" || c.Registry.Password != derived || c.Registry.Insecure || !c.Registry.InsecureSkipTLSVerify || c.Registry.RequestTimeout() != 1500*time.Millisecond || c.Registry.CAPEM != "test certificate" {
		t.Fatal("v2 仓库配置未正确转换", err)
	}
	t.Setenv("SWR_USERNAME", "docker-user")
	t.Setenv("SWR_PASSWORD", "explicit-password")
	t.Setenv("SWR_ADDRESS", "http://localhost:5000")
	t.Setenv("SWR_ORGANIZATION", "other")
	c, err = Load(file)
	if err != nil || c.Registry.Username != "docker-user" || c.Registry.Password != "explicit-password" || c.Registry.Organization != "other" || !strings.HasPrefix(c.Registry.Server, "http://") {
		t.Fatal("显式 Docker 配置未生效", err)
	}
	if _, _, _, err = RegistryLogin("", "", "", "example-access", ""); err == nil {
		t.Fatal("不完整的 AK/SK 应被拒绝")
	}
}
