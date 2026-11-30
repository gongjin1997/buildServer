// Package security 保持 v2 密码、会话与加密数据的线格式兼容。
package security

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/fernet/fernet-go"
	"golang.org/x/crypto/pbkdf2"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func Random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func HashToken(v string) string { sum := sha256.Sum256([]byte(v)); return hex.EncodeToString(sum[:]) }
func HashPassword(password string) string {
	salt := make([]byte, 16)
	if _, e := rand.Read(salt); e != nil {
		panic(e)
	}
	h := pbkdf2.Key([]byte(password), salt, 200000, 32, sha256.New)
	return fmt.Sprintf("pbkdf2_sha256$200000$%s$%s", base64.RawURLEncoding.EncodeToString(salt), base64.RawURLEncoding.EncodeToString(h))
}
func VerifyPassword(password, stored string) bool {
	p := strings.Split(stored, "$")
	if len(p) != 4 || p[0] != "pbkdf2_sha256" {
		return false
	}
	n, e := strconv.Atoi(p[1])
	if e != nil || n < 1 || n > 2000000 {
		return false
	}
	salt, e := base64.RawURLEncoding.DecodeString(p[2])
	if e != nil {
		return false
	}
	want, e := base64.RawURLEncoding.DecodeString(p[3])
	if e != nil || len(want) != 32 {
		return false
	}
	got := pbkdf2.Key([]byte(password), salt, n, 32, sha256.New)
	return subtle.ConstantTimeCompare(got, want) == 1
}
func PasswordPolicy(p string, min int) error {
	if utf8.RuneCountInString(p) < min || utf8.RuneCountInString(p) > 128 {
		return fmt.Errorf("密码长度必须为 %d–128 位", min)
	}
	letter, digit := false, false
	for _, r := range p {
		letter = letter || unicode.IsLetter(r)
		digit = digit || unicode.IsDigit(r)
	}
	if !letter || !digit {
		return errors.New("密码需要同时包含字母和数字")
	}
	return nil
}

type Box struct {
	key            *fernet.Key
	encKey, macKey []byte
}

func derive(key []byte, label string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(label))
	return h.Sum(nil)
}
func NewBox(key []byte) *Box {
	f := new(fernet.Key)
	copy(f[:], derive(key, "swr-builder/fernet"))
	return &Box{f, derive(key, "swr-builder/enc"), derive(key, "swr-builder/mac")}
}

// Fingerprint identifies the master key without revealing it, so a deployment can detect that it
// started with a different BUILDER_SECRET_KEY or secret.key than the one its database was written with.
func (b *Box) Fingerprint() string {
	return hex.EncodeToString(derive(b.macKey, "swr-builder/key-check"))[:16]
}

func LoadBox(path, env string) (*Box, error) {
	if env != "" {
		if _, err := os.Stat(path); err == nil {
			slog.Warn("同时存在 BUILDER_SECRET_KEY 与 secret.key，以环境变量为准", "path", path)
		}
		k := sha256.Sum256([]byte(env))
		return NewBox(k[:]), nil
	}
	b, e := os.ReadFile(path)
	if e == nil {
		if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o077 != 0 {
			slog.Warn("secret.key 的权限过宽，应为 0600", "path", path, "mode", st.Mode().Perm().String())
		}
		k, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(strings.TrimSpace(string(b)), "="))
		if err != nil || len(k) != 32 {
			return nil, errors.New("secret.key 格式错误，请恢复正确备份")
		}
		return NewBox(k), nil
	}
	if !os.IsNotExist(e) {
		return nil, e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return nil, e
	}
	k := make([]byte, 32)
	if _, e = rand.Read(k); e != nil {
		return nil, e
	}
	tmpPath := path + ".tmp-" + Random(8)
	f, e := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, e
	}
	_, e = f.WriteString(base64.RawURLEncoding.EncodeToString(k))
	se := f.Sync()
	ce := f.Close()
	if e != nil || se != nil || ce != nil {
		_ = os.Remove(tmpPath)
		if e != nil {
			return nil, e
		}
		if se != nil {
			return nil, se
		}
		return nil, ce
	}
	if e = os.Rename(tmpPath, path); e != nil {
		_ = os.Remove(tmpPath)
		return nil, e
	}
	return NewBox(k), nil
}
func (b *Box) Encrypt(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	token, e := fernet.EncryptAndSign([]byte(s), b.key)
	if e != nil {
		return "", e
	}
	return "enc:v2:" + string(token), nil
}

func (b *Box) ReleasePlanToken(plan string) string {
	h := hmac.New(sha256.New, derive(b.macKey, "swr-builder/release-plan"))
	h.Write([]byte(plan))
	return hex.EncodeToString(h.Sum(nil))
}

// BuildMarker 为构建产物生成本平台私有的标记，外部推送无法伪造，用于“结果待核对”时确认仓库中的镜像出自本任务。
func (b *Box) BuildMarker(input string) string {
	h := hmac.New(sha256.New, derive(b.macKey, "swr-builder/build-marker"))
	h.Write([]byte(input))
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// DecryptWithin opens a v2 token that must have been sealed no longer than ttl ago (OLD-SEC-17).
func (b *Box) DecryptWithin(s string, ttl time.Duration) (string, error) {
	if !strings.HasPrefix(s, "enc:v2:") || ttl <= 0 {
		return "", errors.New("令牌格式无效")
	}
	v := fernet.VerifyAndDecrypt([]byte(strings.TrimPrefix(s, "enc:v2:")), ttl, []*fernet.Key{b.key})
	if v == nil || !utf8.Valid(v) {
		return "", errors.New("令牌已过期或无效")
	}
	return string(v), nil
}

func (b *Box) Decrypt(s string) (string, error) {
	if strings.HasPrefix(s, "enc:v2:") {
		v := fernet.VerifyAndDecrypt([]byte(strings.TrimPrefix(s, "enc:v2:")), 0, []*fernet.Key{b.key})
		if v == nil || !utf8.Valid(v) {
			return "", errors.New("无法解密已保存的密钥，请核对主密钥与备份")
		}
		return string(v), nil
	}
	if !strings.HasPrefix(s, "enc:v1:") {
		return s, nil
	}
	raw, e := base64.RawURLEncoding.DecodeString(strings.TrimRight(strings.TrimPrefix(s, "enc:v1:"), "="))
	if e != nil || len(raw) < 48 {
		return "", errors.New("旧密文格式错误")
	}
	payload, tag := raw[:len(raw)-32], raw[len(raw)-32:]
	h := hmac.New(sha256.New, b.macKey)
	h.Write(payload)
	if !hmac.Equal(tag, h.Sum(nil)) {
		return "", errors.New("旧密文校验失败")
	}
	nonce, cipher := payload[:16], payload[16:]
	out := make([]byte, len(cipher))
	for offset, counter := 0, uint64(0); offset < len(cipher); counter++ {
		h = hmac.New(sha256.New, b.encKey)
		h.Write(nonce)
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], counter)
		h.Write(n[:])
		for _, v := range h.Sum(nil) {
			if offset >= len(cipher) {
				break
			}
			out[offset] = cipher[offset] ^ v
			offset++
		}
	}
	if !utf8.Valid(out) {
		return "", errors.New("密文不是有效文本")
	}
	return string(out), nil
}
