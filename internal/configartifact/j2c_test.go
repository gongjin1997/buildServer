package configartifact

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildJ2CBundleRoundTripAES256AndSM4(t *testing.T) {
	secrets := map[string]string{
		"DB_PASSWORD":    "s3cr3t-gauss-pwd!",
		"REDIS_PASSWORD": "redis-pass-2026",
		"OBS_SK":         "obs-secret-key-xyz",
	}
	for _, tc := range []struct {
		algo   J2CAlgorithm
		prefix string
	}{
		{J2CAlgoAES256GCM, "20~A2~"},
		{J2CAlgoSM4GCM, "20~SM4~"},
	} {
		bundle, err := BuildJ2CBundle(secrets, tc.algo, nil)
		if err != nil {
			t.Fatalf("algo %s failed: %v", tc.algo, err)
		}
		if bundle.RootKeyFiles["1.key"] == "" || bundle.RootKeyFiles["2.key"] == "" {
			t.Fatalf("missing rootkey files for %s", tc.algo)
		}
		// Verify double-Base64 decoding matches ConfigCenterJSON
		b1, err := base64.StdEncoding.DecodeString(bundle.ConfigCenterDoubleB64)
		if err != nil {
			t.Fatalf("outer b64 failed: %v", err)
		}
		b2, err := base64.StdEncoding.DecodeString(string(b1))
		if err != nil {
			t.Fatalf("inner b64 failed: %v", err)
		}
		if string(b2) != bundle.ConfigCenterJSON {
			t.Fatalf("double b64 payload mismatch")
		}
		var env J2CEnvelope
		if err := json.Unmarshal(b2, &env); err != nil {
			t.Fatalf("unmarshal envelope failed: %v", err)
		}
		if len(env.J2C) != len(secrets) {
			t.Fatalf("expected %d entries, got %d", len(secrets), len(env.J2C))
		}
		for _, entry := range env.J2C {
			if !strings.HasPrefix(entry.Value, tc.prefix) {
				t.Fatalf("expected prefix %s, got %s", tc.prefix, entry.Value)
			}
			plain, err := DecryptJ2CValue(entry.Value, bundle.Keys)
			if err != nil {
				t.Fatalf("decrypt %s (%s) failed: %v", entry.Key, tc.algo, err)
			}
			if plain != secrets[entry.Key] {
				t.Fatalf("plaintext mismatch for %s: got %q want %q", entry.Key, plain, secrets[entry.Key])
			}
		}
	}
}
