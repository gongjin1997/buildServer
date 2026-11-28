package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSecurityValuesThatDisableProtectionFallBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	body := "database:\n  url: postgres://x\nserver:\n  session_cookie: swr_session\nsecurity:\n  lock_minutes: 0\n  max_login_failures: 0\n  session_hours: 9000\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUILDER_DATABASE_URL", "postgres://x")
	t.Setenv("BUILDER_SECURE_COOKIE", "maybe")
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Security.LockMinutes != 15 || c.Security.MaxLoginFailures != 5 || c.Security.SessionHours != 8 {
		t.Fatalf("zero lockout values must not switch brute-force protection off: %+v", c.Security)
	}
	if c.Server.SessionCookie != "swr_v4_session" || c.Server.SecureCookie {
		t.Fatalf("cookie settings: %q secure=%v", c.Server.SessionCookie, c.Server.SecureCookie)
	}
}
