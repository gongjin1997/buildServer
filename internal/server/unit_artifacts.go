package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/store"
)

// An application publishes one configuration artifact at a time and its units use the one published last. A unit
// that needs adjustments keeps its own copy (services.config_artifact_own), initialised from the application's
// artifact and edited in place. services.config_artifact_version_id always names the artifact the unit renders:
// the application's current one while the unit follows it. Earlier artifacts are history, never a choice.
const unitArtifactDraft = "/api/services/{id}/config-artifact-draft"

// followAppArtifact points a unit that follows its application at the application's current artifact.
func followAppArtifact(ctx context.Context, tx *sql.Tx, service int64) error {
	_, err := tx.ExecContext(ctx, "UPDATE services SET config_artifact_version_id=(SELECT a.config_artifact_id FROM apps a WHERE a.id=services.app_id) WHERE id=$1 AND NOT config_artifact_own", service)
	return err
}

// publishAppArtifact makes an artifact the application's current one and moves the units that follow it along.
// The caller holds the application row lock.
func publishAppArtifact(ctx context.Context, tx *sql.Tx, app, artifact int64) (int64, error) {
	if _, err := tx.ExecContext(ctx, "UPDATE apps SET config_artifact_id=$1 WHERE id=$2", artifact, app); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, "UPDATE services SET config_artifact_version_id=$1,updated_at=CURRENT_TIMESTAMP WHERE app_id=$2 AND NOT config_artifact_own AND deleted_at IS NULL AND (config_artifact_version_id IS NULL OR config_artifact_version_id<>$1)", artifact, app)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// nextArtifactLabel names an artifact the platform registers: r1, r2… for the application, s<unit>.r1… for a
// unit's own copies. The caller holds the application row lock.
func nextArtifactLabel(ctx context.Context, tx *sql.Tx, app, service int64) (string, error) {
	prefix, query, args := "r", "SELECT COUNT(*) AS n FROM app_config_artifacts WHERE app_id=$1 AND service_id IS NULL", []any{app}
	if service > 0 {
		prefix, query, args = fmt.Sprintf("s%d.r", service), "SELECT COUNT(*) AS n FROM app_config_artifacts WHERE app_id=$1 AND service_id=$2", []any{app, service}
	}
	row, err := store.One(ctx, tx, query, args...)
	if err != nil {
		return "", err
	}
	for n := store.Int(row["n"]) + 1; ; n++ {
		label := prefix + strconv.FormatInt(n, 10)
		taken, err := store.Query(ctx, tx, "SELECT id FROM app_config_artifacts WHERE app_id=$1 AND version=$2", app, label)
		if err != nil {
			return "", err
		}
		if len(taken) == 0 {
			return label, nil
		}
	}
}

// labelledArtifact re-reads edited files under a platform label, keeping the private classification of the edit:
// retained private keys change the projection even with identical bytes.
func labelledArtifact(edited *configartifact.Package, label string) (*configartifact.Package, error) {
	p, err := configartifact.FromFiles(edited.EditableSources(), label)
	if err != nil {
		return nil, invalid(err.Error())
	}
	intrinsic := privateGlobalProperties(p)
	p.PrivateGlobal = privateGlobalProperties(edited)
	if !slices.Equal(p.PrivateGlobal, intrinsic) {
		p.Digest = privateDigest(p)
	}
	return p, nil
}

// privateDigest distinguishes a package whose private keys differ from what its files alone imply.
func privateDigest(p *configartifact.Package) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(p.Digest+"\n"+strings.Join(p.PrivateGlobal, "\n"))))
}

// sameArtifactContent reports whether two packages hold the same files with the same private keys.
func sameArtifactContent(a, b *configartifact.Package) bool {
	return a != nil && b != nil && maps.Equal(a.FileDigests, b.FileDigests) && slices.Equal(privateGlobalProperties(a), privateGlobalProperties(b))
}

// unitArtifactSource loads what a unit's configuration editor starts from: the unit's artifact, or with source
// "app" the application's current artifact, "template" the platform template, or the id of an artifact in the
// application's or the unit's history. template_version carries the artifact the unit uses now.
func (s *Server) unitArtifactSource(ctx context.Context, svc store.Row, source string) (artifactDraft, error) {
	d := artifactDraft{version: store.Int(svc["unit_version"]), templateVersion: store.Int(svc["config_artifact_version_id"])}
	app, current := store.Int(svc["app_id"]), store.Int(svc["config_artifact_version_id"])
	own := store.Bool(svc["config_artifact_own"])
	var err error
	switch {
	case source == "app":
		row, e := s.DB.One(ctx, "SELECT config_artifact_id FROM apps WHERE id=$1", app)
		if e != nil {
			return d, e
		}
		id := store.Int(row["config_artifact_id"])
		if id == 0 {
			return d, invalid("应用尚未发布配置制品")
		}
		d.origin = "应用配置制品"
		d.pack, err = s.configArtifact(ctx, app, id)
	case source != "" && source != "template":
		id, e := strconv.ParseInt(source, 10, 64)
		if e != nil || id < 1 {
			return d, invalid("制品来源无效")
		}
		if _, e = s.DB.One(ctx, "SELECT id FROM app_config_artifacts WHERE app_id=$1 AND id=$2 AND (service_id IS NULL OR service_id=$3)", app, id, svc["id"]); e != nil {
			if errors.Is(e, sql.ErrNoRows) {
				return d, invalid("制品来源无效")
			}
			return d, e
		}
		d.origin = "历史内容"
		d.pack, err = s.configArtifact(ctx, app, id)
	case source == "" && current > 0:
		d.origin = "应用配置制品"
		if own {
			d.origin = "服务专属配置"
		}
		d.pack, err = s.configArtifact(ctx, app, current)
	default:
		row, e := s.DB.One(ctx, "SELECT content_encrypted FROM config_artifact_template WHERE id=1")
		if e != nil {
			return d, e
		}
		d.origin = "平台模板"
		d.pack, err = s.decodeDraftPack(row["content_encrypted"])
	}
	return d, err
}

