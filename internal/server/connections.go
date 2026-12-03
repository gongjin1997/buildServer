package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/store"
)

var environmentTiers = []store.Row{{"value": "dev", "label": "开发"}, {"value": "test", "label": "测试"}, {"value": "prod", "label": "生产"}}

func allTiers() []string {
	var out []string
	for _, t := range environmentTiers {
		out = append(out, store.String(t["value"]))
	}
	return out
}
func validTier(t string) bool { return slices.Contains(allTiers(), t) }
func tierLabels(value any, previous any) ([]string, error) {
	if value == nil {
		value = previous
	}
	if value == nil {
		return allTiers(), nil
	}
	keys := store.Strings(value)
	if len(keys) == 0 {
		return nil, invalid("请至少选择一个适用环境级别")
	}
	out := []string{}
	for _, k := range keys {
		if !validTier(k) {
			return nil, invalid("环境级别无效")
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out, nil
}
func registryHost(value string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(value, "https://"), "http://"), "/")
}
func usableInTier(labels any, tier string) bool {
	// Legacy staging remains usable for pinned connections until an administrator reclassifies it.
	return tier == "" || tier == "staging" || labels == nil || slices.Contains(store.Strings(labels), tier)
}
func (s *Server) bootstrapConnections(ctx context.Context) error {
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "LOCK TABLE registry_connections IN EXCLUSIVE MODE"); err != nil {
			return err
		}
		for _, t := range environmentTiers {
			key, name := store.String(t["value"]), store.String(t["label"])
			rows, err := store.Query(ctx, tx, "SELECT resource_id FROM registry_connections WHERE preset_key=$1", key)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				if _, err = s.saveRegistry(ctx, tx, 0, store.Row{"name": name + "镜像仓库", "tiers": []string{key}}, key, 0); err != nil {
					return err
				}
			}
			rows, err = store.Query(ctx, tx, "SELECT id FROM clusters WHERE preset_key=$1", key)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				if _, err = store.Insert(ctx, tx, "clusters", store.Row{"name": name + "集群", "preset_key": key, "tiers": store.JSON([]string{key}), "status": "draft", "created_at": now(), "updated_at": now()}); err != nil {
					return err
				}
			}
		}
		// Only the old global registry can inherit unqualified organization grants.
		if _, err := tx.ExecContext(ctx, `INSERT INTO registry_connections(resource_id,tiers,status)
			SELECT r.id,$1,'unverified' FROM resources r WHERE r.type='swr' AND r.scope_type='platform' AND r.deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM registry_connections c WHERE c.resource_id=r.id)`, store.JSON(allTiers())); err != nil {
			return err
		}
		return s.syncLegacyRegistry(ctx, tx, s.current().Registry, false)
	})
}

const registrySelect = `SELECT r.id,r.name,r.scope_type,r.scope_id,r.updated_at,v.id AS vid,v.number AS version,v.attributes,
	p.preset_key,p.tiers,COALESCE(p.enabled,TRUE) AS enabled,COALESCE(p.status,'unverified') AS status,
	p.last_test_at,p.last_test_message FROM resources r LEFT JOIN registry_connections p ON p.resource_id=r.id
	LEFT JOIN resource_versions v ON v.id=r.current_version_id WHERE r.type='swr' AND r.deleted_at IS NULL`

