package configartifact

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"slices"
	"strings"

	"github.com/tjfoc/gmsm/sm3"
	"github.com/tjfoc/gmsm/sm4"
)

// XACLog4j2StdXML is the XAC standard Log4j2 configuration template mounted to /app/config/log4j2-std.xml
// in xac-v2-j2c mode (rolling file under /applog + stdout console appender).
const XACLog4j2StdXML = `<?xml version="1.0" encoding="UTF-8"?>
<Configuration status="WARN" monitorInterval="30">
    <Properties>
        <Property name="LOG_HOME">${sys:LOG_HOME:-/applog}</Property>
        <Property name="APP_NAME">${env:pcloud_subapp_name:-application}</Property>
        <Property name="LOG_PATTERN">%d{yyyy-MM-dd HH:mm:ss.SSS} [%t] %-5level %logger{36} - %msg%n</Property>
    </Properties>
    <Appenders>
        <Console name="Console" target="SYSTEM_OUT">
            <PatternLayout pattern="${LOG_PATTERN}"/>
        </Console>
        <RollingFile name="AppFile" fileName="${LOG_HOME}/${APP_NAME}.log"
                     filePattern="${LOG_HOME}/${APP_NAME}-%d{yyyy-MM-dd}-%i.log.gz">
            <PatternLayout pattern="${LOG_PATTERN}"/>
            <Policies>
                <TimeBasedTriggeringPolicy interval="1" modulate="true"/>
                <SizeBasedTriggeringPolicy size="100 MB"/>
            </Policies>
            <DefaultRolloverStrategy max="7"/>
        </RollingFile>
        <RollingFile name="ErrorFile" fileName="${LOG_HOME}/${APP_NAME}-error.log"
                     filePattern="${LOG_HOME}/${APP_NAME}-error-%d{yyyy-MM-dd}-%i.log.gz">
            <ThresholdFilter level="ERROR" onMatch="ACCEPT" onMismatch="DENY"/>
            <PatternLayout pattern="${LOG_PATTERN}"/>
            <Policies>
                <TimeBasedTriggeringPolicy interval="1" modulate="true"/>
                <SizeBasedTriggeringPolicy size="50 MB"/>
            </Policies>
            <DefaultRolloverStrategy max="7"/>
        </RollingFile>
    </Appenders>
    <Loggers>
        <Root level="${env:LOG_LEVEL:-INFO}">
            <AppenderRef ref="Console"/>
            <AppenderRef ref="AppFile"/>
            <AppenderRef ref="ErrorFile"/>
        </Root>
    </Loggers>
</Configuration>
`

// J2CAlgorithm selects the symmetric cipher used for XAC V2 J2C secret envelope encryption.
type J2CAlgorithm string

const (
	J2CAlgoAES256GCM J2CAlgorithm = "A2"  // 20~A2~ (AES-256-GCM + PBKDF2-HMAC-SHA256)
	J2CAlgoSM4GCM    J2CAlgorithm = "SM4" // 20~SM4~ (SM4-GCM + PBKDF2-HMAC-SM3)
)

// J2CKeyMaterial holds the 5 ephemeral random 32-character components generated per release
// and projected into {du}-certs-secret (rootkey files 1.key / 2.key + work keys).
type J2CKeyMaterial struct {
	RootKey1 string
	RootKey2 string
	WorkKey1 string
	WorkKey2 string
	Salt     string
}

// J2CEntry is one key/value record inside the {"j2c":[...]} JSON envelope.
type J2CEntry struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// J2CEnvelope is the outer JSON structure written into {du}-configcenter Secret.
type J2CEnvelope struct {
	J2C []J2CEntry `json:"j2c"`
}

// J2CBundle contains both the encrypted {du}-configcenter payload and {du}-certs-secret rootkey files.
type J2CBundle struct {
	Algorithm             J2CAlgorithm
	Keys                  J2CKeyMaterial
	ConfigCenterJSON      string            // Plain JSON {"j2c":[...]}
	ConfigCenterDoubleB64 string            // Base64(Base64(JSON)) matching XAC V2 Secret data encoding
	RootKeyFiles          map[string]string // "1.key", "2.key" -> plaintext key files mounted at /opt/security/rootkeys
}

// GenerateJ2CKeys produces 5 independent 32-hex-char random key parts using r (defaults to crypto/rand.Reader).
func GenerateJ2CKeys(r io.Reader) (J2CKeyMaterial, error) {
	if r == nil {
		r = rand.Reader
	}
	next := func() (string, error) {
		buf := make([]byte, 16)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return hex.EncodeToString(buf), nil
	}
	var k J2CKeyMaterial
	var err error
	if k.RootKey1, err = next(); err != nil {
		return k, err
	}
	if k.RootKey2, err = next(); err != nil {
		return k, err
	}
	if k.WorkKey1, err = next(); err != nil {
		return k, err
	}
	if k.WorkKey2, err = next(); err != nil {
		return k, err
	}
	if k.Salt, err = next(); err != nil {
		return k, err
	}
	return k, nil
}

