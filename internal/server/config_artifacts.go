package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"

	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/store"
)

const artifactPublicColumns = "id,app_id,version,digest,manifest,created_at,created_by"

func publicArtifact(r store.Row) store.Row {
	m := store.Object(r["manifest"])
	for _, key := range []string{"ordinary_refs", "sensitive_refs"} {
		m[key] = store.Strings(m[key])
	}
	r["manifest"] = m
	return r
}
func (s *Server) configArtifact(ctx context.Context, app, id int64) (*configartifact.Package, error) {
	row, err := s.DB.One(ctx, "SELECT content_encrypted FROM app_config_artifacts WHERE app_id=$1 AND id=$2", app, id)
	if err != nil {
		return nil, err
	}
	return s.decodeDraftPack(row["content_encrypted"])
}
func checkArtifactID(ctx context.Context, db store.Queryer, app, id int64) error {
	if id == 0 {
		return nil
	}
	_, err := store.One(ctx, db, "SELECT id FROM app_config_artifacts WHERE app_id=$1 AND id=$2", app, id)
	if err == sql.ErrNoRows {
		return invalid("请选择本应用的配置制品版本")
	}
	return err
}
func (s *Server) artifactRoutes() {
	s.artifactEditorRoutes()
	path := "/api/apps/{id}/config-artifacts"
	s.Handle("GET", path, "app.view", false, false, func(q *Request) (any, error) {
		app, e := s.get(q.Context(), "apps", q.ID())
		if e != nil {
			return nil, e
		}
		if !q.User.In("project", store.Int(app["project_id"]), "app.view") {
			return nil, missing()
		}
		rows, e := s.DB.Query(q.Context(), "SELECT "+artifactPublicColumns+" FROM app_config_artifacts WHERE app_id=$1 ORDER BY id DESC", q.ID())
		for _, row := range rows {
			publicArtifact(row)
		}
		return page(q, rows), e
	})
	s.Handle("POST", path, "app.manage", false, false, s.uploadConfigArtifact)
	for _, method := range []string{"GET", "PUT"} {
		s.Handle(method, "/api/services/{id}/config-artifact", "authenticated", false, false, s.serviceArtifact)
	}
}
func (s *Server) uploadConfigArtifact(q *Request) (any, error) {
	ctx := q.Context()
	app, e := s.get(ctx, "apps", q.ID())
	if e != nil {
		return nil, e
	}
	if !q.User.In("project", store.Int(app["project_id"]), "app.manage") {
		return nil, missing()
	}
	q.R.Body = http.MaxBytesReader(q.W, q.R.Body, configartifact.MaxArchive+(128<<10))
	reader, e := q.R.MultipartReader()
	if e != nil {
		return nil, invalid("请选择 properties 文件或配置 ZIP")
	}
	files := map[string][]byte{}
	var archive []byte
	var version string
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, invalid("配置制品上传失败")
		}
		group, name := part.FormName(), strings.ToLower(part.FileName())
		if group == "version" && name == "" && version == "" {
			raw, err := io.ReadAll(io.LimitReader(part, 101))
			if err != nil || len(raw) > 100 || len(raw) == 0 {
				return nil, invalid("制品版本无效")
			}
			version = string(raw)
			continue
		}
		limit := configartifact.MaxFile
		switch {
		case group == "file" && strings.HasSuffix(name, ".zip") && archive == nil:
			limit = configartifact.MaxArchive
			group = "archive"
		case group == "file" && name == "application-global.properties":
			group = "config_global"
		case group == "file" && name == "application-secret.properties":
			group = "config_secret"
		case (group == "config_global" || group == "config_secret") && strings.HasSuffix(name, ".properties"):
		default:
			return nil, invalid("请选择普通或敏感 properties 文件，或一个配置 ZIP")
		}
		if _, exists := files[group]; exists {
			return nil, invalid("同一类型配置文件只能提交一次")
		}
		raw, err := io.ReadAll(io.LimitReader(part, int64(limit+1)))
		if err != nil || len(raw) > limit {
			return nil, invalid("配置文件读取失败或超过大小限制")
		}
		if group == "archive" {
			archive = raw
		} else {
			files[group] = raw
		}
	}
	var pack *configartifact.Package
	if archive != nil {
		if len(files) > 0 || version != "" {
			return nil, invalid("ZIP 使用包内版本，请单独提交")
		}
		pack, e = configartifact.Read(archive)
	} else {
		pack, e = configartifact.FromFiles(files, version)
	}
	if e != nil {
		return nil, invalid(e.Error())
	}
	var result store.Row
	var created bool
	e = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := store.One(ctx, tx, "SELECT id FROM apps WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); err != nil {
			return err
		}
		result, created, e = s.createArtifactVersion(ctx, tx, q.ID(), q.User.ID(), pack)
		return e
	})
	if e != nil {
		return nil, e
	}
	if created {
		q.AuditContext("app.config_artifact.upload", q.ID(), store.Row{"scope_type": "project", "scope_id": app["project_id"], "object_name": app["name"]})
	}
	return publicArtifact(result), nil
}

