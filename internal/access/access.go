// Package access 是 HTTP 与后台任务共用的资源权限计算器。
package access

import (
	"context"
	_ "embed"
	"encoding/json"
	"sort"
	"swr.local/swr-builder/internal/store"
)

type Permission struct {
	Code      string   `json:"code"`
	Label     string   `json:"label"`
	Group     string   `json:"group"`
	Scopes    []string `json:"scopes"`
	Implies   []string `json:"implies"`
	Grantable bool     `json:"grantable"`
}
type Role struct {
	ID          int64    `json:"id,omitempty"`
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Scope       string   `json:"scope"`
	Permissions []string `json:"permissions"`
	Description string   `json:"description"`
	Builtin     bool     `json:"builtin"`
	Enabled     bool     `json:"enabled"`
}

//go:embed catalog.json
var catalog []byte

type PermissionGroup struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

var Catalog struct {
	Groups      []PermissionGroup     `json:"groups"`
	Permissions map[string]Permission `json:"permissions"`
	Roles       map[string]Role       `json:"roles"`
}

func init() {
	if e := json.Unmarshal(catalog, &Catalog); e != nil {
		panic(e)
	}
}
func Expand(codes []string, scope string) map[string]bool {
	out := map[string]bool{}
	queue := append([]string{}, codes...)
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == "*" {
			for k := range Catalog.Permissions {
				queue = append(queue, k)
			}
			continue
		}
		p, ok := Catalog.Permissions[c]
		if !ok || out[c] {
			continue
		}
		allowed := false
		for _, s := range p.Scopes {
			allowed = allowed || s == scope
		}
		if !allowed {
			continue
		}
		out[c] = true
		queue = append(queue, p.Implies...)
	}
	if len(out) > 0 {
		if scope == "project" {
			out["project.view"] = true
		}
		if scope == "namespace" {
			out["namespace.view"] = true
		}
	}
	return out
}

type Principal struct {
	User       store.Row
	Global     map[string]bool
	Projects   map[int64]map[string]bool
	Namespaces map[int64]map[string]bool
}

func (p *Principal) ID() int64            { return store.Int(p.User["id"]) }
func (p *Principal) Can(code string) bool { return p.Global[code] }
func (p *Principal) In(scope string, id int64, code string) bool {
	if p.Can(code) {
		return true
	}
	if scope == "project" {
		return p.Projects[id][code]
	}
	if scope == "namespace" {
		return p.Namespaces[id][code]
	}
	return false
}
func (p *Principal) Any(code string) bool {
	if p.Can(code) {
		return true
	}
	for _, set := range p.Projects {
		if set[code] {
			return true
		}
	}
	for _, set := range p.Namespaces {
		if set[code] {
			return true
		}
	}
	return false
}
func (p *Principal) All() []string {
	set := map[string]bool{}
	for k := range p.Global {
		set[k] = true
	}
	for _, m := range []map[int64]map[string]bool{p.Projects, p.Namespaces} {
		for _, s := range m {
			for k := range s {
				set[k] = true
			}
		}
	}
	return Sorted(set)
}
func Sorted(s map[string]bool) []string {
	a := []string{}
	for k := range s {
		a = append(a, k)
	}
	sort.Strings(a)
	return a
}
func Load(ctx context.Context, db *store.DB, user store.Row) (*Principal, error) {
	return LoadFrom(ctx, db.SQL, user)
}
func LoadFrom(ctx context.Context, db store.Queryer, user store.Row) (*Principal, error) {
	p := &Principal{user, map[string]bool{}, map[int64]map[string]bool{}, map[int64]map[string]bool{}}
	if !store.Bool(user["enabled"]) || user["deleted_at"] != nil {
		return p, nil
	}
	rows, e := store.Query(ctx, db, `SELECT b.role,b.custom_role_id,b.scope_type,b.scope_id,
		cr.id AS cr_id,cr.code AS cr_code,cr.name AS cr_name,cr.scope_type AS cr_scope_type,cr.permissions AS cr_permissions
		FROM role_bindings b
		LEFT JOIN custom_roles cr ON cr.id=b.custom_role_id AND cr.deleted_at IS NULL AND cr.enabled=TRUE
		WHERE b.subject_type='user' AND b.subject_id=$1 AND b.revoked_at IS NULL AND (b.expires_at IS NULL OR b.expires_at>CURRENT_TIMESTAMP)
		AND ((b.scope_type='global' AND b.scope_id=0)
			OR (b.scope_type='project' AND EXISTS(SELECT 1 FROM projects p WHERE p.id=b.scope_id AND p.deleted_at IS NULL))
			OR (b.scope_type='namespace' AND EXISTS(SELECT 1 FROM namespaces n JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL
				LEFT JOIN environments e ON e.id=n.environment_id AND e.deleted_at IS NULL
				WHERE n.id=b.scope_id AND n.deleted_at IS NULL AND (n.environment_id IS NULL OR e.id IS NOT NULL))))`, p.ID())
	if e != nil {
		return nil, e
	}
	for _, b := range rows {
		role, ok := Catalog.Roles[store.String(b["role"])]
		if roleID := store.Int(b["custom_role_id"]); roleID > 0 {
			if store.Int(b["cr_id"]) > 0 {
				role = Role{
					ID:          store.Int(b["cr_id"]),
					Code:        store.String(b["cr_code"]),
					Name:        store.String(b["cr_name"]),
					Scope:       store.String(b["cr_scope_type"]),
					Permissions: store.Strings(b["cr_permissions"]),
					Enabled:     true,
				}
				ok = true
			} else {
				ok = false
			}
		}
		scope := store.String(b["scope_type"])
		if !ok || !role.Enabled || role.Scope != scope {
			continue
		}
		set := Expand(role.Permissions, scope)
		id := store.Int(b["scope_id"])
		target := p.Global
		if scope == "project" {
			if p.Projects[id] == nil {
				p.Projects[id] = map[string]bool{}
			}
			target = p.Projects[id]
		} else if scope == "namespace" {
			if p.Namespaces[id] == nil {
				p.Namespaces[id] = map[string]bool{}
			}
			target = p.Namespaces[id]
		} else if scope != "global" {
			continue
		}
		for k := range set {
			target[k] = true
		}
	}
	return p, nil
}