func (s *Server) pushConfiguration(ctx context.Context, db store.Queryer, resource, version any) (config.RegistryConfig, error) {
	var cfg config.RegistryConfig
	rows, err := store.Query(ctx, db, `SELECT p.configuration FROM registry_push_versions p JOIN resource_versions v ON p.resource_version_id=v.id
		WHERE v.resource_id=$1 AND v.number <= $2 ORDER BY v.number DESC LIMIT 1`, resource, version)
	if err != nil || len(rows) == 0 {
		return cfg, err
	}
	clear, err := s.Box.Decrypt(store.String(rows[0]["configuration"]))
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal([]byte(clear), &cfg)
	return cfg, err
}
func (s *Server) registryPublic(ctx context.Context, r store.Row) (store.Row, error) {
	cfg, err := s.pushConfiguration(ctx, s.DB.Reader(ctx), r["id"], r["version"])
	if err != nil {
		return nil, err
	}
	attrs := store.Object(r["attributes"])
	cfg.Server = store.String(attrs["server"])
	out := store.Clone(r)
	delete(out, "vid")
	delete(out, "attributes")
	out["server"] = attrs["server"]
	out["pull_username"], out["pull_username_masked"] = registryUserDisplay(store.String(attrs["username"]), store.Bool(attrs["mask_username"]))
	out["pull_password_set"] = store.String(attrs["password"]) != ""
	out["organization"] = cfg.Organization
	out["username"], out["username_masked"] = registryUserDisplay(cfg.Username, cfg.MaskUsername)
	out["password_set"] = cfg.Password != ""
	out["insecure"] = cfg.Insecure
	if endpoint, err := buildengine.RegistryEndpoint(cfg); err == nil {
		out["endpoint"] = endpoint
		out["insecure"] = strings.HasPrefix(endpoint, "http://")
	}
	out["insecure_skip_tls_verify"] = cfg.InsecureSkipTLSVerify
	out["ca_pem_set"] = cfg.CAPEM != ""
	out["auth_server"] = cfg.AuthServer
	out["timeout"] = cfg.RequestTimeout().Seconds()
	out["tiers"] = store.Strings(r["tiers"])
	if r["tiers"] == nil {
		out["tiers"] = allTiers()
	}
	return out, nil
}

func registryUserDisplay(username string, mask bool) (string, bool) {
	if mask {
		return "****", true
	}
	i := strings.LastIndex(username, "@")
	if i < 0 {
		return username, false
	}
	return username[:i+1] + "****", true
}