// Caller holds the application row lock. Every input format uses the same version identity and manifest.
func (s *Server) createArtifactVersion(ctx context.Context, tx *sql.Tx, appID, actor int64, pack *configartifact.Package) (store.Row, bool, error) {
	rows, err := store.Query(ctx, tx, "SELECT "+artifactPublicColumns+" FROM app_config_artifacts WHERE app_id=$1 AND version=$2", appID, pack.Version)
	if err != nil {
		return nil, false, err
	}
	if len(rows) > 0 {
		if rows[0]["digest"] != pack.Digest {
			return nil, false, conflict("该配置版本已存在且内容不同，请更换制品版本")
		}
		return rows[0], false, nil
	}
	publicProps := maps.Clone(pack.Global)
	privateProps := maps.Clone(pack.Secret)
	for _, key := range pack.PrivateGlobal {
		if _, overridden := privateProps[key]; !overridden {
			privateProps[key] = pack.Global[key]
		}
	}
	for k := range privateProps {
		delete(publicProps, k)
	}
	manifest := store.Row{"global_version": pack.GlobalVersion, "secret_version": pack.SecretVersion, "global_count": len(pack.Global), "secret_count": len(pack.Secret), "files": pack.FileDigests, "ordinary_refs": slices.Sorted(maps.Keys(configartifact.References(publicProps))), "sensitive_refs": slices.Sorted(maps.Keys(configartifact.References(privateProps)))}
	cipher, err := s.Box.Encrypt(store.JSON(pack))
	if err != nil {
		return nil, false, err
	}
	id, err := store.Insert(ctx, tx, "app_config_artifacts", store.Row{"app_id": appID, "version": pack.Version, "digest": pack.Digest, "manifest": store.JSON(manifest), "content_encrypted": cipher, "created_by": actor})
	if err != nil {
		return nil, false, err
	}
	result, err := store.One(ctx, tx, "SELECT "+artifactPublicColumns+" FROM app_config_artifacts WHERE id=$1", id)
	return result, true, err
}
func (s *Server) serviceArtifact(q *Request) (any, error) {
	ctx := q.Context()
	svc, err := s.service(ctx, q.ID())
	if err != nil {
		return nil, err
	}
	if !s.serviceAllowed(q, svc, "view") {
		return nil, missing()
	}
	if q.R.Method == "PUT" {
		if !s.serviceAllowed(q, svc, "service.config") {
			return nil, forbidden()
		}
		if store.Object(svc["spec"])["mode"] == "image_only" {
			return nil, invalid("仅镜像服务请先完成托管接管")
		}
		m, err := q.Body()
		if err != nil {
			return nil, err
		}
		if _, ok := m["config_artifact_version_id"]; !ok {
			return nil, invalid("请指定配置制品版本，0 表示通用配置")
		}
		number, numeric := m["config_artifact_version_id"].(json.Number)
		id, parseErr := number.Int64()
		if !numeric || parseErr != nil || id < 0 {
			return nil, invalid("配置版本必须是非负整数")
		}
		if v, provided := m["runtime_sources"]; provided {
			if _, ok := v.(map[string]any); !ok {
				return nil, invalid("运行期来源格式无效")
			}
		}
		sources := store.Object(m["runtime_sources"])
		if len(sources) > 6000 {
			return nil, invalid("运行期引用过多")
		}
		err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
			r, err := store.One(ctx, tx, "SELECT unit_version,current_revision_id FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID())
			if err != nil {
				return err
			}
			if store.Int(r["unit_version"]) != store.Int(m["base_version"]) || store.Int(r["current_revision_id"]) != store.Int(svc["current_revision_id"]) {
				return conflict("服务配置已更新，请刷新")
			}
			if err = checkArtifactID(ctx, tx, store.Int(svc["app_id"]), id); err != nil {
				return err
			}
			allowed := map[string]bool{}
			if id > 0 {
				v, err := store.One(ctx, tx, "SELECT manifest FROM app_config_artifacts WHERE id=$1", id)
				if err != nil {
					return err
				}
				for _, k := range store.Strings(store.Object(v["manifest"])["ordinary_refs"]) {
					allowed[k] = true
				}
			}
			for k, v := range sources {
				if !allowed[k] || (v != "app" && v != "image" && v != "external") {
					return invalid("运行期来源须对应普通制品已声明的引用")
				}
			}
			var target any
			if id != 0 {
				target = id
			}
			_, err = tx.ExecContext(ctx, "UPDATE services SET config_artifact_version_id=$1,artifact_runtime_sources=$2,unit_version=unit_version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$3", target, store.JSON(sources), q.ID())
			return err
		})
		if err != nil {
			return nil, err
		}
		q.AuditContext("service.config_artifact.select", q.ID(), store.Row{"scope_type": "namespace", "scope_id": svc["namespace_id"], "object_name": svc["name"], "changed_fields": []string{"config_artifact_version_id", "runtime_sources"}})
		svc, err = s.service(ctx, q.ID())
		if err != nil {
			return nil, err
		}
	}
	result := store.Row{"config_artifact_version_id": svc["config_artifact_version_id"], "base_version": svc["unit_version"], "runtime_sources": store.Object(svc["artifact_runtime_sources"]), "app_id": svc["app_id"], "can_edit": s.serviceAllowed(q, svc, "service.config") && store.Object(svc["spec"])["mode"] != "image_only"}
	// Namespace operators may select an existing configuration without gaining access to the product tree.
	rows, err := s.DB.Query(ctx, "SELECT "+artifactPublicColumns+" FROM app_config_artifacts WHERE app_id=$1 ORDER BY id DESC", svc["app_id"])
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		publicArtifact(row)
	}
	result["versions"] = rows
	return result, nil
}
