package server

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
)

// settingField is one value the settings page edits. Registry values keep their
// legacy handling because the infrastructure page owns them now.
type settingField struct {
	key      string
	kind     string // text, bool, int or secret
	min, max int64
	maxRunes int
	label    string
}

var liveSettingFields = []settingField{
	{key: "general.site_name", kind: "text", maxRunes: 60, label: "平台名称"},
	{key: "general.deploy_enabled", kind: "bool", label: "应用发布开关"},
	{key: "build.max_concurrent", kind: "int", min: 1, max: 20, label: "最大并发"},
	{key: "build.max_upload_mb", kind: "int", min: 1, max: 102400, label: "上传上限"},
	{key: "build.timeout_seconds", kind: "int", min: 30, max: 86400, label: "构建超时"},
	{key: "security.password_min_length", kind: "int", min: 10, max: 128, label: "密码最少长度"},
	{key: "security.session_hours", kind: "int", min: 1, max: 720, label: "会话有效期"},
	{key: "security.remember_hours", kind: "int", min: 1, max: 720, label: "记住登录有效期"},
	{key: "security.initial_password_hours", kind: "int", min: 1, max: 720, label: "初始密码有效期"},
	{key: "security.max_login_failures", kind: "int", min: 3, max: 20, label: "登录失败锁定次数"},
	{key: "security.lock_minutes", kind: "int", min: 1, max: 1440, label: "锁定时长"},
	{key: accountPasswordSetting, kind: "secret", maxRunes: 512, label: "默认初始密码"},
}

var legacyRegistrySettings = []string{"registry.server", "registry.organization", "registry.username", "registry.password"}

func liveSettingField(name string) (settingField, bool) {
	for _, field := range liveSettingFields {
		if field.key == name {
			return field, true
		}
	}
	return settingField{}, false
}

// normalize validates one submitted value and returns the form it is stored and compared in.
func (f settingField) normalize(value any) (any, error) {
	switch f.kind {
	case "bool":
		b, ok := value.(bool)
		if !ok {
			return nil, invalid(f.label + "必须是开关值")
		}
		return b, nil
	case "int":
		n, err := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(value)), 10, 64)
		if _, text := value.(string); text || err != nil {
			return nil, invalid(f.label + "请输入整数")
		}
		if n < f.min || n > f.max {
			return nil, invalid(fmt.Sprintf("%s的范围为 %d–%d", f.label, f.min, f.max))
		}
		return n, nil
	case "text":
		text, ok := value.(string)
		text = strings.TrimSpace(text)
		if !ok || text == "" {
			return nil, invalid(f.label + "不能为空")
		}
		if utf8.RuneCountInString(text) > f.maxRunes {
			return nil, invalid(fmt.Sprintf("%s不能超过 %d 个字符", f.label, f.maxRunes))
		}
		return text, nil
	default:
		password, ok := value.(string)
		if !ok || utf8.RuneCountInString(password) > f.maxRunes {
			return nil, invalid(f.label + "格式无效")
		}
		return password, nil
	}
}

// current reads the field from running settings in its normalized form.
func (f settingField) current(c liveSettings) any {
	switch f.key {
	case "general.site_name":
		return c.General.SiteName
	case "general.deploy_enabled":
		return c.General.DeployEnabled
	case "build.max_concurrent":
		return int64(c.Build.MaxConcurrent)
	case "build.max_upload_mb":
		return c.Build.MaxUploadMB
	case "build.timeout_seconds":
		return int64(c.Build.TimeoutSeconds)
	case "security.password_min_length":
		return int64(c.Security.PasswordMinLength)
	case "security.session_hours":
		return int64(c.Security.SessionHours)
	case "security.remember_hours":
		return int64(c.Security.RememberHours)
	case "security.initial_password_hours":
		return int64(c.Security.InitialPasswordHours)
	case "security.max_login_failures":
		return int64(c.Security.MaxLoginFailures)
	case "security.lock_minutes":
		return int64(c.Security.LockMinutes)
	}
	return nil
}

type settingChange struct {
	Field string `json:"field"`
	From  any    `json:"from"`
	To    any    `json:"to"`
}

