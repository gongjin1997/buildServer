package server

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/store"
)

type recycleReference struct {
	kind, message, statement string
}

// unknown 表示结果待核对：回收或删除连接后就无法再核对，必须与进行中的任务一样阻止（SEC-01）。
const activeBuilds = "('uploading','queued','running','unknown')"
const activeDeployments = "('pending_approval','queued','applying','verifying','unknown')"

func recycleReferences(ctx context.Context, tx *sql.Tx, object recycleObject, selected map[contracts.RecycleTarget]bool) ([]string, error) {
	var refs []recycleReference
	add := func(kind, message, sql string) {
		refs = append(refs, recycleReference{kind, message, sql})
	}
	build, release, prepare := "仍有未完成或待核对的镜像构建，请先完成或在构建详情核对", "仍有未完成或待核对的发布，请先在发布详情核对", "仍有进行中的资源准备"
	switch object.Type {
	case "project", "app", "environment", "user":
		column := map[string]string{"project": "project_id", "app": "app_id", "environment": "environment_id", "user": "created_by"}[object.Type]
		add("", build, "SELECT id FROM jobs WHERE "+column+"=$1 AND status IN "+activeBuilds)
	}
	switch object.Type {
	case "project", "app", "namespace", "service", "user":
		column := map[string]string{"project": "project_id", "app": "app_id", "namespace": "namespace_id", "service": "service_id", "user": "created_by"}[object.Type]
		add("", release, "SELECT id FROM deployments WHERE "+column+"=$1 AND status IN "+activeDeployments)
	}
	switch object.Type {
	case "service":
		add("", "配置发布批次仍在处理此服务",
			"SELECT i.id FROM config_release_items i JOIN config_releases r ON r.id=i.release_id WHERE i.service_id=$1 AND r.status='running' AND i.status IN ('waiting','deploying')")
	case "environment", "user":
		column := map[string]string{"environment": "environment_id", "user": "created_by"}[object.Type]
		add("", "仍有未结束的配置发布批次", "SELECT id FROM config_releases WHERE "+column+"=$1 AND status='running'")
	}
	switch object.Type {
	case "environment", "namespace", "cluster", "resource", "registry", "user":
		column := map[string]string{"environment": "environment_id", "namespace": "namespace_id", "cluster": "cluster_id", "resource": "registry_id", "registry": "registry_id", "user": "created_by"}[object.Type]
		add("", prepare, "SELECT id FROM environment_preparations WHERE "+column+"=$1 AND status='queued'")
	}
	switch object.Type {
	case "namespace":
		add("environment", "命名空间仍被环境资源申请引用，请先解除绑定",
			"SELECT e.id FROM environment_selections s JOIN environments e ON e.id=s.environment_id WHERE s.target_type='namespace' AND s.target_id=$1 AND e.deleted_at IS NULL")
	case "cluster":
		add("namespace", "集群仍有在用的命名空间",
			"SELECT id FROM namespaces WHERE cluster_id=$1 AND deleted_at IS NULL")
		add("environment", "集群仍被环境绑定，请先替换连接",
			"SELECT e.id FROM environment_selections s JOIN environments e ON e.id=s.environment_id WHERE s.target_type='cluster' AND s.target_id=$1 AND e.deleted_at IS NULL")
		add("", release,
			"SELECT d.id FROM deployment_cluster_snapshots s JOIN deployments d ON d.id=s.deployment_id WHERE s.cluster_id=$1 AND d.status IN "+activeDeployments)
	case "registry":
		add("project", "仓库仍有项目组织授权，请先解除绑定",
			"SELECT p.id FROM project_registry_orgs g JOIN projects p ON p.id=g.project_id WHERE g.registry_id=$1 AND p.deleted_at IS NULL")
		add("environment", "仓库仍作为环境基础镜像拉取连接，请先替换连接",
			"SELECT id FROM environments WHERE erp_base_registry_id=$1 AND deleted_at IS NULL")
		add("", build, "SELECT id FROM jobs WHERE (registry_id=$1 OR base_registry_id=$1) AND status IN "+activeBuilds)
		add("", release, "SELECT id FROM deployments WHERE (registry_id=$1 OR source_registry_id=$1) AND status IN "+activeDeployments)
	case "certificate":
		add("service", "证书仍被在用服务引用，请先解除挂载",
			"SELECT s.id FROM unit_certificates b JOIN services s ON s.id=b.service_id AND s.deleted_at IS NULL WHERE b.certificate_id=$1")
		add("app", "证书仍被在用的应用模板引用，请先解除挂载",
			"SELECT a.id FROM app_template_certificates b JOIN apps a ON a.id=b.app_id AND a.deleted_at IS NULL JOIN environments e ON e.id=b.environment_id AND e.deleted_at IS NULL WHERE b.certificate_id=$1")
		add("config_set", "证书仍被当前配置集版本引用，请先更新配置",
			`SELECT c.id FROM config_certificate_refs b JOIN config_sets c ON c.current_version_id=b.config_set_version_id
			WHERE b.certificate_id=$1 AND c.deleted_at IS NULL AND (
				c.scope_type='platform' OR (c.scope_type='environment' AND EXISTS(SELECT 1 FROM environments e WHERE e.id=c.scope_id AND e.deleted_at IS NULL))
				OR (c.scope_type='project' AND EXISTS(SELECT 1 FROM projects p WHERE p.id=c.scope_id AND p.deleted_at IS NULL))
				OR (c.scope_type='namespace' AND EXISTS(SELECT 1 FROM namespaces n WHERE n.id=c.scope_id AND n.deleted_at IS NULL))
				OR (c.scope_type='service' AND EXISTS(SELECT 1 FROM services s WHERE s.id=c.scope_id AND s.deleted_at IS NULL)))`)
		add("environment", "证书仍被环境资源申请引用，请先解除绑定",
			"SELECT e.id FROM environment_selections s JOIN environments e ON e.id=s.environment_id WHERE s.target_type='certificate' AND s.target_id=$1 AND e.deleted_at IS NULL")
	case "workload_template":
		add("environment", "模板版本仍是活动环境的默认值，请先更换默认模板",
			"SELECT e.id FROM environments e JOIN workload_template_versions v ON v.id=e.workload_template_version_id WHERE v.template_id=$1 AND e.deleted_at IS NULL")
	}
	if object.Type == "registry" || object.Type == "resource" {
		add("service", "资源仍被在用的服务绑定，请先解除绑定",
			"SELECT s.id FROM service_resource_bindings b JOIN services s ON s.id=b.service_id WHERE b.resource_id=$1 AND s.deleted_at IS NULL")
		add("resource", "资源仍被其他活动资源引用，请先解除依赖",
			`SELECT r.id FROM resources r WHERE r.deleted_at IS NULL AND (r.type<>'swr' OR r.scope_type<>'platform')
				AND (r.parent_id=$1 OR EXISTS(SELECT 1 FROM resource_dependencies d WHERE d.resource_id=r.id AND d.dependency_id=$1))
				AND (r.scope_type='platform' OR (r.scope_type='environment' AND EXISTS(SELECT 1 FROM environments e WHERE e.id=r.scope_id AND e.deleted_at IS NULL))
				 OR (r.scope_type='namespace' AND EXISTS(SELECT 1 FROM namespaces n WHERE n.id=r.scope_id AND n.deleted_at IS NULL)))`)
		add("environment", "资源仍被环境资源申请绑定，请先解除绑定",
			"SELECT e.id FROM environment_selections s JOIN environments e ON e.id=s.environment_id WHERE s.target_type NOT IN ('namespace','cluster','certificate') AND s.target_id=$1 AND e.deleted_at IS NULL")
	}
	var messages []string
	for _, ref := range refs {
		rows, err := store.Query(ctx, tx, ref.statement, object.ID)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if !selected[contracts.RecycleTarget{Type: ref.kind, ID: store.Int(row["id"])}] {
				messages = append(messages, ref.message)
				break
			}
		}
	}
	extra, err := recycleDocumentReferences(ctx, tx, object, selected)
	return append(messages, extra...), err
}

