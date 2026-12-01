package server

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"swr.local/swr-builder/internal/store"
)

const commonCertificateDir = "/opt/security/rootkeys"

// The common keys are shared definitions. Only an uploaded, versioned file is a
// certificate record. List missing keys alongside actual files in the environment.
func (s *Server) certificateLibrary(ctx context.Context, env int64, defaults bool) ([]store.Row, error) {
	rows, err := s.DB.Query(ctx, `SELECT c.*,v.number AS version,v.filename,v.size,v.sha256,v.metadata,v.not_after
		FROM certificates c LEFT JOIN certificate_versions v ON v.id=c.current_version_id
		WHERE c.deleted_at IS NULL AND COALESCE(c.environment_id,0)=$1 ORDER BY c.id DESC`, env)
	if err != nil {
		return nil, err
	}
	if !defaults {
		versioned := rows[:0]
		for _, r := range rows {
			if r["version"] != nil {
				versioned = append(versioned, r)
			}
		}
		return versioned, nil
	}
	if env == 0 {
		return rows, nil
	}
	keys, err := s.DB.Query(ctx, "SELECT key_name,kind FROM common_certificate_keys ORDER BY display_order")
	if err != nil {
		return nil, err
	}
	common := map[string]store.Row{}
	var others []store.Row
	for _, r := range rows {
		if key := store.String(r["common_key"]); key != "" {
			common[key] = r
		} else {
			others = append(others, r)
		}
	}
	result := make([]store.Row, 0, len(keys)+len(others))
	for _, k := range keys {
		key := store.String(k["key_name"])
		r := common[key]
		if r == nil {
			r = store.Row{"name": key, "common_key": key, "kind": k["kind"], "is_common": true, "default_mount_path": commonCertificateDir, "pending_upload": true, "mounts": []store.Row{}}
		}
		result = append(result, r)
	}
	return append(result, others...), nil
}

// Existing private or differently named files keep their visibility and identity.
// Common file keys are unique per environment independent of their library labels.
func commonCertificateUpload(ctx context.Context, tx *sql.Tx, env int64, m store.Row, name, filename, dir string) (string, string, string, error) {
	requested := strings.TrimSpace(store.String(m["common_key"]))
	if env == 0 {
		if requested != "" {
			return "", "", "", invalid("公共证书 KEY 归属于环境")
		}
		return "", name, filename, nil
	}
	if _, err := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", env); err != nil {
		return "", "", "", err
	}
	explicit, flagSet := m["is_common"].(bool)
	if requested == "" && (dir != commonCertificateDir || flagSet && !explicit || name != filename && !explicit) {
		return "", name, filename, nil
	}
	lookup := requested
	if lookup == "" {
		lookup = filename
	}
	keys, err := store.Query(ctx, tx, "SELECT key_name FROM common_certificate_keys WHERE key_name=$1", lookup)
	if err != nil {
		return "", "", "", err
	}
	if len(keys) == 0 {
		if requested != "" {
			return "", "", "", invalid("公共证书 KEY 无效")
		}
		return "", name, filename, nil
	}
	if requested != "" && (flagSet && !explicit || dir != commonCertificateDir) {
		return "", "", "", invalid("公共证书使用环境公共挂载目录")
	}
	rows, err := store.Query(ctx, tx, "SELECT name,common_key FROM certificates WHERE environment_id=$1 AND deleted_at IS NULL", env)
	if err != nil {
		return "", "", "", err
	}
	used := map[string]bool{}
	for _, r := range rows {
		if r["common_key"] == lookup {
			return "", "", "", conflict("此公共证书已有文件，请上传新版本")
		}
		used[store.String(r["name"])] = true
	}
	if name == lookup && used[name] {
		base := lookup + "（公共）"
		name = base
		for i := 2; used[name]; i++ {
			name = fmt.Sprintf("%s %d", base, i)
		}
	}
	return lookup, name, lookup, nil
}

func (s *Server) commonCertificatePins(ctx context.Context, env int64) ([]store.Row, error) {
	rows, err := s.DB.Query(ctx, `SELECT c.id AS certificate_id,c.current_version_id AS version_id,c.name,c.common_key,c.default_mount_path,v.number AS version,v.filename
		FROM certificates c JOIN certificate_versions v ON v.id=c.current_version_id
		WHERE c.environment_id=$1 AND c.is_common=TRUE AND c.deleted_at IS NULL ORDER BY CASE WHEN c.common_key IS NULL THEN 1 ELSE 0 END,c.id`, env)
	for _, r := range rows {
		dir := store.String(r["default_mount_path"])
		if dir == "" {
			dir = commonCertificateDir
		}
		r["mount_path"], r["is_common"] = strings.TrimRight(dir, "/")+"/"+store.String(r["filename"]), true
	}
	return rows, err
}

func mergeCommonCertificates(specific, common []store.Row) []store.Row {
	if len(common) == 0 {
		return specific
	}
	ids := map[int64]bool{}
	paths := map[string]bool{}
	result := append([]store.Row{}, specific...)
	for _, r := range specific {
		ids[store.Int(r["certificate_id"])] = true
		paths[store.String(r["mount_path"])] = true
	}
	for _, r := range common {
		id, p := store.Int(r["certificate_id"]), store.String(r["mount_path"])
		if ids[id] || paths[p] {
			continue
		}
		ids[id], paths[p] = true, true
		result = append(result, r)
	}
	return result
}