func (s *Server) syncLegacyRegistry(ctx context.Context, tx *sql.Tx, cfg config.RegistryConfig, update bool) error {
	rows, err := store.Query(ctx, tx, "SELECT resource_id FROM registry_connections WHERE preset_key='legacy'")
	if err != nil {
		return err
	}
	var id int64
	if len(rows) > 0 {
		id = store.Int(rows[0]["resource_id"])
	}
	if id == 0 && registryHost(cfg.Server) == "" {
		return nil
	}
	if id == 0 || update {
		m := store.Row{"server": cfg.Server, "organization": cfg.Organization, "username": cfg.Username, "password": cfg.Password,
			"timeout": cfg.RequestTimeout().Seconds(), "insecure": cfg.Insecure, "insecure_skip_tls_verify": cfg.InsecureSkipTLSVerify, "ca_pem": cfg.CAPEM, "auth_server": cfg.AuthServer}
		if id == 0 {
			m["name"] = "原平台镜像仓库"
			m["tiers"] = allTiers()
		}
		m["mask_legacy_user"] = cfg.MaskUsername
		id, err = s.saveRegistry(ctx, tx, id, m, "legacy", 0)
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "UPDATE project_registry_orgs SET registry_id=$1 WHERE registry_id=0 AND NOT EXISTS(SELECT 1 FROM project_registry_orgs g WHERE g.project_id=project_registry_orgs.project_id AND g.namespace=project_registry_orgs.namespace AND g.registry_id=$1)", id)
	return err
}
func (s *Server) saveRegistry(ctx context.Context, tx *sql.Tx, id int64, m store.Row, preset string, actor int64) (int64, error) {
	old := store.Row{}
	attrs := store.Row{}
	var cfg config.RegistryConfig
	var err error
	if id > 0 {
		old, err = store.One(ctx, tx, registrySelect+" AND r.id=$1 AND r.scope_type='platform' FOR UPDATE OF r", id)
		if err != nil {
			return 0, err
		}
		if v, ok := m["base_version"]; ok && store.Int(v) != store.Int(old["version"]) {
			return 0, conflict("仓库已变更，请刷新后重试")
		}
		attrs = store.Object(old["attributes"])
		cfg, err = s.pushConfiguration(ctx, tx, id, old["version"])
		if err != nil {
			return 0, err
		}
	}
	name := store.String(old["name"])
	if v, ok := m["name"]; ok {
		name = strings.TrimSpace(store.String(v))
	}
	if name == "" || len([]rune(name)) > 120 {
		return 0, invalid("请填写有效仓库名称")
	}
	labels, err := tierLabels(m["tiers"], old["tiers"])
	if err != nil {
		return 0, err
	}
	enabled := id == 0 || store.Bool(old["enabled"])
	if val, ok := m["enabled"]; ok {
		var valid bool
		enabled, valid = val.(bool)
		if !valid {
			return 0, invalid("启用状态无效")
		}
	}
	previous := cfg
	hadPull := store.String(attrs["password"]) != ""
	if err = s.registryFields(&cfg, attrs, m, preset == "legacy"); err != nil {
		return 0, err
	}
	// Saved credentials belong to the saved target. When the host or authentication address changes, the request
	// must bring new credentials or clear them; the old ones are never carried to a new target (OLD-ENV-03).
	if id > 0 && preset != "legacy" && (previous.Server != cfg.Server || previous.AuthServer != cfg.AuthServer) {
		clear := store.Bool(m["clear_credentials"])
		if store.String(m["password"]) == "" && store.String(m["sk"]) == "" && previous.Password != "" {
			if !clear {
				return 0, invalid("仓库地址已变更，请重新填写推送口令，或选择清空已保存的凭据")
			}
			cfg.Username, cfg.Password = "", ""
		}
		if store.String(m["pull_password"]) == "" && store.String(m["pull_sk"]) == "" && hadPull {
			if !clear {
				return 0, invalid("仓库地址已变更，请重新填写拉取口令，或选择清空已保存的凭据")
			}
			delete(attrs, "username")
			delete(attrs, "password")
		}
	}
	if id == 0 {
		id, err = store.Insert(ctx, tx, "resources", store.Row{"name": name, "type": "swr", "scope_type": "platform", "scope_id": 0, "created_by": nullable(actor), "created_at": now(), "updated_at": now()})
		if err != nil {
			return 0, err
		}
	}
	number := store.Int(old["version"]) + 1
	vid, err := store.Insert(ctx, tx, "resource_versions", store.Row{"resource_id": id, "number": number, "attributes": store.JSON(attrs), "checksum": store.Digest(attrs), "created_by": nullable(actor), "created_at": now()})
	if err != nil {
		return 0, err
	}
	cipher, err := s.Box.Encrypt(store.JSON(cfg))
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO registry_push_versions(resource_version_id,configuration) VALUES($1,$2)", vid, cipher); err != nil {
		return 0, err
	}
	status := "unverified"
	if cfg.Server == "" || (cfg.Username == "") != (cfg.Password == "") {
		status = "draft"
	}
	rows, err := store.Query(ctx, tx, "SELECT resource_id FROM registry_connections WHERE resource_id=$1", id)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		_, err = tx.ExecContext(ctx, "INSERT INTO registry_connections(resource_id,preset_key,tiers,enabled,status) VALUES($1,NULLIF($2,''),$3,$4,$5)", id, preset, store.JSON(labels), enabled, status)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE registry_connections SET tiers=$1,enabled=$2,status=$3,last_test_at=NULL,last_test_message='' WHERE resource_id=$4", store.JSON(labels), enabled, status, id)
	}
	if err != nil {
		return 0, err
	}
	if err = store.Update(ctx, tx, "resources", id, store.Row{"name": name, "current_version_id": vid, "updated_at": now()}); err != nil {
		return 0, err
	}
	// 环境按连接 ID 读取当前配置；历史记录仅供已创建的任务快照使用。引用此仓库的配置项随之更新。
	if number > 1 {
		if err = s.refreshCatalogReferences(ctx, tx, "swr", id); err != nil {
			return 0, err
		}
	}
	return id, nil
}