func recycleDocumentReferences(ctx context.Context, tx *sql.Tx, object recycleObject, selected map[contracts.RecycleTarget]bool) ([]string, error) {
	var messages []string
	switch object.Type {
	case "resource", "registry", "certificate", "cluster", "namespace":
		rows, err := store.Query(ctx, tx, `SELECT c.id,c.environment_id,c.app_id,c.bindings FROM environment_catalog c
			JOIN environments e ON e.id=c.environment_id AND e.deleted_at IS NULL
			LEFT JOIN apps a ON a.id=c.app_id AND a.deleted_at IS NULL
			WHERE c.deleted_at IS NULL AND c.bindings<>'[]' AND (c.app_id=0 OR a.id IS NOT NULL)`)
		if err != nil {
			return nil, err
		}
		used := false
		for _, row := range rows {
			if selected[contracts.RecycleTarget{Type: "environment", ID: store.Int(row["environment_id"])}] ||
				selected[contracts.RecycleTarget{Type: "app", ID: store.Int(row["app_id"])}] ||
				selected[contracts.RecycleTarget{Type: "config_field", ID: store.Int(row["id"])}] {
				continue
			}
			for _, raw := range store.Array(row["bindings"]) {
				pin := store.Object(raw)
				kind := store.String(pin["type"])
				switch object.Type {
				case "resource", "registry":
					if kind == "namespace" || kind == "cluster" || kind == "certificate" {
						continue
					}
				default:
					if kind != object.Type {
						continue
					}
				}
				used = used || store.Int(pin["id"]) == object.ID
				for _, link := range store.Array(pin["chain"]) {
					used = used || store.Int(store.Object(link)["resource_id"]) == object.ID
				}
			}
		}
		if used {
			messages = append(messages, "仍被其他活动配置项引用，请先解除绑定")
		}
	}
	switch object.Type {
	case "resource", "registry":
		pins, err := store.Query(ctx, tx, `SELECT b.service_id,b.pinned_chain FROM service_resource_bindings b
			JOIN services s ON s.id=b.service_id AND s.deleted_at IS NULL WHERE b.pinned_chain<>'[]'`)
		if err != nil {
			return nil, err
		}
	pinned:
		for _, row := range pins {
			if selected[contracts.RecycleTarget{Type: "service", ID: store.Int(row["service_id"])}] {
				continue
			}
			for _, link := range store.Array(row["pinned_chain"]) {
				if store.Int(store.Object(link)["resource_id"]) == object.ID {
					messages = append(messages, "资源仍被活动部署单元的固定依赖引用")
					break pinned
				}
			}
		}
		rows, err := store.Query(ctx, tx, `SELECT id,'environment' AS kind,ingress FROM environments WHERE deleted_at IS NULL
			UNION ALL SELECT n.id,'namespace' AS kind,p.ingress FROM environment_profiles p JOIN namespaces n ON n.id=p.namespace_id AND n.deleted_at IS NULL`)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			ref := contracts.RecycleTarget{Type: store.String(row["kind"]), ID: store.Int(row["id"])}
			if !selected[ref] && ingressUses(store.Object(row["ingress"]), object.ID) {
				messages = append(messages, "资源仍被活动的入口配置引用")
				break
			}
		}
	case "certificate":
		rows, err := store.Query(ctx, tx, `SELECT i.environment_id,i.payload FROM environment_inherited i
			JOIN environments e ON e.id=i.environment_id AND e.deleted_at IS NULL AND e.isolation_status='ready' WHERE i.family='config'`)
		if err != nil {
			return nil, err
		}
	outer:
		for _, row := range rows {
			if selected[contracts.RecycleTarget{Type: "environment", ID: store.Int(row["environment_id"])}] {
				continue
			}
			for _, item := range store.Array(store.Object(row["payload"])["entries"]) {
				if store.Int(store.Object(item)["certificate_id"]) == object.ID {
					messages = append(messages, "证书仍被活动环境的固定配置引用")
					break outer
				}
			}
		}
	case "workload_template":
		versions, err := store.Query(ctx, tx, "SELECT id FROM workload_template_versions WHERE template_id=$1", object.ID)
		if err != nil {
			return nil, err
		}
		ids := map[int64]bool{}
		for _, version := range versions {
			ids[store.Int(version["id"])] = true
		}
		rows, err := store.Query(ctx, tx, `SELECT t.app_id,t.environment_id,t.spec FROM environment_app_templates t
			JOIN apps a ON a.id=t.app_id AND a.deleted_at IS NULL JOIN environments e ON e.id=t.environment_id AND e.deleted_at IS NULL`)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			app := contracts.RecycleTarget{Type: "app", ID: store.Int(row["app_id"])}
			env := contracts.RecycleTarget{Type: "environment", ID: store.Int(row["environment_id"])}
			if ids[store.Int(store.Object(row["spec"])["workload_template_version_id"])] && !selected[app] && !selected[env] {
				messages = append(messages, "活动的应用模板正在使用此版本，请先更换模板")
				break
			}
		}
	case "config_field":
		if !selected[contracts.RecycleTarget{Type: "environment", ID: object.ScopeID}] {
			used, err := reusableFieldInUse(ctx, tx, object, selected)
			if err != nil {
				return nil, err
			}
			if used {
				messages = append(messages, "配置项仍被活动部署单元或模板声明为必需")
			}
		}
	}
	return messages, nil
}

