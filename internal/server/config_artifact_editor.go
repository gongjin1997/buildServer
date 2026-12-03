package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/store"
)

const platformArtifactTemplate = "/api/config-artifact-template"
const appArtifactDraft = "/api/apps/{id}/config-artifact-draft"

type artifactDraft struct {
	version, templateVersion int64
	origin                   string
	pack                     *configartifact.Package
}

// Persist the initial revision once so that a restart never reinterprets its source files.
// Earlier releases shipped a two-line placeholder as the platform template. A stored template that still
// holds exactly that placeholder has never been edited and is replaced by the current one.
var placeholderArtifactTemplate = map[string][]byte{
	"config_global": []byte("server.port=${SERVER_PORT:8080}\nlogging.level.root=${LOGGING_LEVEL_ROOT:info}\n"),
	"config_secret": []byte("# server.ssl.key-store-password=${SERVER_SSL_KEYSTORE_PWD}\n"),
}

func (s *Server) seedArtifactTemplate(ctx context.Context) error {
	pack, err := configartifact.ERPTemplate()
	if err != nil {
		return err
	}
	cipher, err := s.Box.Encrypt(store.JSON(pack))
	if err != nil {
		return err
	}
	if _, err = s.DB.Exec(ctx, "UPDATE config_artifact_template SET content_encrypted=$1 WHERE id=1 AND content_encrypted=''", cipher); err != nil {
		return err
	}
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		row, err := store.One(ctx, tx, "SELECT content_encrypted FROM config_artifact_template WHERE id=1 FOR UPDATE")
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		current, err := s.decodeDraftPack(row["content_encrypted"])
		if err != nil {
			return nil // An unreadable template is left for an administrator to replace.
		}
		placeholder, err := configartifact.FromFiles(placeholderArtifactTemplate, "template")
		if err != nil {
			return err
		}
		if !maps.Equal(current.Global, placeholder.Global) || !maps.Equal(current.Secret, placeholder.Secret) || maps.Equal(current.Global, pack.Global) {
			return nil
		}
		if _, err = tx.ExecContext(ctx, "UPDATE config_artifact_template SET version=version+1,content_encrypted=$1 WHERE id=1", cipher); err != nil {
			return err
		}
		return insertAudit(ctx, tx, nil, "artifact_template.upgrade", "1", "", store.Row{"from": "placeholder", "keys": len(pack.Global) + len(pack.Secret)})
	})
}

// retiredCommentName matches the retired product name that earlier releases wrote into the platform template's comments
// ("按 <名称> 敏感键引用"). Editable copies — the platform template and the applications' drafts — get those comment lines
// rewritten at startup; their properties do not change. Published artifacts are immutable and keep their text.
var retiredCommentName = regexp.MustCompile(`按 [A-Z]{3} 敏感键引用`)

// withoutRetiredName rewrites the comment lines of a package's sources that name the retired product.
func withoutRetiredName(files map[string][]byte) (map[string][]byte, bool) {
	out, changed := map[string][]byte{}, false
	for group, content := range files {
		lines := strings.Split(string(content), "\n")
		for i, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), "#") && retiredCommentName.MatchString(line) {
				lines[i], changed = retiredCommentName.ReplaceAllString(line, "按敏感键引用"), true
			}
		}
		out[group] = []byte(strings.Join(lines, "\n"))
	}
	return out, changed
}