// registryFields 同时用于保存和草稿探测。原始 AK/SK 只参与内存中的口令派生。
func (s *Server) registryFields(cfg *config.RegistryConfig, attrs, m store.Row, legacy bool) error {
	var err error
	if val, ok := m["insecure"]; ok {
		insecure, valid := val.(bool)
		if !valid {
			return invalid("HTTP 连接设置必须为布尔值")
		}
		cfg.Insecure = insecure
	}
	if val, ok := m["server"]; ok {
		input := strings.TrimSpace(store.String(val))
		host := input
		switch {
		case strings.HasPrefix(strings.ToLower(input), "http://"):
			host = host[len("http://"):]
			cfg.Insecure = true
		case strings.HasPrefix(strings.ToLower(input), "https://"):
			host = host[len("https://"):]
			cfg.Insecure = false
		}
		host = strings.ToLower(strings.TrimSuffix(host, "/"))
		if input != "" && host == "" {
			return invalid("请输入有效仓库主机及可选端口")
		}
		if host != "" {
			if _, err := buildengine.RegistryAuthOrigin("https://" + host); !validRegistryHost(host) || err != nil {
				return invalid("请输入有效仓库主机及可选端口")
			}
		}
		attrs["server"] = host
	}
	if val, ok := m["insecure_skip_tls_verify"]; ok {
		skip, valid := val.(bool)
		if !valid {
			return invalid("跳过证书校验必须为布尔值")
		}
		cfg.InsecureSkipTLSVerify = skip
	}
	if val, ok := m["ca_pem"]; ok {
		pem, valid := val.(string)
		if !valid {
			return invalid("仓库 CA 证书必须为 PEM 文本")
		}
		cfg.CAPEM = strings.TrimSpace(pem)
		if _, err := buildengine.RegistryCAPool(cfg.CAPEM); err != nil {
			return invalid(err.Error())
		}
	}
	if val, ok := m["auth_server"]; ok {
		address, valid := val.(string)
		if !valid {
			return invalid("仓库认证地址必须为 HTTPS 主机")
		}
		cfg.AuthServer = strings.TrimSpace(address)
		if cfg.AuthServer != "" {
			address, err = buildengine.RegistryAuthOrigin(cfg.AuthServer)
			cfg.AuthServer = address
			if err != nil {
				return invalid(err.Error())
			}
		}
	}
	cfg.Server = store.String(attrs["server"])
	if val, ok := m["organization"]; ok {
		cfg.Organization = strings.TrimSpace(store.String(val))
	}
	if cfg.Organization != "" && !registryOrganization.MatchString(cfg.Organization) {
		return invalid("镜像组织格式无效")
	}
	if val, provided := m["timeout"]; provided {
		seconds, err := strconv.ParseFloat(store.String(val), 64)
		if err != nil || !config.ValidRegistryTimeout(seconds) {
			return invalid("仓库请求超时须为 1 到 300 秒")
		}
		cfg.TimeoutSeconds = seconds
	}
	attrs["timeout"] = cfg.RequestTimeout().Seconds()
	for _, prefix := range []string{"", "pull_"} {
		user := strings.TrimSpace(store.String(m[prefix+"username"]))
		if user == "****" || strings.HasSuffix(user, "@****") {
			return invalid("请填写完整仓库账号，留空可沿用保存的账号")
		}
		username, password, mask, err := config.RegistryLogin(user, store.String(m[prefix+"password"]), strings.TrimSpace(store.String(m[prefix+"project"])), strings.TrimSpace(store.String(m[prefix+"ak"])), store.String(m[prefix+"sk"]))
		if err != nil {
			return invalid(err.Error())
		}
		if prefix == "" {
			if username != "" {
				cfg.Username, cfg.MaskUsername = username, mask
			}
			if legacy {
				cfg.MaskUsername = store.Bool(m["mask_legacy_user"])
			}
			if password != "" {
				cfg.Password = password
			}
		} else {
			if username != "" {
				attrs["username"] = username
				attrs["mask_username"] = mask
			}
			if password != "" {
				attrs["password"], err = s.Box.Encrypt(password)
				if err != nil {
					return err
				}
			}
		}
	}

	if (cfg.Username == "") != (cfg.Password == "") && !legacy {
		return invalid("请同时配置推送账号和口令")
	}
	if (store.String(attrs["username"]) == "") != (store.String(attrs["password"]) == "") {
		return invalid("请同时配置拉取账号和口令")
	}
	return nil
}