func (s *Server) unitArtifactRoutes() {
	for _, method := range []string{"GET", "PUT"} {
		s.Handle(method, unitArtifactDraft, "authenticated", false, false, s.unitArtifactEditor)
	}
	s.Handle("POST", unitArtifactDraft+"/reveal", "authenticated", false, false, s.unitArtifactEditor)
}

// unitArtifactEditor reads and adjusts a unit's configuration files. Saving keeps the result as the unit's own
// artifact; the unit stops following the application until it is restored to follow it.
func (s *Server) unitArtifactEditor(q *Request) (any, error) {
	ctx := q.Context()
	svc, err := s.service(ctx, q.ID())
	if err != nil {
		return nil, err
	}
	if !s.serviceAllowed(q, svc, "view") {
		return nil, missing()
	}
	if !s.serviceAllowed(q, svc, "service.config") {
		return nil, forbidden()
	}
	if store.Object(svc["spec"])["mode"] == "image_only" {
		return nil, invalid("仅镜像服务请先完成托管接管")
	}
	if store.Int(svc["app_id"]) == 0 {
		return nil, invalid("服务未关联应用")
	}
	q.W.Header().Set("Cache-Control", "no-store")
	canReveal := q.User.In("namespace", store.Int(svc["namespace_id"]), "secret.view") || q.User.In("project", store.Int(svc["project_id"]), "secret.view")
	source := q.R.URL.Query().Get("source")
	scope := store.Row{"scope_type": "namespace", "scope_id": svc["namespace_id"], "object_name": svc["name"]}
	if q.R.Method == http.MethodGet {
		d, err := s.unitArtifactSource(ctx, svc, source)
		if err != nil {
			return nil, err
		}
		return d.view(canReveal, false), nil
	}
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(q.R.URL.Path, "/reveal") {
		if !canReveal {
			return nil, forbidden()
		}
		d, err := s.unitArtifactSource(ctx, svc, source)
		if err != nil {
			return nil, err
		}
		if err = d.checkVersion(m); err != nil {
			return nil, err
		}
		if err = insertAudit(ctx, s.DB.SQL, q.User, "service.config_artifact.reveal", strconv.FormatInt(q.ID(), 10), q.ClientIP(), auditContext(scope)); err != nil {
			return nil, err
		}
		return d.view(true, true), nil
	}
	var result any
	var label string
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		ctx := store.ReadTransaction(ctx, tx)
		app := store.Int(svc["app_id"])
		if _, err := store.One(ctx, tx, "SELECT id FROM apps WHERE id=$1 FOR UPDATE", app); err != nil {
			return err
		}
		fresh, err := store.One(ctx, tx, "SELECT id,app_id,unit_version,config_artifact_version_id,config_artifact_own,artifact_runtime_sources FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID())
		if err != nil {
			return err
		}
		d, err := s.unitArtifactSource(ctx, fresh, source)
		if err != nil {
			return err
		}
		if err = d.checkVersion(m); err != nil {
			return err
		}
		edited, err := d.patch(m["files"], false)
		if err != nil {
			return err
		}
		if label, err = nextArtifactLabel(ctx, tx, app, q.ID()); err != nil {
			return err
		}
		p, err := labelledArtifact(edited, label)
		if err != nil {
			return err
		}
		row, _, err := s.createArtifactVersion(ctx, tx, app, q.User.ID(), p, q.ID())
		if err != nil {
			return err
		}
		// Runtime sources describe references of the artifact in use; those it no longer declares are dropped.
		refs := map[string]bool{}
		for _, k := range store.Strings(store.Object(row["manifest"])["ordinary_refs"]) {
			refs[k] = true
		}
		sources := store.Row{}
		for k, v := range store.Object(fresh["artifact_runtime_sources"]) {
			if refs[k] {
				sources[k] = v
			}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE services SET config_artifact_own=TRUE,config_artifact_version_id=$1,artifact_runtime_sources=$2,unit_version=unit_version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$3", row["id"], store.JSON(sources), q.ID()); err != nil {
			return err
		}
		d.pack, d.version, d.templateVersion, d.origin = p, d.version+1, store.Int(row["id"]), "服务专属配置"
		result = d.view(canReveal, false)
		return nil
	})
	if err != nil {
		return nil, err
	}
	scope["changed_fields"] = []string{"config_artifact"}
	scope["mode"] = "own"
	q.AuditContext("service.config_artifact.save", q.ID(), scope)
	return result, nil
}
