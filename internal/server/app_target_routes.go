package server

import (
	"database/sql"
	"regexp"
	"sort"
	"strings"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

// 应用镜像位置、项目组织授权与中文名称的细粒度接口。
// 纳管建议、发布弹窗与批量导入只调用这些接口，各自校验权限并独立审计（问题清单 P0-3）。
func (s *Server) appTargetRoutes() {
	s.Handle("PUT", "/api/apps/{id}/tier-targets/{tier}", "app.manage", false, false, s.saveAppTierTarget)
	s.Handle("POST", "/api/projects/{id}/registry-orgs/grant", "project.manage", false, false, s.grantProjectRegistryOrg)
	s.Handle("POST", "/api/apps/display-names", "app.manage", false, false, s.importAppDisplayNames)
}

func (s *Server) saveAppTierTarget(q *Request) (any, error) {
	ctx := q.Context()
	tier := strings.TrimSpace(q.R.PathValue("tier"))
	if !validTier(tier) {
		return nil, invalid("环境级别仅支持 dev、test、prod")
	}
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	if err := only(m, "organization", "repository"); err != nil {
		return nil, err
	}
	org := strings.TrimSpace(store.String(m["organization"]))
	repo := strings.Trim(strings.TrimSpace(store.String(m["repository"])), "/")
	if org != "" && !registryOrganization.MatchString(org) {
		return nil, invalid("镜像组织格式无效")
	}
	if repo != "" {
		if err := buildengine.ValidateAppRepository(repo); err != nil {
			return nil, invalid(err.Error())
		}
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		locked, err := store.One(ctx, tx, "SELECT * FROM apps WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID())
		if err != nil {
			return err
		}
		if !q.User.In("project", store.Int(locked["project_id"]), "app.manage") {
			return forbidden()
		}
		data := store.Object(locked["data"])
		for field, value := range map[string]string{"tier_organizations": org, "tier_repositories": repo} {
			values := store.Row{}
			for k, v := range store.Object(data[field]) {
				values[k] = v
			}
			if value == "" {
				delete(values, tier)
			} else {
				values[tier] = value
			}
			if len(values) == 0 {
				delete(data, field)
			} else {
				data[field] = values
			}
		}
		return store.Update(ctx, tx, "apps", q.ID(), store.Row{"data": store.JSON(data), "updated_at": now()})
	})
	if err != nil {
		return nil, err
	}
	q.AuditContext("app.tier_target.save", q.ID(), store.Row{"tier": tier, "organization": org, "repository": repo})
	app, err := s.get(ctx, "apps", q.ID())
	return s.catalogView("apps", app), err
}

func (s *Server) grantProjectRegistryOrg(q *Request) (any, error) {
	ctx := q.Context()
	if !q.User.Can("project.manage") {
		return nil, forbidden()
	}
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	if err := only(m, "registry_id", "organization"); err != nil {
		return nil, err
	}
	rid := store.Int(m["registry_id"])
	org := strings.TrimSpace(store.String(m["organization"]))
	if rid <= 0 || !registryOrganization.MatchString(org) {
		return nil, invalid("请选择镜像仓库并填写有效的镜像组织")
	}
	created := false
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := store.One(ctx, tx, "SELECT id FROM projects WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); err != nil {
			return err
		}
		if _, err := store.One(ctx, tx, "SELECT r.id FROM resources r JOIN registry_connections p ON p.resource_id=r.id WHERE r.id=$1 AND r.type='swr' AND r.scope_type='platform' AND r.deleted_at IS NULL AND p.enabled=TRUE AND p.status<>'draft' FOR UPDATE OF r", rid); err != nil {
			return invalid("请选择可用的平台仓库")
		}
		rows, err := store.Query(ctx, tx, "SELECT 1 FROM project_registry_orgs WHERE project_id=$1 AND registry_id=$2 AND namespace=$3", q.ID(), rid, org)
		if err != nil || len(rows) > 0 {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO project_registry_orgs(project_id,registry_id,namespace,base_prefixes_json) VALUES($1,$2,$3,'[]')", q.ID(), rid, org); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if created {
		q.AuditContext("project.registry_orgs.grant", q.ID(), store.Row{"registry_id": rid, "organization": org})
	}
	return store.Row{"granted": true, "created": created, "registry_id": rid, "organization": org}, nil
}

// 每行一个映射：应用名 [（别名）] 中文名称；名称与中文名称之间可用空白、=、: 或逗号分隔。
var displayNameLine = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._/-]*)\s*(?:[(（]([^)）]*)[)）])?\s*(?:[=:：,，]\s*|\s+)(\S.*)$`)

const displayNameImportMaxLines = 500

type displayNameEntry struct {
	line        int
	key         string
	aliases     []string
	displayName string
	err         string
}

func parseDisplayNameLines(text string) []displayNameEntry {
	entries := []displayNameEntry{}
	for i, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(strings.ReplaceAll(raw, "　", " "))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entry := displayNameEntry{line: i + 1}
		match := displayNameLine.FindStringSubmatch(line)
		if match == nil {
			entry.err = "无法识别，格式应为「应用名 中文名称」"
			entries = append(entries, entry)
			continue
		}
		entry.key = match[1]
		for _, alias := range strings.FieldsFunc(match[2], func(r rune) bool { return r == ',' || r == '，' || r == ' ' || r == '/' }) {
			if alias = strings.TrimSpace(alias); alias != "" {
				entry.aliases = append(entry.aliases, alias)
			}
		}
		name, err := normalizeAppDisplayName(match[3])
		switch {
		case err != nil:
			entry.err = err.(*APIError).Detail
		case name == "":
			entry.err = "中文名称为空"
		}
		entry.displayName = name
		entries = append(entries, entry)
	}
	return entries
}

func (s *Server) importAppDisplayNames(q *Request) (any, error) {
	ctx := q.Context()
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	if err := only(m, "text", "apply", "project_id"); err != nil {
		return nil, err
	}
	text := store.String(m["text"])
	if strings.TrimSpace(text) == "" || len(text) > 64<<10 {
		return nil, invalid("请粘贴应用名称与中文名称对照，单次不超过 64 KiB")
	}
	entries := parseDisplayNameLines(text)
	if len(entries) > displayNameImportMaxLines {
		return nil, invalid("单次最多导入 500 行")
	}
	apply := store.Bool(m["apply"])
	projectFilter := store.Int(m["project_id"])
	apps, err := s.DB.Query(ctx, "SELECT a.id,a.name,a.project_id,a.data,p.name AS project_name FROM apps a JOIN projects p ON p.id=a.project_id AND p.deleted_at IS NULL WHERE a.deleted_at IS NULL ORDER BY a.name,a.id")
	if err != nil {
		return nil, err
	}
	byName := map[string][]store.Row{}
	for _, a := range apps {
		if !q.User.In("project", store.Int(a["project_id"]), "app.view") || projectFilter > 0 && store.Int(a["project_id"]) != projectFilter {
			continue
		}
		key := strings.ToLower(store.String(a["name"]))
		byName[key] = append(byName[key], a)
	}
	items := []store.Row{}
	counts := store.Row{"update": 0, "unchanged": 0, "unmatched": 0, "forbidden": 0, "invalid": 0}
	updates := map[int64]string{}
	for _, entry := range entries {
		base := store.Row{"line": entry.line, "key": entry.key, "aliases": entry.aliases, "display_name": entry.displayName}
		if entry.err != "" {
			base["action"], base["message"] = "invalid", entry.err
			counts["invalid"] = store.Int(counts["invalid"]) + 1
			items = append(items, base)
			continue
		}
		var matched []store.Row
		seen := map[int64]bool{}
		for _, name := range append([]string{entry.key}, entry.aliases...) {
			for _, a := range byName[strings.ToLower(name)] {
				if !seen[store.Int(a["id"])] {
					seen[store.Int(a["id"])] = true
					matched = append(matched, a)
				}
			}
		}
		if len(matched) == 0 {
			base["action"], base["message"] = "unmatched", "未找到同名应用（可先创建应用，或在名称后用括号补充别名）"
			counts["unmatched"] = store.Int(counts["unmatched"]) + 1
			items = append(items, base)
			continue
		}
		for _, a := range matched {
			item := store.Clone(base)
			item["app_id"], item["app_name"], item["project_id"], item["project_name"] = a["id"], a["name"], a["project_id"], a["project_name"]
			current := appDisplayName(store.Object(a["data"]))
			item["current"] = current
			switch {
			case current == entry.displayName:
				item["action"] = "unchanged"
			case !q.User.In("project", store.Int(a["project_id"]), "app.manage"):
				item["action"], item["message"] = "forbidden", "没有此应用的编辑权限"
			default:
				item["action"] = "update"
				updates[store.Int(a["id"])] = entry.displayName
			}
			counts[store.String(item["action"])] = store.Int(counts[store.String(item["action"])]) + 1
			items = append(items, item)
		}
	}
	result := store.Row{"items": items, "counts": counts, "applied": 0}
	if !apply || len(updates) == 0 {
		return result, nil
	}
	ids := make([]int64, 0, len(updates))
	for id := range updates {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			locked, err := store.One(ctx, tx, "SELECT id,project_id,data FROM apps WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
			if err != nil {
				return err
			}
			if !q.User.In("project", store.Int(locked["project_id"]), "app.manage") {
				return forbidden()
			}
			data := store.Object(locked["data"])
			data["display_name"] = updates[id]
			if err := store.Update(ctx, tx, "apps", id, store.Row{"data": store.JSON(data), "updated_at": now()}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result["applied"] = len(ids)
	q.AuditContext("app.display_names.import", 0, store.Row{"applied": len(ids), "app_ids": ids})
	return result, nil
}

// appTierTargetSuggestion 根据线上镜像给出“应用 × 环境级别”镜像位置建议（只建议、不写入）。
func appTierTargetSuggestion(q *Request, app, ns store.Row, org, repo string) store.Row {
	tier := store.String(ns["tier"])
	if !validTier(tier) || org == "" || repo == "" || !registryOrganization.MatchString(org) {
		return nil
	}
	data := store.Object(app["data"])
	currentOrg := firstNonEmpty(appTierOnlyOrganization(data, tier), store.String(data["organization"]))
	currentRepo := appRepositoryFor(data, tier)
	if currentOrg == org && currentRepo == repo {
		return nil
	}
	out := store.Row{"type": "app_tier_target", "app_id": app["id"], "app_name": app["name"], "tier": tier,
		"organization": org, "current_organization": currentOrg, "current_repository": currentRepo,
		"allowed": q.User.In("project", store.Int(app["project_id"]), "app.manage")}
	if repo != strings.Trim(store.String(data["repository"]), "/") {
		out["repository"] = repo
	} else {
		out["repository"] = ""
	}
	return out
}