func (s *Server) probeRegistryDraft(q *Request) (any, error) {
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	var cfg config.RegistryConfig
	attrs := store.Row{}
	if q.ID() > 0 {
		row, err := s.DB.One(q.Context(), registrySelect+" AND r.id=$1 AND r.scope_type='platform'", q.ID())
		if err != nil {
			return nil, err
		}
		if v, ok := m["base_version"]; ok && store.Int(v) != store.Int(row["version"]) {
			return nil, conflict("仓库已变更，请刷新后重试")
		}
		cfg, err = s.pushConfiguration(q.Context(), s.DB.Reader(q.Context()), row["id"], row["version"])
		if err != nil {
			return nil, err
		}
		attrs = store.Object(row["attributes"])
	}
	previous := cfg
	if err = s.registryFields(&cfg, attrs, m, false); err != nil {
		return nil, err
	}
	if cfg.Server == "" {
		return nil, invalid("请填写仓库主机")
	}
	credentialsClearedByChange := false
	if previous.Server != "" && (previous.Server != cfg.Server || previous.AuthServer != cfg.AuthServer || previous.Insecure != cfg.Insecure || previous.InsecureSkipTLSVerify != cfg.InsecureSkipTLSVerify || previous.CAPEM != cfg.CAPEM) {
		if store.String(m["password"]) == "" && store.String(m["sk"]) == "" {
			if cfg.Password != "" {
				credentialsClearedByChange = true
			}
			cfg.Username, cfg.Password = "", ""
		}
		if store.String(m["pull_password"]) == "" && store.String(m["pull_sk"]) == "" {
			if store.String(attrs["password"]) != "" {
				credentialsClearedByChange = true
			}
			delete(attrs, "username")
			delete(attrs, "password")
		}
	}
	purpose := "推送"
	if cfg.Username == "" && store.String(attrs["username"]) != "" {
		purpose = "拉取"
		cfg.Username = store.String(attrs["username"])
		cfg.Password, err = s.Box.Decrypt(store.String(attrs["password"]))
		if err != nil {
			return nil, err
		}
	}
	result, err := probeRegistry(q.Context(), liveSettings{Config: config.Config{Registry: cfg}}, purpose)
	if err != nil && credentialsClearedByChange {
		var problem *APIError
		if errors.As(err, &problem) && problem.Code == "REGISTRY_AUTH_FAILED" {
			return result, fail(502, "REGISTRY_AUTH_FAILED", "连接地址、协议或证书配置已变更，为防止旧凭据发送到新目标，草稿测试未携带已保存口令；请先填写口令测试或保存后再点「测试连接」")
		}
	}
	return result, err
}

type registryCredentialPurpose int

const (
	registryPush registryCredentialPurpose = iota
	registryPull
	registryBuildRead
)

// 构建读取（标签、基础镜像、增量基线及 Docker 构建）优先用拉取账号，未单独配置时沿用构建账号。
// 分发到集群的拉取 Secret 与 Docker 推送仍分别只使用对应用途的凭据。
func (s *Server) connectionAt(ctx context.Context, id, version any, purpose registryCredentialPurpose) (liveSettings, error) {
	if store.Int(id) == 0 {
		return s.registryAt(ctx, version)
	}
	c := s.current()
	var r store.Row
	var err error
	if store.Int(version) <= 0 {
		r, err = s.DB.One(ctx, `SELECT v.number,v.attributes FROM resources r JOIN resource_versions v ON v.id=r.current_version_id WHERE r.id=$1 AND r.deleted_at IS NULL`, id)
	} else {
		r, err = s.DB.One(ctx, `SELECT v.number,v.attributes FROM resource_versions v WHERE v.resource_id=$1 AND v.number=$2`, id, version)
	}
	if err != nil {
		return c, err
	}
	cfg, err := s.pushConfiguration(ctx, s.DB.Reader(ctx), id, r["number"])
	if err != nil {
		return c, err
	}
	attrs := store.Object(r["attributes"])
	cfg.Server = store.String(attrs["server"])
	if purpose == registryPull || purpose == registryBuildRead && store.String(attrs["username"]) != "" {
		cfg.Username = store.String(attrs["username"])
		cfg.Password = ""
		if enc := store.String(attrs["password"]); enc != "" {
			cfg.Password, err = s.Box.Decrypt(enc)
		}
	}
	c.Registry = cfg
	c.Version = store.Int(r["number"])
	return c, err
}

// The legacy settings endpoint addresses the same named registry as the registry catalog.
func (s *Server) legacyRegistryConfig(ctx context.Context, db store.Queryer, base config.RegistryConfig) (config.RegistryConfig, error) {
	rows, err := store.Query(ctx, db, registrySelect+" AND p.preset_key='legacy'")
	if err != nil || len(rows) == 0 {
		return base, err
	}
	return s.pushConfiguration(ctx, db, rows[0]["id"], rows[0]["version"])
}
