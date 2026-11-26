package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"swr.local/swr-builder/internal/config"
	"sync"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/store"
)

type registryClientEntry struct {
	cfg    config.RegistryConfig
	client *buildengine.Registry
}

type registryClients struct {
	sync.Mutex
	entries []registryClientEntry
}

// 同一个版本的连接可复用连接池和按仓库路径缓存的令牌。切换凭据与证书使用新客户端。
func (s *Server) registryClient(c liveSettings) *buildengine.Registry {
	key := c.Registry
	// Organization 与 MaskUsername 不影响 Registry HTTP 客户端连接池和令牌作用域，避免不同组织击穿缓存。
	key.Organization = ""
	key.MaskUsername = false
	cache := &s.registryClients
	cache.Lock()
	defer cache.Unlock()
	for i, entry := range cache.entries {
		if entry.cfg == key {
			copy(cache.entries[1:i+1], cache.entries[:i])
			cache.entries[0] = entry
			return entry.client
		}
	}
	const capacity = 16
	if len(cache.entries) == capacity {
		if client := cache.entries[capacity-1].client.HTTP; client != nil {
			client.CloseIdleConnections()
		}
		cache.entries = cache.entries[:capacity-1]
	}
	client := buildengine.NewRegistry(key)
	cache.entries = append(cache.entries, registryClientEntry{})
	copy(cache.entries[1:], cache.entries[:len(cache.entries)-1])
	cache.entries[0] = registryClientEntry{key, client}
	return client
}

func probeRegistry(ctx context.Context, c liveSettings, credentialPurpose string) (contracts.RegistryTestResult, error) {
	ctx = buildengine.WithRegistryLog(ctx, "credential_purpose", credentialPurpose, "probe", "registry_v2_root")
	client := buildengine.NewRegistry(c.Registry)
	if client.HTTP != nil {
		defer client.HTTP.CloseIdleConnections()
	}
	authenticated, err := client.Ping(ctx)
	if err != nil {
		code, message := "REGISTRY_UNAVAILABLE", "仓库连接失败"
		var problem *buildengine.RegistryError
		if errors.As(err, &problem) {
			code, message = problem.Code, problem.Error()
		}
		if code == "REGISTRY_AUTH_FAILED" {
			if c.Registry.Username == "" || c.Registry.Password == "" {
				message = "仓库要求 Docker 登录凭据，请配置用户名和长期有效登录密钥"
			} else {
				message = "使用" + credentialPurpose + "凭据时，" + message
			}
		}
		return contracts.RegistryTestResult{Status: "error", Message: message}, fail(502, code, message)
	}
	message := "Registry V2 API 可达，允许匿名访问"
	if authenticated {
		message = "Registry V2 API 可达，" + credentialPurpose + "账号的 Docker 登录凭据已通过认证"
	}
	return contracts.RegistryTestResult{OK: true, Status: "connected", Message: message, Authenticated: authenticated}, nil
}

func (s *Server) rememberRegistry(ctx context.Context, tx *sql.Tx, c liveSettings) error {
	rows, err := store.Query(ctx, tx, "SELECT version FROM registry_history WHERE version=$1", c.Version)
	if err != nil || len(rows) > 0 {
		return err
	}
	encrypted, err := s.Box.Encrypt(store.JSON(c.Registry))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO registry_history(version,host,configuration) VALUES($1,$2,$3)", c.Version, c.Registry.Server, encrypted)
	return err
}

func (s *Server) registryAt(ctx context.Context, version any) (liveSettings, error) {
	c := s.current()
	if version == nil || store.Int(version) == c.Version {
		return c, nil
	}
	row, err := s.DB.One(ctx, "SELECT configuration FROM registry_history WHERE version=$1", store.Int(version))
	if err != nil {
		return c, err
	}
	clear, err := s.Box.Decrypt(store.String(row["configuration"]))
	if err != nil {
		return c, err
	}
	c.Registry = config.RegistryConfig{}
	err = json.Unmarshal([]byte(clear), &c.Registry)
	c.Version = store.Int(version)
	return c, err
}
