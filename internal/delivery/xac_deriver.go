package delivery

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"swr.local/swr-builder/internal/store"
)

// DerivedConfigEntry represents one XAC-style resource-derived parameter.
type DerivedConfigEntry struct {
	Key        string
	Value      string
	Secret     bool
	Ciphertext string // If Secret && already encrypted by Server.Box
	Source     string
}

// BoundResourceInput describes a resolved resource binding (with merged parent/dep attributes) in order.
type BoundResourceInput struct {
	ID     int64
	Type   string
	Name   string
	Alias  string
	Order  int
	Attrs  store.Row // key -> {"value": ..., "secret": bool}
}

// DeriveXACConfig computes XAC-aligned dynamic config keys from ordered service resource bindings
// and unit attributes without overwriting explicitly configured keys.
func DeriveXACConfig(bindings []BoundResourceInput, unitAttrs store.Row, existing map[string]string) []DerivedConfigEntry {
	out := []DerivedConfigEntry{}
	seen := map[string]bool{}
	add := func(e DerivedConfigEntry) {
		if e.Key == "" || seen[e.Key] {
			return
		}
		if e.Secret {
			if e.Value == "" && e.Ciphertext == "" {
				return
			}
		} else if strings.TrimSpace(e.Value) == "" {
			return
		}
		seen[e.Key] = true
		out = append(out, e)
	}
	getStr := func(attrs store.Row, keys ...string) string {
		for _, k := range keys {
			entry := store.Object(attrs[k])
			if entry["value"] != nil && !store.Bool(entry["secret"]) {
				if s := strings.TrimSpace(store.String(entry["value"])); s != "" {
					return s
				}
			}
		}
		return ""
	}
	getSecretCipher := func(attrs store.Row, keys ...string) string {
		for _, k := range keys {
			entry := store.Object(attrs[k])
			if entry["value"] != nil && store.Bool(entry["secret"]) {
				if s := strings.TrimSpace(store.String(entry["value"])); s != "" {
					return s
				}
			}
		}
		return ""
	}

	gaussIndex := 0
	for _, b := range bindings {
		src := fmt.Sprintf("XAC推导 · %s/%s", b.Type, b.Name)
		switch b.Type {
		case "gauss_user", "gauss_schema", "gauss_db", "gauss_cluster":
			servers := getStr(b.Attrs, "servers")
			if servers == "" {
				host := getStr(b.Attrs, "host")
				port := getStr(b.Attrs, "port")
				if host != "" {
					if port != "" {
						servers = host + ":" + port
					} else {
						servers = host + ":5432"
					}
				}
			}
			db := getStr(b.Attrs, "database")
			schema := getStr(b.Attrs, "schema")
			user := getStr(b.Attrs, "user")
			passCipher := getSecretCipher(b.Attrs, "password")
			suffix := ""
			if gaussIndex > 0 {
				suffix = fmt.Sprintf("_%d", gaussIndex)
			}
			if servers != "" {
				if gaussIndex == 0 {
					add(DerivedConfigEntry{Key: "GAUSS_IP_PORT", Value: servers, Source: src})
				}
				if db != "" {
					jdbc := fmt.Sprintf("jdbc:opengauss://%s/%s", servers, db)
					if schema != "" {
						jdbc += "?currentSchema=" + schema
					}
					add(DerivedConfigEntry{Key: "DATASOURCE_URL" + suffix, Value: jdbc, Source: src})
					if gaussIndex == 0 {
						add(DerivedConfigEntry{Key: "GAUSS_URL", Value: jdbc, Source: src})
					}
				}
			}
			if b.Type != "gauss_cluster" {
				if user != "" {
					add(DerivedConfigEntry{Key: "GAUSS_USERNAME" + suffix, Value: user, Source: src})
				}
				if passCipher != "" {
					add(DerivedConfigEntry{Key: "GAUSS_PASSWORD" + suffix, Secret: true, Ciphertext: passCipher, Source: src})
				}
			}
			gaussIndex++

		case "redis":
			servers := getStr(b.Attrs, "servers")
			if servers == "" {
				host := getStr(b.Attrs, "host")
				port := getStr(b.Attrs, "port")
				if host != "" {
					if port != "" {
						servers = host + ":" + port
					} else {
						servers = host + ":6379"
					}
				}
			}
			add(DerivedConfigEntry{Key: "REDIS_URL", Value: servers, Source: src})

		case "kafka", "kafka_app":
			brokers := getStr(b.Attrs, "servers", "brokers")
			add(DerivedConfigEntry{Key: "KAFKA_SERVER", Value: brokers, Source: src})
			if inst := getStr(b.Attrs, "instance_id"); inst != "" {
				add(DerivedConfigEntry{Key: "KAFKA_INSTANCE_ID", Value: inst, Source: src})
			}

		case "etcd":
			urls := getStr(b.Attrs, "urls", "endpoints")
			add(DerivedConfigEntry{Key: "ETCD_URL", Value: urls, Source: src})

		case "mqs":
			servers := getStr(b.Attrs, "servers", "nameserver")
			add(DerivedConfigEntry{Key: "MQS_SERVER", Value: servers, Source: src})
			if dc := getStr(b.Attrs, "destination_dc"); dc != "" {
				add(DerivedConfigEntry{Key: "ERP_MQ_DESTINATIONDC", Value: dc, Source: src})
			}
			if zone := getStr(b.Attrs, "destination_zone"); zone != "" {
				add(DerivedConfigEntry{Key: "ERP_MQ_DESTINATIONZONE", Value: zone, Source: src})
			}

		case "obs":
			if ep := getStr(b.Attrs, "endpoint"); ep != "" {
				add(DerivedConfigEntry{Key: "OBS_ENDPOINT", Value: ep, Source: src})
			}
			if ak := getSecretCipher(b.Attrs, "access_key"); ak != "" {
				add(DerivedConfigEntry{Key: "OBS_AK", Secret: true, Ciphertext: ak, Source: src})
			} else if akPlain := getStr(b.Attrs, "access_key"); akPlain != "" {
				add(DerivedConfigEntry{Key: "OBS_AK", Secret: true, Value: akPlain, Source: src})
			}
			if sk := getSecretCipher(b.Attrs, "secret_key"); sk != "" {
				add(DerivedConfigEntry{Key: "OBS_SK", Secret: true, Ciphertext: sk, Source: src})
			}

		case "iam_endpoint":
			if proj := getStr(b.Attrs, "project"); proj != "" {
				add(DerivedConfigEntry{Key: "PROJECT_ID", Value: proj, Source: src})
			}
			if ent := getStr(b.Attrs, "enterprise"); ent != "" {
				add(DerivedConfigEntry{Key: "IAM_ENTERPRISE", Value: ent, Source: src})
			}
			opAcc := getStr(b.Attrs, "op_account", "account")
			if opAcc == "" {
				opAcc = strings.TrimSpace(store.String(unitAttrs["opAccount"]))
			}
			if opAcc == "" {
				opAcc = strings.TrimSpace(store.String(unitAttrs["appId"]))
			}
			if opAcc != "" {
				add(DerivedConfigEntry{Key: "IAM_ACCOUNT", Value: opAcc, Source: src})
			}
			if sec := getSecretCipher(b.Attrs, "secret"); sec != "" {
				add(DerivedConfigEntry{Key: "IAM_OP_SECRET", Secret: true, Ciphertext: sec, Source: src})
			}
		}
	}

	// Unit attribute derivations
	appID := strings.TrimSpace(store.String(unitAttrs["appId"]))
	serviceCode := strings.TrimSpace(store.String(unitAttrs["serviceCode"]))
	if appID != "" && serviceCode != "" {
		add(DerivedConfigEntry{Key: "serviceCode.to.appId", Value: serviceCode + ":" + appID, Source: "XAC推导 · 部署单元属性"})
	}
	if appID != "" && !seen["IAM_ACCOUNT"] {
		if opAcc := strings.TrimSpace(store.String(unitAttrs["opAccount"])); opAcc != "" {
			add(DerivedConfigEntry{Key: "IAM_ACCOUNT", Value: opAcc, Source: "XAC推导 · opAccount"})
		} else {
			add(DerivedConfigEntry{Key: "IAM_ACCOUNT", Value: appID, Source: "XAC推导 · appId"})
		}
	}

	// SERVER_PORT TLS switch derivation
	if existing != nil {
		if _, hasPort := existing["SERVER_PORT"]; !hasPort {
			if strings.EqualFold(strings.TrimSpace(existing["SERVER_SSL_ENABLED"]), "true") {
				add(DerivedConfigEntry{Key: "SERVER_PORT", Value: "8443", Source: "XAC推导 · SERVER_SSL_ENABLED"})
			}
		}
	}

	return out
}

