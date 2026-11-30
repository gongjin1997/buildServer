package server

import (
	"database/sql"
	"slices"
	"strings"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/store"
)

func (s *Server) batchCertificateMetadata(q *Request) (any, error) {
	body, err := q.Body()
	if err != nil {
		return nil, err
	}
	items := store.Array(body["items"])
	group, changeGroup := body["group"].(string)
	description, changeDescription := body["description"].(string)
	group, description = strings.TrimSpace(group), strings.TrimSpace(description)
	if len(items) < 1 || len(items) > 250 || !changeGroup && !changeDescription || len(group) > 128 || len(description) > 512 {
		return nil, invalid("请选择 1 至 250 个证书，并填写有效的分组或描述")
	}
	versions := map[int64]int64{}
	ids := make([]int64, 0, len(items))
	for _, raw := range items {
		item := store.Object(raw)
		id, version := store.Int(item["id"]), store.Int(item["metadata_version"])
		if id <= 0 || version <= 0 || versions[id] != 0 {
			return nil, invalid("选择的证书或元数据版本无效")
		}
		ids = append(ids, id)
		versions[id] = version
	}
	slices.Sort(ids)
	err = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		for _, id := range ids {
			r, e := store.One(q.Context(), tx, "SELECT metadata_version FROM certificates WHERE id=$1 AND environment_id=$2 AND deleted_at IS NULL FOR UPDATE", id, routeID(q, "env"))
			if e != nil {
				return e
			}
			if store.Int(r["metadata_version"]) != versions[id] {
				return conflict("证书信息已更新，请刷新后重试")
			}
			update := store.Row{"metadata_version": versions[id] + 1, "updated_at": now()}
			if changeGroup {
				update["config_group"] = group
			}
			if changeDescription {
				update["description"] = description
			}
			if e = store.Update(q.Context(), tx, "certificates", id, update); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	q.AuditContext("environment.certificates.metadata", routeID(q, "env"), store.Row{"certificate_ids": ids})
	return contracts.SystemFieldsSaved{Saved: len(items)}, nil
}
