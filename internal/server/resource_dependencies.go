package server

import (
	"context"
	"database/sql"
	"slices"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func (s *Server) resourceDependencies(q *Request, r store.Row) ([]store.Row, error) {
	rows, e := s.DB.Query(q.Context(), "SELECT d.id,d.type,d.name,d.scope_type,d.scope_id,v.number AS version FROM resource_dependencies rel JOIN resources d ON d.id=rel.dependency_id JOIN resource_versions v ON v.id=d.current_version_id WHERE rel.resource_id=$1 AND d.deleted_at IS NULL ORDER BY d.id", r["id"])
	if e != nil {
		return nil, e
	}
	result := []store.Row{}
	for _, dep := range rows {
		if s.resourceAllowed(q, dep, false) {
			result = append(result, dep)
		}
	}
	return result, nil
}
func (s *Server) resourceScopeCompatible(ctx context.Context, db store.Queryer, targetScope string, targetID int64, childScope string, childID int64) bool {
	if targetScope == "platform" || (targetScope == childScope && targetID == childID) {
		return true
	}
	if childScope == "namespace" && targetScope == "environment" && childID > 0 && targetID > 0 {
		ns, err := store.One(ctx, db, "SELECT environment_id FROM namespaces WHERE id=$1 AND deleted_at IS NULL", childID)
		return err == nil && store.Int(ns["environment_id"]) == targetID
	}
	return false
}

func (s *Server) hasResourceDependencyCycle(ctx context.Context, db store.Queryer, startID, targetID int64) (bool, error) {
	if startID <= 0 || targetID <= 0 {
		return false, nil
	}
	if startID == targetID {
		return true, nil
	}
	visited := map[int64]bool{startID: true}
	stack := []int64{targetID}
	for len(stack) > 0 {
		curr := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if curr == startID {
			return true, nil
		}
		if visited[curr] {
			continue
		}
		visited[curr] = true
		row, err := store.One(ctx, db, "SELECT parent_id FROM resources WHERE id=$1 AND deleted_at IS NULL", curr)
		if err == nil {
			if pid := store.Int(row["parent_id"]); pid > 0 {
				if pid == startID {
					return true, nil
				}
				if !visited[pid] {
					stack = append(stack, pid)
				}
			}
		}
		deps, err := store.Query(ctx, db, "SELECT dependency_id FROM resource_dependencies WHERE resource_id=$1", curr)
		if err != nil {
			return false, err
		}
		for _, dep := range deps {
			did := store.Int(dep["dependency_id"])
			if did == startID {
				return true, nil
			}
			if did > 0 && !visited[did] {
				stack = append(stack, did)
			}
		}
	}
	return false, nil
}

func (s *Server) saveResourceDependencies(q *Request, tx *sql.Tx, id int64, r store.Row, raw any) error {
	allowed := store.Strings(delivery.ResourceTypes[store.String(r["type"])]["dependencies"])
	if _, e := tx.ExecContext(q.Context(), "DELETE FROM resource_dependencies WHERE resource_id=$1", id); e != nil {
		return e
	}
	used := map[string]bool{}
	for _, v := range store.Array(raw) {
		dep, e := store.One(q.Context(), tx, "SELECT id,type,scope_type,scope_id FROM resources WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", store.Int(v))
		if e != nil {
			return invalid("依赖资源不存在")
		}
		typ := store.String(dep["type"])
		if !slices.Contains(allowed, typ) || used[typ] || !s.resourceAllowed(q, dep, false) {
			return invalid("依赖类型或权限不匹配")
		}
		used[typ] = true
		if !s.resourceScopeCompatible(q.Context(), tx, store.String(dep["scope_type"]), store.Int(dep["scope_id"]), store.String(r["scope_type"]), store.Int(r["scope_id"])) {
			return invalid("依赖须来自相同作用域、所属环境或平台")
		}
		cyclic, err := s.hasResourceDependencyCycle(q.Context(), tx, id, store.Int(dep["id"]))
		if err != nil {
			return err
		}
		if cyclic {
			return invalid("资源依赖存在循环引用")
		}
		if _, e = tx.ExecContext(q.Context(), "INSERT INTO resource_dependencies(resource_id,dependency_id) VALUES($1,$2)", id, dep["id"]); e != nil {
			return e
		}
	}
	return nil
}