// retireNameInArtifactCopies rewrites the retired product name in the comments of the platform template and of every
// application's draft, auditing each rewrite.
func (s *Server) retireNameInArtifactCopies(ctx context.Context) error {
	rewrite := func(encrypted any) (string, bool, error) {
		current, err := s.decodeDraftPack(encrypted)
		if err != nil || current.Sources == nil {
			return "", false, nil // An unreadable copy is left for an administrator to replace.
		}
		files, changed := withoutRetiredName(current.Sources)
		if !changed {
			return "", false, nil
		}
		version := current.GlobalVersion
		if version == "" {
			version = "template"
		}
		pack, err := configartifact.FromFiles(files, version)
		if err != nil {
			return "", false, nil
		}
		pack.PrivateGlobal = current.PrivateGlobal
		cipher, err := s.Box.Encrypt(store.JSON(pack))
		return cipher, err == nil, err
	}
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := store.Query(ctx, tx, "SELECT 0 AS app_id,content_encrypted FROM config_artifact_template WHERE id=1 UNION ALL SELECT app_id,content_encrypted FROM app_config_artifact_drafts")
		if err != nil {
			return err
		}
		for _, row := range rows {
			cipher, changed, err := rewrite(row["content_encrypted"])
			if err != nil {
				return err
			}
			if !changed {
				continue
			}
			app := store.Int(row["app_id"])
			if app == 0 {
				_, err = tx.ExecContext(ctx, "UPDATE config_artifact_template SET version=version+1,content_encrypted=$1 WHERE id=1", cipher)
			} else {
				_, err = tx.ExecContext(ctx, "UPDATE app_config_artifact_drafts SET version=version+1,content_encrypted=$1 WHERE app_id=$2", cipher, app)
			}
			if err != nil {
				return err
			}
			action, target, fields := "artifact_template.upgrade", "1", store.Row{"from": "comment-wording"}
			if app > 0 {
				action, target, fields = "app.config_artifact.draft", strconv.FormatInt(app, 10), store.Row{"from": "comment-wording", "app_id": app}
			}
			if err = insertAudit(ctx, tx, nil, action, target, "", fields); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Server) artifactEditorRoutes() {
	for _, pair := range [][2]string{{platformArtifactTemplate, "config.manage"}, {appArtifactDraft, "app.manage"}} {
		for _, method := range []string{"GET", "PUT"} {
			s.Handle(method, pair[0], pair[1], false, false, s.artifactEditor)
		}
		s.Handle("POST", pair[0]+"/reveal", pair[1], false, false, s.artifactEditor)
	}
	s.Handle("POST", appArtifactDraft+"/publish", "app.manage", false, false, s.artifactEditor)
}

func (s *Server) decodeDraftPack(encrypted any) (*configartifact.Package, error) {
	clear, err := s.Box.Decrypt(store.String(encrypted))
	if err != nil {
		return nil, err
	}
	var pack configartifact.Package
	if err = json.Unmarshal([]byte(clear), &pack); err != nil {
		return nil, err
	}
	return &pack, nil
}

// source selects the current draft, the platform template or an edition belonging to this app.
func (s *Server) loadArtifactDraft(ctx context.Context, app int64, source string, locking bool) (artifactDraft, error) {
	var d artifactDraft
	if app > 0 {
		row, err := s.DB.One(ctx, "SELECT version,template_version,content_encrypted FROM app_config_artifact_drafts WHERE app_id=$1", app)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return d, err
		}
		if row != nil {
			d.version = store.Int(row["version"])
			if source == "" {
				d.templateVersion = store.Int(row["template_version"])
				d.origin = "应用草稿"
				d.pack, err = s.decodeDraftPack(row["content_encrypted"])
				return d, err
			}
		}
		if source != "" && source != "template" {
			id, err := strconv.ParseInt(source, 10, 64)
			if err != nil || id < 1 {
				return d, invalid("制品来源无效")
			}
			d.pack, err = s.configArtifact(ctx, app, id)
			if err != nil {
				return d, err
			}
			d.origin = "已登记版本 " + d.pack.Version
			// A draft derived from a registered edition keeps the draft's template version (or the current
			// platform template's when there is no draft yet) instead of resetting it to 0.
			if row != nil {
				d.templateVersion = store.Int(row["template_version"])
			} else if tpl, err := s.DB.One(ctx, "SELECT version FROM config_artifact_template WHERE id=1"); err == nil {
				d.templateVersion = store.Int(tpl["version"])
			}
			return d, nil
		}
	} else if source != "" {
		return d, invalid("平台模板来源无效")
	}
	query := "SELECT version,content_encrypted FROM config_artifact_template WHERE id=1"
	if locking {
		query += " FOR UPDATE"
	}
	row, err := s.DB.One(ctx, query)
	if err != nil {
		return d, err
	}
	d.templateVersion = store.Int(row["version"])
	if app == 0 {
		d.version = d.templateVersion
	}
	d.origin = "ERP 标准模板"
	d.pack, err = s.decodeDraftPack(row["content_encrypted"])
	return d, err
}