// ExtractIAMOpSecret resolves an optional JSON secret blob by appId or opAccount (XAC JsonPath semantics).
func ExtractIAMOpSecret(raw, appID, opAccount string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return raw
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return raw
	}
	for _, k := range []string{opAccount, appID, "default"} {
		if k != "" {
			if v, ok := m[k]; ok && v != nil {
				return store.String(v)
			}
		}
	}
	return raw
}

var placeholderExpr = regexp.MustCompile(`\$\{([A-Za-z0-9_.-]+)(?::([^}]*))?\}`)

// ExpandPlaceholders recursively expands ${KEY} and ${KEY:default} across ordinary config entries
// with cycle detection and strict taint protection blocking secret leakage into ordinary values.
// Unknown keys (such as K8s Downward API ${POD_IP} or Spring ${j2c.*}) are preserved verbatim.
func ExpandPlaceholders(ordinary map[string]string, secretKeys map[string]bool) (map[string]string, error) {
	resolved := make(map[string]string, len(ordinary))
	visiting := map[string]bool{}
	var eval func(key string, depth int) (string, error)
	eval = func(key string, depth int) (string, error) {
		if v, ok := resolved[key]; ok {
			return v, nil
		}
		if depth > 16 {
			return "", fmt.Errorf("配置占位符递归层级超过 16 层: %s", key)
		}
		if visiting[key] {
			return "", fmt.Errorf("配置占位符存在循环引用: %s", key)
		}
		raw, ok := ordinary[key]
		if !ok {
			return "", nil
		}
		if !strings.Contains(raw, "${") {
			resolved[key] = raw
			return raw, nil
		}
		visiting[key] = true
		defer delete(visiting, key)
		var evalErr error
		out := placeholderExpr.ReplaceAllStringFunc(raw, func(match string) string {
			if evalErr != nil {
				return match
			}
			parts := placeholderExpr.FindStringSubmatch(match)
			refKey := parts[1]
			hasDefault := strings.Contains(match, ":")
			defVal := ""
			if hasDefault {
				defVal = parts[2]
			}
			if secretKeys[refKey] {
				evalErr = fmt.Errorf("普通配置 %s 禁止引用敏感配置键 %s", key, refKey)
				return match
			}
			if _, exists := ordinary[refKey]; exists {
				v, err := eval(refKey, depth+1)
				if err != nil {
					evalErr = err
					return match
				}
				return v
			}
			if hasDefault {
				return defVal
			}
			// Preserve unresolved runtime / Spring / J2C placeholders verbatim.
			return match
		})
		if evalErr != nil {
			return "", evalErr
		}
		resolved[key] = out
		return out, nil
	}
	for k := range ordinary {
		if _, err := eval(k, 0); err != nil {
			return nil, err
		}
	}
	return resolved, nil
}
