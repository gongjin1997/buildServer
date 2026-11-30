package security

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestV2Interoperability(t *testing.T) {
	b, e := os.ReadFile("../../testdata/security-v2.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture map[string]string
	if e = json.Unmarshal(b, &fixture); e != nil {
		t.Fatal(e)
	}
	key, _ := hex.DecodeString(fixture["key_hex"])
	box := NewBox(key)
	got, e := box.Decrypt(fixture["ciphertext"])
	if e != nil || got != fixture["plaintext"] {
		t.Fatalf("v2 密文不兼容: %q %v", got, e)
	}
	if !VerifyPassword(fixture["password"], fixture["password_hash"]) {
		t.Fatal("v2 密码不兼容")
	}
	if VerifyPassword(strings.TrimSpace(fixture["password"]), fixture["password_hash"]) {
		t.Fatal("密码被错误裁剪")
	}
	if _, e = NewBox(make([]byte, 32)).Decrypt(fixture["ciphertext"]); e == nil {
		t.Fatal("错误主密钥应被拒绝")
	}
}
func TestBoxDoesNotReplaceInvalidKey(t *testing.T) {
	path := t.TempDir() + "/secret.key"
	os.WriteFile(path, []byte("invalid"), 0600)
	if _, e := LoadBox(path, ""); e == nil {
		t.Fatal("无效密钥必须拒绝")
	}
	got, _ := os.ReadFile(path)
	if string(got) != "invalid" {
		t.Fatal("不能覆盖旧密钥")
	}
}

func TestDecryptWithinRejectsExpiredTokens(t *testing.T) {
	box := NewBox([]byte(strings.Repeat("k", 32)))
	token, err := box.Encrypt("payload")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := box.DecryptWithin(token, time.Hour); err != nil || v != "payload" {
		t.Fatalf("fresh token: %q %v", v, err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := box.DecryptWithin(token, time.Millisecond); err == nil {
		t.Fatal("an old token is refused")
	}
}