func (s *Server) settingsView(q *Request) (any, error) {
	saved := s.current()
	legacy, err := s.legacyRegistryConfig(q.Context(), s.DB.Reader(q.Context()), saved.Registry)
	if err != nil {
		return nil, err
	}
	saved.Registry = legacy
	metadata := store.Row{}
	rows, err := s.DB.Query(q.Context(), "SELECT key,updated_at,updated_by FROM settings ORDER BY updated_at DESC,key")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		section, _, _ := strings.Cut(store.String(row["key"]), ".")
		if section == "general" || section == "build" || section == "security" {
			if _, exists := metadata[section]; !exists {
				metadata[section] = store.Row{"updated_at": row["updated_at"], "updated_by": row["updated_by"]}
			}
		}
	}
	policy, err := s.accountPasswordPolicy(q.Context(), s.DB.Reader(q.Context()))
	if err != nil {
		return nil, err
	}
	status := policy.status()
	securityStatus := contracts.LiveSecuritySettingsView{
		PasswordMinLength:     status.PasswordMinLength,
		SessionHours:          saved.Security.SessionHours,
		RememberHours:         saved.Security.RememberHours,
		InitialPasswordHours:  saved.Security.InitialPasswordHours,
		MaxLoginFailures:      saved.Security.MaxLoginFailures,
		LockMinutes:           saved.Security.LockMinutes,
		InitialPasswordSet:    status.InitialPasswordSet,
		InitialPasswordUsable: status.InitialPasswordUsable,
	}
	username, masked := registryUserDisplay(saved.Registry.Username, saved.Registry.MaskUsername)
	return store.Row{
		"version":  saved.Version,
		"metadata": metadata,
		"general":  store.Row{"site_name": saved.General.SiteName, "deploy_enabled": saved.General.DeployEnabled},
		"registry": store.Row{"server": saved.Registry.Server, "organization": saved.Registry.Organization, "username": username, "username_masked": masked, "password_set": saved.Registry.Password != ""},
		"build":    store.Row{"max_concurrent": saved.Build.MaxConcurrent, "max_upload_mb": saved.Build.MaxUploadMB, "timeout_seconds": saved.Build.TimeoutSeconds},
		"security": securityStatus,
	}, nil
}

func validateRegistrySetting(name string, value any) (any, error) {
	v, ok := value.(string)
	if !ok || len(v) > 4096 {
		return nil, invalid("设置值格式无效")
	}
	if name == "registry.server" && v != "" && !validRegistryHost(strings.TrimPrefix(strings.TrimPrefix(v, "https://"), "http://")) {
		return nil, invalid("仓库地址格式无效")
	}
	if name == "registry.username" && strings.HasSuffix(strings.TrimSpace(v), "@****") {
		return nil, invalid("请填写完整仓库账号")
	}
	return v, nil
}