func reusableFieldInUse(ctx context.Context, tx *sql.Tx, object recycleObject, selected map[contracts.RecycleTarget]bool) (bool, error) {
	key := store.String(object.row["key_name"])
	owner := store.Int(store.Object(object.row["definition"])["owner_unit"])
	app := store.Int(object.row["app_id"])
	rows, err := store.Query(ctx, tx, `SELECT s.id,s.app_id,r.spec_json,CAST(a.manifest AS text) AS manifest,p.profile,p.required_params,u.referenced,w.definition AS workload_definition
		FROM services s JOIN namespaces n ON n.id=s.namespace_id AND n.deleted_at IS NULL
		LEFT JOIN service_revisions r ON r.id=s.current_revision_id LEFT JOIN app_config_artifacts a ON a.id=s.config_artifact_version_id
		LEFT JOIN workload_template_versions w ON w.id=r.workload_template_version_id
		LEFT JOIN environment_profiles p ON p.namespace_id=n.id LEFT JOIN unit_config_values u ON u.service_id=s.id AND u.field_id=$1
		WHERE n.environment_id=$2 AND s.deleted_at IS NULL AND ($3=0 OR s.id=$3) AND ($4=0 OR s.app_id=$4)`, object.ID, object.ScopeID, owner, app)
	if err != nil {
		return false, err
	}
	references := func(value any) bool {
		refs := catalogReferences{keys: map[string]bool{}, candidateKeys: map[string]bool{key: true}, ids: map[int64]bool{}, templates: map[int64]bool{}, artifacts: map[int64]bool{}}
		refs.addJSON(map[string]any(store.Object(value)))
		return refs.keys[key] || refs.ids[object.ID]
	}
	for _, row := range rows {
		if selected[contracts.RecycleTarget{Type: "service", ID: store.Int(row["id"])}] {
			continue
		}
		if store.Bool(row["referenced"]) || slices.Contains(store.Strings(row["required_params"]), key) ||
			references(row["spec_json"]) || references(row["manifest"]) || references(row["profile"]) || references(row["workload_definition"]) {
			return true, nil
		}
	}
	if owner > 0 {
		return false, nil
	}
	templates, err := store.Query(ctx, tx, `SELECT t.app_id,t.spec FROM environment_app_templates t JOIN apps a ON a.id=t.app_id AND a.deleted_at IS NULL
		WHERE t.environment_id=$1 AND ($2=0 OR t.app_id=$2)`, object.ScopeID, app)
	if err != nil {
		return false, err
	}
	for _, row := range templates {
		if selected[contracts.RecycleTarget{Type: "app", ID: store.Int(row["app_id"])}] {
			continue
		}
		if references(row["spec"]) {
			return true, nil
		}
		if version := store.Int(store.Object(row["spec"])["workload_template_version_id"]); version > 0 {
			def, err := store.One(ctx, tx, "SELECT definition FROM workload_template_versions WHERE id=$1", version)
			if err != nil {
				return false, err
			}
			if references(def["definition"]) {
				return true, nil
			}
		}
	}
	envTemplate, err := store.Query(ctx, tx, "SELECT v.definition FROM environments e JOIN workload_template_versions v ON v.id=COALESCE(e.workload_template_version_id,"+currentBuiltinVersion+") WHERE e.id=$1 AND e.deleted_at IS NULL", object.ScopeID)
	if err != nil {
		return false, err
	}
	for _, row := range envTemplate {
		if references(row["definition"]) {
			return true, nil
		}
	}
	return false, nil
}

func recycleReferenceState(object recycleObject) string {
	fields := store.Row{}
	for _, field := range strings.Fields("name slug code scope_type scope_id updated_at version current_revision_id unit_version current_version_id draft_version workload_template_generation deleted_at enabled project_id app_id namespace_id cluster_id environment_id parent_id") {
		fields[field] = object.row[field]
	}
	return fmt.Sprintf("%s:%s", recycleObjectKey(object.RecycleTarget), store.Digest(fields))
}