func privateGlobalProperties(p *configartifact.Package) []string {
	private := map[string]bool{}
	for _, key := range p.PrivateGlobal {
		private[key] = true
	}
	secretRefs := configartifact.References(p.Secret)
	for k, v := range p.Global {
		if _, overlap := p.Secret[k]; overlap || sensitiveCatalogKeys[k] || secretRefs[k] {
			private[k] = true
		}
		for ref := range configartifact.References(map[string]string{k: v}) {
			if _, overlap := p.Secret[ref]; overlap || sensitiveCatalogKeys[ref] || secretRefs[ref] {
				private[k] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(private))
}

func (d artifactDraft) view(canReveal, reveal bool) contracts.ArtifactEditor {
	files := map[string]contracts.ArtifactEditorFile{}
	for group, b := range d.pack.EditableSources() {
		f := contracts.ArtifactEditorFile{Bytes: len(b), Count: len(d.pack.Global)}
		if group == "config_secret" {
			f.Count = len(d.pack.Secret)
			f.Protected = true
		} else {
			f.Protected = len(privateGlobalProperties(d.pack)) > 0
		}
		if !f.Protected || (canReveal && reveal) {
			v := configartifact.SourceText(b)
			f.Text = &v
		}
		files[group] = f
	}
	return contracts.ArtifactEditor{Version: d.version, TemplateVersion: d.templateVersion, Origin: d.origin, Files: files, CanReveal: canReveal}
}

var templateSecretRef = regexp.MustCompile("^\\$\\{[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,199}\\}$")

func (d artifactDraft) patch(raw any, template bool) (*configartifact.Package, error) {
	changes, ok := raw.(map[string]any)
	if !ok {
		return nil, invalid("请提交要修改的文件，可留空以沿用当前内容")
	}
	files := d.pack.EditableSources()
	for k, v := range changes {
		if k != "config_global" && k != "config_secret" {
			return nil, invalid("无法识别的配置文件")
		}
		if v == nil {
			delete(files, k)
			continue
		}
		encoded, ok := v.(string)
		if !ok || len(encoded) > base64.StdEncoding.EncodedLen(configartifact.MaxFile) {
			return nil, invalid("配置文件无效或超过 512 KiB")
		}
		b, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, invalid("配置文件的 Base64 编码无效")
		}
		files[k] = b
	}
	p, err := configartifact.FromFiles(files, "draft")
	if err != nil {
		return nil, invalid(err.Error())
	}
	// Preserve classification when editing only the file that shadowed existing private properties.
	if _, replaced := changes["config_global"]; !replaced && files["config_global"] != nil {
		p.PrivateGlobal = privateGlobalProperties(d.pack)
	}
	p.PrivateGlobal = privateGlobalProperties(p)
	if template {
		for _, v := range p.Secret {
			if !templateSecretRef.MatchString(v) {
				return nil, invalid("平台敏感模板请使用环境密钥引用")
			}
		}
		if len(p.PrivateGlobal) > 0 {
			return nil, invalid("请将平台模板的敏感属性移入敏感配置文件并使用环境引用")
		}
	}
	return p, nil
}

func (d artifactDraft) checkVersion(m store.Row) error {
	for _, f := range []struct {
		key     string
		current int64
	}{{"base_version", d.version}, {"template_version", d.templateVersion}} {
		num, ok := m[f.key].(json.Number)
		if !ok {
			return invalid("缺少有效的草稿或模板版本")
		}
		n, err := num.Int64()
		if err != nil || n < 0 {
			return invalid("草稿或模板版本无效")
		}
		if n != f.current {
			return conflict("草稿或来源模板已更新，请重新载入后再保存")
		}
	}
	return nil
}

func (s *Server) artifactEditor(q *Request) (any, error) {
	ctx := q.Context()
	app := int64(0)
	scope := store.Row{"scope_type": "global", "object_name": "ERP 应用配置制品模板"}
	canReveal := q.User.Can("secret.view")
	if q.R.PathValue("id") != "" {
		app = q.ID()
		r, err := s.get(ctx, "apps", app)
		if err != nil {
			return nil, err
		}
		project := store.Int(r["project_id"])
		if !q.User.In("project", project, "app.manage") {
			return nil, missing()
		}
		canReveal = q.User.In("project", project, "secret.view")
		scope = store.Row{"scope_type": "project", "scope_id": project, "object_name": r["name"]}
	} else if !q.User.Can("config.manage") {
		return nil, forbidden()
	}
	q.W.Header().Set("Cache-Control", "no-store")
	source := q.R.URL.Query().Get("source")
	if q.R.Method == http.MethodGet {
		d, err := s.loadArtifactDraft(ctx, app, source, false)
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
		d, err := s.loadArtifactDraft(ctx, app, source, false)
		if err != nil {
			return nil, err
		}
		if err = d.checkVersion(m); err != nil {
			return nil, err
		}
		action := "app.config_artifact.reveal"
		if app == 0 {
			action = "artifact_template.reveal"
		}
		if err = insertAudit(ctx, s.DB.SQL, q.User, action, strconv.FormatInt(app, 10), q.ClientIP(), auditContext(scope)); err != nil {
			return nil, err
		}
		return d.view(true, true), nil
	}
	var result any
	var audit string
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		ctx := store.ReadTransaction(ctx, tx)
		if app > 0 {
			if _, err := store.One(ctx, tx, "SELECT id FROM apps WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", app); err != nil {
				return err
			}
		}
		d, err := s.loadArtifactDraft(ctx, app, source, true)
		if err != nil {
			return err
		}
		if err = d.checkVersion(m); err != nil {
			return err
		}
		if strings.HasSuffix(q.R.URL.Path, "/publish") {
			if source != "" {
				return invalid("请先将来源文件保存为应用草稿")
			}
			// Publishing makes the draft the application's artifact; its units follow it. The platform names
			// the release unless the caller labels it, and publishing unchanged content keeps the current one.
			current, err := store.One(ctx, tx, "SELECT config_artifact_id FROM apps WHERE id=$1", app)
			if err != nil {
				return err
			}
			if id := store.Int(current["config_artifact_id"]); id > 0 {
				published, err := s.configArtifact(ctx, app, id)
				if err != nil {
					return err
				}
				if sameArtifactContent(published, d.pack) {
					row, err := store.One(ctx, tx, "SELECT "+artifactPublicColumns+" FROM app_config_artifacts WHERE id=$1", id)
					if err != nil {
						return err
					}
					// Republishing still brings any following unit that drifted back onto the current artifact.
					if _, err = publishAppArtifact(ctx, tx, app, id); err != nil {
						return err
					}
					row["current"] = true
					result = publicArtifact(row)
					return nil
				}
			}
			label := strings.TrimSpace(store.String(m["version"]))
			if label == "" {
				if label, err = nextArtifactLabel(ctx, tx, app, 0); err != nil {
					return err
				}
			} else if len(label) > 100 {
				return invalid("制品版本过长")
			}
			p, err := labelledArtifact(d.pack, label)
			if err != nil {
				return err
			}
			row, created, err := s.createArtifactVersion(ctx, tx, app, q.User.ID(), p, 0)
			if err != nil {
				return err
			}
			if _, err = publishAppArtifact(ctx, tx, app, store.Int(row["id"])); err != nil {
				return err
			}
			if created {
				audit = "app.config_artifact.upload"
			}
			row["current"] = true
			result = publicArtifact(row)
			return nil
		}
		p, err := d.patch(m["files"], app == 0)
		if err != nil {
			return err
		}
		cipher, err := s.Box.Encrypt(store.JSON(p))
		if err != nil {
			return err
		}
		d.pack = p
		if app == 0 {
			_, err = tx.ExecContext(ctx, "UPDATE config_artifact_template SET version=version+1,content_encrypted=$1 WHERE id=1", cipher)
			d.templateVersion++
			audit = "artifact_template.save"
		} else {
			if d.version == 0 {
				_, err = tx.ExecContext(ctx, "INSERT INTO app_config_artifact_drafts(app_id,version,template_version,content_encrypted) VALUES($1,1,$2,$3)", app, d.templateVersion, cipher)
			} else {
				_, err = tx.ExecContext(ctx, "UPDATE app_config_artifact_drafts SET version=version+1,template_version=$2,content_encrypted=$3 WHERE app_id=$1", app, d.templateVersion, cipher)
			}
			d.origin = "应用草稿"
			audit = "app.config_artifact.draft"
		}
		if err != nil {
			return err
		}
		d.version++
		result = d.view(canReveal, false)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if audit != "" {
		q.AuditContext(audit, app, scope)
	}
	return result, nil
}
