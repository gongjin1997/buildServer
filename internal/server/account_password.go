package server

import (
	"context"
	"encoding/json"
	"strings"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
)

const accountPasswordSetting = "security.initial_password"

type accountPasswordPolicy struct {
	minimum    int
	configured bool
	initial    string
}

func (s *Server) accountPasswordPolicy(ctx context.Context, db store.Queryer) (accountPasswordPolicy, error) {
	policy := accountPasswordPolicy{minimum: s.Config.Security.PasswordMinLength}
	rows, err := store.Query(ctx, db, "SELECT key,value FROM settings WHERE key IN ($1,$2)", accountPasswordSetting, "security.password_min_length")
	if err != nil {
		return policy, err
	}
	for _, row := range rows {
		raw := store.String(row["value"])
		var value any
		if json.Unmarshal([]byte(raw), &value) != nil {
			value = raw
		}
		if row["key"] == accountPasswordSetting {
			cipher := store.String(value)
			policy.configured = cipher != ""
			if strings.HasPrefix(cipher, "enc:v2:") {
				// An unavailable secret is surfaced as unusable so settings can still be corrected.
				policy.initial, _ = s.Box.Decrypt(cipher)
			}
		} else if minimum := store.Int(value); minimum >= 8 && minimum <= 128 {
			policy.minimum = int(minimum)
		}
	}
	return policy, nil
}

// Keep the policy snapshot stable across the account transaction.
func (s *Server) lockAccountPasswordPolicy(ctx context.Context, db store.Queryer) (accountPasswordPolicy, error) {
	if _, err := store.One(ctx, db, "SELECT version FROM settings_revision WHERE id=1 FOR SHARE"); err != nil {
		return accountPasswordPolicy{}, err
	}
	return s.accountPasswordPolicy(ctx, db)
}

func (p accountPasswordPolicy) status() contracts.AccountPasswordStatus {
	_, err := p.defaultPassword()
	return contracts.AccountPasswordStatus{
		InitialPasswordSet:    p.configured,
		InitialPasswordUsable: err == nil,
		PasswordMinLength:     p.minimum,
	}
}

func (p accountPasswordPolicy) defaultPassword() (string, error) {
	if !p.configured {
		return "", fail(409, "INITIAL_PASSWORD_REQUIRED", "请先在系统设置的安全策略配置默认初始密码")
	}
	if p.initial == "" || security.PasswordPolicy(p.initial, p.minimum) != nil {
		return "", fail(409, "INITIAL_PASSWORD_UNAVAILABLE", "默认初始密码不可用，请在系统设置的安全策略重新配置")
	}
	return p.initial, nil
}

func newAccount(username, displayName, email string, enabled bool, passwordHash string) store.Row {
	timestamp := now()
	return store.Row{
		"username": username, "display_name": displayName, "email": email, "enabled": enabled,
		"role": "member", "password_hash": passwordHash, "must_change_password": true,
		"created_at": timestamp, "updated_at": timestamp, "password_changed_at": timestamp,
	}
}
