package delivery

import (
	"encoding/json"
	"fmt"
	"strings"

	"swr.local/swr-builder/internal/store"
)

// DerivedConfigEntry represents one resource-derived parameter.
type DerivedConfigEntry struct {
	Key        string
	Value      string
	Secret     bool
	Ciphertext string // If Secret && already encrypted by Server.Box
	Source     string
}

// BoundResourceInput describes a resolved resource binding (with merged parent/dep attributes) in order.
type BoundResourceInput struct {
	ID    int64
	Type  string
	Name  string
	Alias string
	Order int
	Attrs store.Row // key -> {"value": ..., "secret": bool}
	// Ancestors are the parents and dependencies whose attributes Attrs merges (a schema's database, cluster and user).
	Ancestors []int64
}

// DeriveResourceConfig computes the dynamic config keys of ordered service resource bindings
// and unit attributes without overwriting explicitly configured keys.
func DeriveResourceConfig(bindings []BoundResourceInput, unitAttrs store.Row, existing map[string]string) []DerivedConfigEntry {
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

	hostPort := func(attrs store.Row, port string) string {
		if servers := getStr(attrs, "servers"); servers != "" {
			return servers
		}
		if host := getStr(attrs, "host"); host != "" {
			if p := getStr(attrs, "port"); p != "" {
				port = p
			}
			return host + ":" + port
		}
		return ""
	}
	// Keys and sources follow the reference platform's ConfigValue handlers and HistoryConfigAdapter
	// (DEPRECATED_KEY_TO_RESOURCE_ATTR_MAP / DEPRECATED_KEY_TO_DU_ATTR_MAP).
	// One datasource per database binding that no other database binding builds on: a schema bound with its database
	// and user is one datasource, not three. A Gauss 集群 only supplies the servers, unless it is the only database binding.
	gaussFamily := func(t string) bool {
		return t == "gauss_user" || t == "gauss_schema" || t == "gauss_db" || t == "gauss_cluster"
	}
	inner, clusterServers, others := map[int64]bool{}, "", false
	for _, b := range bindings {
		if b.Type == "gauss_cluster" {
			if clusterServers == "" {
				clusterServers = hostPort(b.Attrs, "5432")
			}
			continue
		}
		if gaussFamily(b.Type) {
			others = true
			for _, id := range b.Ancestors {
				inner[id] = true
			}
		}
	}
	gaussIndex := 0
	for _, b := range bindings {
		src := fmt.Sprintf("资源推导 · %s/%s", b.Type, b.Name)
		switch b.Type {
		case "gauss_user", "gauss_schema", "gauss_db", "gauss_cluster":
			if b.Type == "gauss_cluster" && others || b.Type != "gauss_cluster" && inner[b.ID] {
				continue
			}
			servers := hostPort(b.Attrs, "5432")
			if servers == "" || strings.HasPrefix(servers, ":") {
				servers = clusterServers
			}
			db := getStr(b.Attrs, "database")
			schema := getStr(b.Attrs, "schema")
			user := getStr(b.Attrs, "user")
			passCipher := getSecretCipher(b.Attrs, "password")
			// START_WITH keys: the first binding is unsuffixed, later ones are _1, _2 … in binding order.
			suffix := ""
			if gaussIndex > 0 {
				suffix = fmt.Sprintf("_%d", gaussIndex)
			}
			if servers != "" {
				if gaussIndex == 0 {
					add(DerivedConfigEntry{Key: "GAUSS_IP_PORT", Value: servers, Source: src})
				}
				if db != "" {
					if gaussIndex == 0 {
						add(DerivedConfigEntry{Key: "GAUSS_URL", Value: fmt.Sprintf("jdbc:opengauss://%s/%s", servers, db), Source: src})
					}
					jdbc := fmt.Sprintf("jdbc:opengauss://%s/%s", servers, db)
					if schema != "" {
						jdbc += "?currentSchema=" + schema
					}
					add(DerivedConfigEntry{Key: "DATASOURCE_URL" + suffix, Value: jdbc, Source: src})
				}
			}
			if b.Type != "gauss_cluster" {
				if user != "" {
					add(DerivedConfigEntry{Key: "GAUSS_USERNAME" + suffix, Value: user, Source: src})
					if gaussIndex == 0 {
						add(DerivedConfigEntry{Key: "DATASOURCE_USERNAME", Value: user, Source: src})
					}
				}
				if passCipher != "" {
					add(DerivedConfigEntry{Key: "GAUSS_PASSWORD" + suffix, Secret: true, Ciphertext: passCipher, Source: src})
					if gaussIndex == 0 {
						add(DerivedConfigEntry{Key: "DATASOURCE_PASSWORD", Secret: true, Ciphertext: passCipher, Source: src})
					}
				}
			}
			gaussIndex++

		case "redis":
			add(DerivedConfigEntry{Key: "REDIS_URL", Value: hostPort(b.Attrs, "6379"), Source: src})
			if pass := getSecretCipher(b.Attrs, "password"); pass != "" {
				add(DerivedConfigEntry{Key: "REDIS_PASSWORD", Secret: true, Ciphertext: pass, Source: src})
			}

		case "kafka", "kafka_app":
			add(DerivedConfigEntry{Key: "KAFKA_SERVER", Value: getStr(b.Attrs, "servers", "brokers"), Source: src})

		case "etcd":
			urls := getStr(b.Attrs, "urls", "endpoints")
			for _, key := range []string{"ETCD_URL", "META_COMP_UIDGENERATOR_SERVERADDRESS", "META_COMP_LITELOCK_ETCD_SERVERADDRESS"} {
				add(DerivedConfigEntry{Key: key, Value: urls, Source: src})
			}

		case "mqs":
			// MQS like the reference platform: servers is the MQS TCP 地址; nameserver held it before 2026-12-07.
			add(DerivedConfigEntry{Key: "MQS_SERVER", Value: getStr(b.Attrs, "servers", "nameserver"), Source: src})
			add(DerivedConfigEntry{Key: "ERP_MQ_DESTINATIONDC", Value: getStr(b.Attrs, "destination_dc"), Source: src})
			add(DerivedConfigEntry{Key: "ERPMQ_MQS_DESTINATIONZONE", Value: getStr(b.Attrs, "destination_zone"), Source: src})

		case "obs":
			add(DerivedConfigEntry{Key: "OBS_ENDPOINT", Value: getStr(b.Attrs, "endpoint"), Source: src})
			// OBS_AK is treated as sensitive even though the resource stores the AccessKey in plain text.
			if ak := getSecretCipher(b.Attrs, "access_key"); ak != "" {
				add(DerivedConfigEntry{Key: "OBS_AK", Secret: true, Ciphertext: ak, Source: src})
			} else if ak := getStr(b.Attrs, "access_key"); ak != "" {
				add(DerivedConfigEntry{Key: "OBS_AK", Secret: true, Value: ak, Source: src})
			}
			if sk := getSecretCipher(b.Attrs, "secret_key"); sk != "" {
				add(DerivedConfigEntry{Key: "OBS_SK", Secret: true, Ciphertext: sk, Source: src})
			}

		case "iam_endpoint":
			if sec := getSecretCipher(b.Attrs, "secret"); sec != "" {
				add(DerivedConfigEntry{Key: "IAM_OP_SECRET", Secret: true, Ciphertext: sec, Source: src})
			}
		}
	}

	// DU attributes: APP_ID and PROJECT_ID come from appId, IAM_OP_ACCOUNT from opAccount.
	if appID := strings.TrimSpace(store.String(unitAttrs["appId"])); appID != "" {
		add(DerivedConfigEntry{Key: "APP_ID", Value: appID, Source: "资源推导 · 部署单元 appId"})
		add(DerivedConfigEntry{Key: "PROJECT_ID", Value: appID, Source: "资源推导 · 部署单元 appId"})
	}
	if opAccount := strings.TrimSpace(store.String(unitAttrs["opAccount"])); opAccount != "" {
		add(DerivedConfigEntry{Key: "IAM_OP_ACCOUNT", Value: opAccount, Source: "资源推导 · 部署单元 opAccount"})
	}
	// SERVER_PORT follows the TLS switch: 8443 with TLS_ENABLE=true, otherwise 8003.
	if _, hasPort := existing["SERVER_PORT"]; !hasPort {
		port := "8003"
		if strings.EqualFold(strings.TrimSpace(existing["TLS_ENABLE"]), "true") {
			port = "8443"
		}
		add(DerivedConfigEntry{Key: "SERVER_PORT", Value: port, Source: "资源推导 · TLS_ENABLE"})
	}

	return out
}

// ExtractIAMOpSecret resolves an optional JSON secret blob by appId or opAccount (JsonPath semantics).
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
