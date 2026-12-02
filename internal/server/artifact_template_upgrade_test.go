package server

import (
	"context"
	"testing"

	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/store"
)

// The platform template is derived from the properties every live ERP unit shares. An install that still holds the
// former two-line placeholder gets it on startup; a template an administrator edited stays as it is.
func TestPlatformArtifactTemplateReplacesUntouchedPlaceholder(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	store := func(files map[string][]byte) {
		t.Helper()
		pack, err := configartifact.FromFiles(files, "template")
		if err != nil {
			t.Fatal(err)
		}
		cipher, err := s.Box.Encrypt(storeJSON(pack))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.DB.Exec(ctx, "UPDATE config_artifact_template SET version=1,content_encrypted=$1 WHERE id=1", cipher); err != nil {
			t.Fatal(err)
		}
	}
	current := func() (*configartifact.Package, int64) {
		t.Helper()
		row, err := s.DB.One(ctx, "SELECT version,content_encrypted FROM config_artifact_template WHERE id=1")
		if err != nil {
			t.Fatal(err)
		}
		pack, err := s.decodeDraftPack(row["content_encrypted"])
		if err != nil {
			t.Fatal(err)
		}
		return pack, storeInt(row["version"])
	}
	fresh, _ := current()
	if fresh.Global["management.server.port"] != "9080" || fresh.Global["iam.account"] != "${IAM_OP_ACCOUNT}" || fresh.Secret["iam.secret"] != "${IAM_OP_SECRET}" {
		t.Fatalf("a new install starts from the shared ERP properties: %v / %v", len(fresh.Global), fresh.Secret)
	}
	for key, value := range fresh.Global {
		if len(value) > 0 && (value == "${j2c.iam.account}" || key == "application.subAppId" || key == "redis.host") {
			t.Fatalf("unit-specific or j2c property %s=%s in the platform template", key, value)
		}
	}
	store(placeholderArtifactTemplate)
	if err := s.seedArtifactTemplate(ctx); err != nil {
		t.Fatal(err)
	}
	upgraded, version := current()
	if version != 2 || upgraded.Global["management.server.port"] != "9080" {
		t.Fatalf("the untouched placeholder must be replaced: version %d, %d keys", version, len(upgraded.Global))
	}
	edited := map[string][]byte{"config_global": []byte("server.port=${SERVER_PORT:8080}\nlogging.level.root=debug\n")}
	store(edited)
	if err := s.seedArtifactTemplate(ctx); err != nil {
		t.Fatal(err)
	}
	if kept, version := current(); version != 1 || kept.Global["logging.level.root"] != "debug" {
		t.Fatalf("an edited template must stay: version %d %v", version, kept.Global)
	}
}

func storeJSON(v any) string { return store.JSON(v) }
func storeInt(v any) int64   { return store.Int(v) }
