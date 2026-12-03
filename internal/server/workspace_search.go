package server

import (
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/store"
)

const workspaceSearchLimit = 5

var escapeWorkspaceSearch = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func (s *Server) workspaceSearch(q *Request) (any, error) {
	out := contracts.WorkspaceSearchResult{Items: []contracts.WorkspaceSearchItem{}}
	query := strings.TrimSpace(q.R.URL.Query().Get("q"))
	if query == "" {
		return out, nil
	}
	if !utf8.ValidString(query) || strings.ContainsRune(query, 0) {
		return nil, invalid("搜索关键词格式无效")
	}
	pattern := "%" + escapeWorkspaceSearch.Replace(query) + "%"
	needle := strings.ToLower(query)
	id, err := strconv.ParseUint(query, 10, 63)
	if err != nil {
		id = 0
	}

	// Every environment, production included, without a per-namespace check; otherwise environments are matched
	// through their namespaces, and production ones need production.view.
	allEnvironments := globalEnvironmentVisible(q.User, "prod")
	environmentQuery := "SELECT e.id,e.name,e.code,e.tier FROM environments e"
	if !allEnvironments {
		environmentQuery = `SELECT e.id,e.name,e.code,e.tier,n.id AS namespace_id FROM environments e
			LEFT JOIN namespaces n ON n.environment_id=e.id AND n.deleted_at IS NULL`
	}
	environmentQuery += ` WHERE e.deleted_at IS NULL AND (e.id=$1 OR e.name ILIKE $2 ESCAPE '!' OR e.code ILIKE $2 ESCAPE '!') ORDER BY CASE WHEN e.id=$1 THEN 0 ELSE 1 END, LOWER(e.name), e.id LIMIT 200 OFFSET $3`

	sources := []struct {
		kind    contracts.WorkspaceSearchKind
		query   string
		visible func(store.Row) bool
	}{
		{contracts.WorkspaceSearchProject, `SELECT id,name,slug AS code FROM projects
			WHERE deleted_at IS NULL AND (id=$1 OR name ILIKE $2 ESCAPE '!' OR slug ILIKE $2 ESCAPE '!')
			ORDER BY CASE WHEN id=$1 THEN 0 ELSE 1 END, LOWER(name), id LIMIT 200 OFFSET $3`,
			func(r store.Row) bool { return q.User.In("project", store.Int(r["id"]), "project.view") }},
		{contracts.WorkspaceSearchApp, `SELECT a.id,a.name,a.project_id,a.data,p.name AS project_name FROM apps a
			JOIN projects p ON p.id=a.project_id AND p.deleted_at IS NULL
			WHERE a.deleted_at IS NULL AND (a.id=$1 OR a.name ILIKE $2 ESCAPE '!' OR a.data ILIKE $2 ESCAPE '!')
			ORDER BY CASE WHEN a.id=$1 THEN 0 ELSE 1 END, LOWER(a.name), a.id LIMIT 200 OFFSET $3`,
			func(r store.Row) bool { return q.User.In("project", store.Int(r["project_id"]), "app.view") }},
		{contracts.WorkspaceSearchEnvironment, environmentQuery,
			func(r store.Row) bool {
				if allEnvironments {
					return true
				}
				id := store.Int(r["id"])
				return q.User.SeesProduction("environment", id) && (globalEnvironmentVisible(q.User, r["tier"]) ||
					r["namespace_id"] != nil && q.User.In("namespace", store.Int(r["namespace_id"]), "namespace.view"))
			}},
		{contracts.WorkspaceSearchService, `SELECT s.id,s.name,s.project_id,s.namespace_id,
			p.name AS project_name,n.name AS namespace_name,e.id AS environment_id,e.name AS environment_name
			FROM services s JOIN projects p ON p.id=s.project_id AND p.deleted_at IS NULL
			JOIN apps a ON a.id=s.app_id AND a.deleted_at IS NULL
			JOIN namespaces n ON n.id=s.namespace_id AND n.deleted_at IS NULL
			LEFT JOIN environments e ON e.id=n.environment_id AND e.deleted_at IS NULL
			WHERE s.deleted_at IS NULL AND (n.environment_id IS NULL OR e.id IS NOT NULL) AND (s.id=$1 OR s.name ILIKE $2 ESCAPE '!')
			ORDER BY CASE WHEN s.id=$1 THEN 0 ELSE 1 END, LOWER(s.name), s.id LIMIT 200 OFFSET $3`,
			func(r store.Row) bool { return s.serviceAllowed(q, r, "view") }},
	}
	type match struct {
		row  store.Row
		name string
		rank int
	}
	for _, source := range sources {
		if source.kind == contracts.WorkspaceSearchEnvironment && !q.User.Can("platform.admin") {
			continue
		}
		if source.kind == contracts.WorkspaceSearchEnvironment && !allEnvironments && !q.User.Any("namespace.view") {
			continue
		}
		// Permission filtering happens after the query, so read further pages (up to 2000 rows) until enough visible
		// matches are found; a narrow account still finds what it may see behind many invisible names (OLD-ENV-10).
		rows := []store.Row{}
		visibleCount := 0
		for offset := 0; offset < 2000 && visibleCount < 50; offset += 200 {
			page, err := s.DB.Query(q.Context(), source.query, int64(id), pattern, offset)
			if err != nil {
				return nil, err
			}
			for _, r := range page {
				if source.visible(r) {
					visibleCount++
				}
			}
			rows = append(rows, page...)
			if len(page) < 200 {
				break
			}
		}
		matches := make([]match, 0, len(rows))
		seen := make(map[int64]bool, len(rows))
		for _, r := range rows {
			if !source.visible(r) {
				continue
			}
			rowID := store.Int(r["id"])
			if seen[rowID] {
				continue
			}
			if source.kind == contracts.WorkspaceSearchApp {
				// data 仅用于中文名称匹配，不回传其他应用配置。
				r["display_name"] = appDisplayName(store.Object(r["data"]))
				delete(r, "data")
				if rowID != int64(id) && !strings.Contains(strings.ToLower(store.String(r["name"])), needle) && !strings.Contains(strings.ToLower(store.String(r["display_name"])), needle) {
					continue
				}
			}
			seen[rowID] = true
			name, code := strings.ToLower(store.String(r["name"])), strings.ToLower(store.String(r["code"]))
			rank := 2
			switch {
			case rowID == int64(id), name == needle, code == needle:
				rank = 0
			case strings.HasPrefix(name, needle), strings.HasPrefix(code, needle):
				rank = 1
			}
			matches = append(matches, match{r, name, rank})
		}
		sort.Slice(matches, func(i, j int) bool {
			a, b := matches[i], matches[j]
			if a.rank != b.rank {
				return a.rank < b.rank
			}
			if a.name != b.name {
				return a.name < b.name
			}
			return store.Int(a.row["id"]) < store.Int(b.row["id"])
		})
		for _, m := range matches[:min(workspaceSearchLimit, len(matches))] {
			r := m.row
			out.Items = append(out.Items, contracts.WorkspaceSearchItem{
				Kind:            source.kind,
				ID:              store.Int(r["id"]),
				Name:            store.String(r["name"]),
				Code:            store.String(r["code"]),
				ProjectID:       store.Int(r["project_id"]),
				ProjectName:     store.String(r["project_name"]),
				EnvironmentID:   store.Int(r["environment_id"]),
				EnvironmentName: store.String(r["environment_name"]),
				NamespaceName:   store.String(r["namespace_name"]),
				DisplayName:     store.String(r["display_name"]),
			})
		}
	}
	return out, nil
}