func (s *Server) updateSettings(q *Request) (any, error) {
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	values := store.Row{}
	base, versioned := m["base_version"]
	delete(m, "base_version")
	for section, raw := range m {
		object, ok := raw.(map[string]any)
		if !ok {
			return nil, invalid("设置分类格式无效")
		}
		for key, value := range object {
			name := section + "." + key
			var normalized any
			var err error
			if slices.Contains(legacyRegistrySettings, name) {
				normalized, err = validateRegistrySetting(name, value)
			} else if field, known := liveSettingField(name); known {
				normalized, err = field.normalize(value)
			} else {
				return nil, invalid("不支持的设置字段: " + name)
			}
			if err != nil {
				return nil, err
			}
			values[name] = normalized
		}
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	var next liveSettings
	var changes []settingChange
	var warnings []string
	unchanged := false
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		rev, err := store.One(q.Context(), tx, "SELECT version FROM settings_revision WHERE id=1 FOR UPDATE")
		if err != nil {
			return err
		}
		version := store.Int(rev["version"])
		if versioned && version != store.Int(base) {
			return conflict("设置已更新，请刷新后再保存")
		}
		previous, err := s.settingsFrom(q.Context(), tx, version)
		if err != nil {
			return err
		}
		// Values equal to the running ones are not rewritten, so the audit names only real changes.
		for _, field := range liveSettingFields {
			value, sent := values[field.key]
			if !sent || field.kind == "secret" {
				continue
			}
			if old := field.current(previous); old == value {
				delete(values, field.key)
			} else {
				changes = append(changes, settingChange{Field: field.key, From: old, To: value})
			}
		}
		if len(values) == 0 {
			unchanged, next = true, previous
			return nil
		}
		policy, err := s.accountPasswordPolicy(q.Context(), tx)
		if err != nil {
			return err
		}
		minimum := previous.Security.PasswordMinLength
		if changed, ok := values["security.password_min_length"]; ok {
			minimum = int(store.Int(changed))
		}
		if value, changed := values[accountPasswordSetting]; changed {
			password := store.String(value)
			if err = security.PasswordPolicy(password, minimum); err != nil {
				return invalid("默认初始" + err.Error())
			}
			if values[accountPasswordSetting], err = s.Box.Encrypt(password); err != nil {
				return err
			}
		} else if _, raised := values["security.password_min_length"]; raised && policy.configured && policy.initial != "" &&
			security.PasswordPolicy(policy.initial, minimum) != nil {
			warnings = append(warnings, "现有默认初始密码短于新的最少长度，新增或导入账号前请重新设置")
		}
		if value, changed := values["registry.password"]; changed {
			if values["registry.password"], err = s.Box.Encrypt(store.String(value)); err != nil {
				return err
			}
		}
		if err = s.rememberRegistry(q.Context(), tx, previous); err != nil {
			return err
		}
		if _, err := tx.ExecContext(q.Context(), "LOCK TABLE settings IN EXCLUSIVE MODE"); err != nil {
			return err
		}
		for name, value := range values {
			rows, err := store.Query(q.Context(), tx, "SELECT key FROM settings WHERE key=$1", name)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				_, err = tx.ExecContext(q.Context(), "INSERT INTO settings(key,value,updated_at,updated_by) VALUES($1,$2,CURRENT_TIMESTAMP,$3)", name, store.JSON(value), q.User.User["username"])
			} else {
				_, err = tx.ExecContext(q.Context(), "UPDATE settings SET value=$1,updated_at=CURRENT_TIMESTAMP,updated_by=$2 WHERE key=$3", store.JSON(value), q.User.User["username"], name)
			}
			if err != nil {
				return err
			}
		}
		next, err = s.settingsFrom(q.Context(), tx, version+1)
		if err != nil {
			return err
		}
		if section, changed := m["registry"]; changed {
			reg, err := s.legacyRegistryConfig(q.Context(), tx, previous.Registry)
			if err != nil {
				return err
			}
			for key, value := range store.Object(section) {
				switch key {
				case "server":
					reg.Server = store.String(value)
				case "organization":
					reg.Organization = store.String(value)
				case "username":
					reg.Username = store.String(value)
				case "password":
					reg.Password = store.String(value)
				}
			}
			if reg.Server == "" {
				reg = next.Registry
			}
			next.Registry = reg
			if err = s.syncLegacyRegistry(q.Context(), tx, reg, true); err != nil {
				return err
			}
		} else {
			next.Registry, err = s.legacyRegistryConfig(q.Context(), tx, next.Registry)
			if err != nil {
				return err
			}
		}
		if err = s.rememberRegistry(q.Context(), tx, next); err != nil {
			return err
		}
		if previous.General.DeployEnabled && !next.General.DeployEnabled {
			if _, err = tx.ExecContext(q.Context(), "UPDATE deployments d SET status=CASE WHEN "+releaseNeedsReconciliation+" THEN 'unknown' ELSE 'cancelled' END,error=CASE WHEN "+releaseNeedsReconciliation+" THEN '发布已关闭，待恢复' ELSE '发布已关闭，尚未下发' END,finished_at=CURRENT_TIMESTAMP,lease_owner=NULL,lease_until=NULL WHERE d.status='queued'"); err != nil {
				return err
			}
			if _, err = tx.ExecContext(q.Context(), "UPDATE config_releases SET status='cancelled',finished_at=CURRENT_TIMESTAMP WHERE status='running'"); err != nil {
				return err
			}
			if _, err = tx.ExecContext(q.Context(), "UPDATE config_release_items SET status='skipped',message='发布已关闭' WHERE status='waiting' AND release_id IN (SELECT id FROM config_releases WHERE status='cancelled')"); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(q.Context(), "UPDATE settings_revision SET version=$1 WHERE id=1", next.Version); err != nil {
			return err
		}
		return q.AuditTx(tx, "settings.update", next.Version, settingsAuditMetadata(next.Version, values, changes))
	})
	if e != nil {
		return nil, e
	}
	if unchanged {
		return store.Row{"ok": true, "restart_required": false, "version": next.Version, "changed": 0, "message": "设置没有变化"}, nil
	}
	s.settings.Store(&next)
	result := store.Row{"ok": true, "restart_required": false, "version": next.Version, "changed": len(values), "message": "设置已生效"}
	if len(warnings) > 0 {
		result["warnings"] = warnings
	}
	return result, nil
}

// syncSettings picks up settings saved by another replica; saving replicas update their own copy.
func (s *Server) syncSettings(ctx context.Context) error {
	row, err := s.DB.One(ctx, "SELECT version FROM settings_revision WHERE id=1")
	if err != nil {
		return err
	}
	if store.Int(row["version"]) <= s.current().Version {
		return nil
	}
	return s.LoadSettings(ctx)
}

func (s *Server) settingsWorker(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.syncSettings(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("同步系统设置失败", "error", err)
			}
		}
	}
}

func settingsAuditMetadata(version int64, values store.Row, changes []settingChange) store.Row {
	fields := make([]string, 0, len(values))
	for field := range values {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	metadata := store.Row{"scope_type": "global", "version": version, "base_version": version - 1, "changed_fields": fields, "changes": changes}
	if len(fields) > 0 {
		section, _, _ := strings.Cut(fields[0], ".")
		if last, _, _ := strings.Cut(fields[len(fields)-1], "."); section == last {
			metadata["setting_section"] = section
		}
	}
	return metadata
}