// pbkdf2Derive implements RFC 2898 PBKDF2 with an arbitrary hash constructor (SHA-256 or SM3).
func pbkdf2Derive(password, salt []byte, iter, keyLen int, h func() hash.Hash) []byte {
	prf := hmac.New(h, password)
	hashLen := prf.Size()
	numBlocks := (keyLen + hashLen - 1) / hashLen
	var buf [4]byte
	dk := make([]byte, 0, numBlocks*hashLen)
	u := make([]byte, hashLen)
	for block := 1; block <= numBlocks; block++ {
		prf.Reset()
		prf.Write(salt)
		buf[0] = byte(block >> 24)
		buf[1] = byte(block >> 16)
		buf[2] = byte(block >> 8)
		buf[3] = byte(block)
		prf.Write(buf[:4])
		dk = prf.Sum(dk)
		t := dk[len(dk)-hashLen:]
		copy(u, t)
		for n := 2; n <= iter; n++ {
			prf.Reset()
			prf.Write(u)
			u = u[:0]
			u = prf.Sum(u)
			for x := range u {
				t[x] ^= u[x]
			}
		}
	}
	return dk[:keyLen]
}

func (k J2CKeyMaterial) deriveCipherKey(algo J2CAlgorithm) ([]byte, error) {
	seed := []byte(k.RootKey1 + ":" + k.RootKey2 + ":" + k.WorkKey1 + ":" + k.WorkKey2)
	salt := []byte(k.Salt)
	const iterations = 10000
	switch algo {
	case J2CAlgoAES256GCM:
		return pbkdf2Derive(seed, salt, iterations, 32, sha256.New), nil
	case J2CAlgoSM4GCM:
		return pbkdf2Derive(seed, salt, iterations, 16, sm3.New), nil
	default:
		return nil, fmt.Errorf("不支持的 J2C 加密算法: %s", algo)
	}
}

func newAEAD(algo J2CAlgorithm, key []byte) (cipher.AEAD, error) {
	switch algo {
	case J2CAlgoAES256GCM:
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		return cipher.NewGCM(block)
	case J2CAlgoSM4GCM:
		block, err := sm4.NewCipher(key)
		if err != nil {
			return nil, err
		}
		return cipher.NewGCM(block)
	default:
		return nil, fmt.Errorf("不支持的 J2C 加密算法: %s", algo)
	}
}

// EncryptJ2CValue encrypts a single plaintext secret using XAC V2 format ("20~A2~<b64(nonce||ct)>" or "20~SM4~<b64(nonce||ct)>").
func EncryptJ2CValue(plaintext string, keys J2CKeyMaterial, algo J2CAlgorithm, r io.Reader) (string, error) {
	if r == nil {
		r = rand.Reader
	}
	derived, err := keys.deriveCipherKey(algo)
	if err != nil {
		return "", err
	}
	aead, err := newAEAD(algo, derived)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(r, nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return fmt.Sprintf("20~%s~%s", algo, base64.StdEncoding.EncodeToString(sealed)), nil
}

// DecryptJ2CValue decrypts a "20~A2~..." or "20~SM4~..." ciphertext produced by EncryptJ2CValue.
func DecryptJ2CValue(encoded string, keys J2CKeyMaterial) (string, error) {
	if !strings.HasPrefix(encoded, "20~") {
		return "", fmt.Errorf("无效的 J2C 密文前缀")
	}
	rest := strings.TrimPrefix(encoded, "20~")
	algoStr, payload, ok := strings.Cut(rest, "~")
	if !ok {
		return "", fmt.Errorf("无效的 J2C 密文格式")
	}
	algo := J2CAlgorithm(algoStr)
	derived, err := keys.deriveCipherKey(algo)
	if err != nil {
		return "", err
	}
	aead, err := newAEAD(algo, derived)
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", fmt.Errorf("J2C 密文 Base64 解码失败: %w", err)
	}
	ns := aead.NonceSize()
	if len(raw) < ns {
		return "", fmt.Errorf("J2C 密文长度不足")
	}
	plain, err := aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("J2C 密文解密校验失败: %w", err)
	}
	return string(plain), nil
}

// BuildJ2CBundle builds the complete XAC V2 J2C Secret envelope and rootkey files for a map of secret key-values.
func BuildJ2CBundle(secrets map[string]string, algo J2CAlgorithm, r io.Reader) (*J2CBundle, error) {
	if algo == "" {
		algo = J2CAlgoAES256GCM
	}
	keys, err := GenerateJ2CKeys(r)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(secrets))
	for k := range secrets {
		names = append(names, k)
	}
	slices.Sort(names)
	env := J2CEnvelope{J2C: make([]J2CEntry, 0, len(names))}
	for _, k := range names {
		enc, err := EncryptJ2CValue(secrets[k], keys, algo, r)
		if err != nil {
			return nil, fmt.Errorf("加密敏感键 %s 失败: %w", k, err)
		}
		env.J2C = append(env.J2C, J2CEntry{Key: k, Value: enc})
	}
	rawJSON, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	firstB64 := base64.StdEncoding.EncodeToString(rawJSON)
	doubleB64 := base64.StdEncoding.EncodeToString([]byte(firstB64))
	return &J2CBundle{
		Algorithm:             algo,
		Keys:                  keys,
		ConfigCenterJSON:      string(rawJSON),
		ConfigCenterDoubleB64: doubleB64,
		RootKeyFiles: map[string]string{
			"1.key": keys.RootKey1 + "\n" + keys.WorkKey1,
			"2.key": keys.RootKey2 + "\n" + keys.WorkKey2 + "\n" + keys.Salt,
		},
	}, nil
}
