package server

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

type requirement struct {
	Key      string   `json:"key"`
	Type     string   `json:"type"`
	Name     string   `json:"name,omitempty"`
	Label    string   `json:"label"`
	Required bool     `json:"required"`
	Hint     string   `json:"hint,omitempty"`
	Actions  []string `json:"actions"`
}

var requestKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,127}$`)

var resourceTypeAliases = map[string]string{"cce_cluster": "cluster", "registry": "swr", "ingress_elb": "elb", "redis_cluster": "redis", "iam": "iam_endpoint"}

func resourceDeclaration(raw any) (typ, name string) {
	if value, ok := raw.(string); ok {
		typ = value
	} else {
		row := store.Object(raw)
		typ, name = store.String(row["type"]), store.String(row["name"])
		if typ == "" {
			typ, name = name, ""
		}
	}
	if alias := resourceTypeAliases[typ]; alias != "" {
		typ = alias
	}
	return typ, name
}

func resourceRequirementKey(typ, name string) string {
	if name != "" {
		return typ + "/" + name
	}
	return typ
}

func requirements(raw any, platform string) []requirement {
	labels := map[string]string{"cluster": "目标集群", "namespace": "命名空间", "swr": "镜像拉取仓库", "image_secret": "镜像拉取 Secret", "elb": "入口 ELB", "elb_certificate": "入口 ELB 证书"}
	hints := map[string]string{"elb": "通用 IngressClass 在命名空间部署档案中设置。", "elb_certificate": "已有云负载均衡实例使用此证书标识。"}
	if platform == "hcs" || platform == "cce" {
		labels["cluster"] = "目标 CCE 集群"
		hints["elb"] = "HCS 入口使用 ELB 实例 ID 和类型。"
		hints["elb_certificate"] = "渲染入口时使用云证书实例 ID。"
	}
	result := []requirement{}
	index := map[string]int{}
	add := func(typ, name string, required bool) {
		if typ == "" {
			return
		}
		key := resourceRequirementKey(typ, name)
		label := labels[typ]
		if label == "" {
			label = store.String(delivery.ResourceTypes[typ]["label"])
		}
		if label == "" {
			label = typ
		}
		if typ == "namespace" && name == "" {
			label = "默认检测命名空间"
		}
		if name != "" {
			label += " · " + name
		}
		if i, ok := index[key]; ok {
			result[i].Required = result[i].Required || required
			return
		}
		index[key] = len(result)
		result = append(result, requirement{Key: key, Type: typ, Name: name, Label: label, Required: required, Hint: hints[typ], Actions: resourceActions(typ)})
	}
	// Platform presets follow XAC's resource types: there is no image pull secret item. Workloads reference the
	// secret named by the deployment parameter image.pull_secret (default-secret, which CCE creates in every
	// namespace); an environment can still declare image_secret explicitly.
	for _, t := range []string{"cluster", "namespace", "swr", "elb", "elb_certificate", "nginx", "gauss_cluster", "gauss_db", "redis", "etcd", "kafka", "mqs", "obs", "iam_endpoint"} {
		add(t, "", t == "cluster" || t == "namespace")
	}
	for _, item := range store.Array(raw) {
		typ, name := resourceDeclaration(item)
		required := store.Object(item)["required"]
		add(typ, name, required == nil || store.Bool(required))
	}
	return result
}

func resourceActions(typ string) []string {
	switch typ {
	case "cluster":
		return []string{"reference", "check"}
	case "namespace", "image_secret":
		return []string{"reference", "check", "prepare"}
	}
	if _, ok := delivery.ResourceTypes[typ]; ok {
		return []string{"register", "bind", "check"}
	}
	return []string{}
}

func (s *Server) requirementCandidates(q *Request, env int64) (map[string][]store.Row, error) {
	ctx := q.Context()
	out := map[string][]store.Row{}
	ns, e := s.DB.Query(ctx, "SELECT n.id,n.name,n.cluster_id,n.environment_id,n.updated_at AS version,c.name AS cluster_name,c.tiers,c.enabled AS cluster_enabled,c.status AS cluster_status FROM namespaces n JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL WHERE n.deleted_at IS NULL AND (n.environment_id IS NULL OR n.environment_id=$1) ORDER BY n.name,n.id", env)
	if e != nil {
		return nil, e
	}
	visibleClusters := map[int64]bool{}
	for _, n := range ns {
		if !q.User.In("namespace", store.Int(n["id"]), "namespace.view") && !q.User.In("environment", q.ID(), "environment.config") {
			continue
		}
		visibleClusters[store.Int(n["cluster_id"])] = true
		out["namespace"] = append(out["namespace"], n)
	}
	clusters, e := s.DB.Query(ctx, "SELECT id,name,status,version,tiers,enabled FROM clusters WHERE deleted_at IS NULL AND enabled=TRUE AND status<>'draft' ORDER BY name,id")
	if e != nil {
		return nil, e
	}
	for _, c := range clusters {
		if visibleClusters[store.Int(c["id"])] || q.User.In("environment", q.ID(), "cluster.manage") {
			out["cluster"] = append(out["cluster"], c)
		}
	}
	if !q.User.Any("resource.view") {
		return out, nil
	}
	rows, e := s.DB.Query(ctx, `SELECT r.id,r.name,r.type,r.scope_type,r.scope_id,v.number AS version,n.environment_id,p.tiers
 FROM resources r JOIN resource_versions v ON v.id=r.current_version_id LEFT JOIN registry_connections p ON p.resource_id=r.id LEFT JOIN namespaces n ON r.scope_type='namespace' AND n.id=r.scope_id AND n.deleted_at IS NULL
 WHERE r.deleted_at IS NULL AND (p.resource_id IS NULL OR (p.enabled=TRUE AND p.status<>'draft')) AND (r.scope_type='platform' OR (r.scope_type='environment' AND r.scope_id=$1) OR (r.scope_type='namespace' AND n.environment_id=$1)) ORDER BY r.name,r.id`, env)
	if e != nil {
		return nil, e
	}
	for _, r := range rows {
		if s.resourceAllowed(q, r, false) {
			key := store.String(r["type"])
			out[key] = append(out[key], r)
		}
	}
	return out, nil
}

func (s *Server) environmentSelection(ctx context.Context, env int64) (store.Row, error) {
	rows, e := s.DB.Query(ctx, "SELECT requirement,target_id FROM environment_selections WHERE environment_id=$1", env)
	if e != nil {
		return nil, e
	}
	selected := store.Row{}
	for _, r := range rows {
		selected[store.String(r["requirement"])] = r["target_id"]
	}
	return selected, nil
}

// The active profile and current registry version, not a historical receipt alone, determine readiness.
func (s *Server) environmentPullSecrets(q *Request, env int64) ([]store.Row, error) {
	rows, err := s.DB.Query(q.Context(), `SELECT p.id,p.secret_name AS name,p.namespace_id,p.registry_id,p.registry_version,p.secret_mode,ep.profile AS effective_profile,ep.version
		FROM environment_preparations p JOIN environment_profiles ep ON ep.namespace_id=p.namespace_id
		JOIN namespaces n ON n.id=p.namespace_id AND n.environment_id=p.environment_id AND n.deleted_at IS NULL
		WHERE p.environment_id=$1 AND p.status='success' AND p.secret_mode<>'namespace' ORDER BY p.id DESC`, env)
	if err != nil {
		return nil, err
	}
	current := []store.Row{}
	seen := map[int64]bool{}
	for _, row := range rows {
		ns := store.Int(row["namespace_id"])
		if seen[ns] || (!q.User.In("environment", q.ID(), "environment.config") && !q.User.In("namespace", ns, "namespace.view")) {
			continue
		}
		if store.Object(row["effective_profile"])["image_pull_secret"] != row["name"] {
			continue
		}
		seen[ns] = true
		delete(row, "effective_profile")
		current = append(current, row)
	}
	return current, nil
}

func (s *Server) readiness(q *Request, env int64, raw any, platform string, selected store.Row, tier string) (store.Row, error) {
	candidates, e := s.requirementCandidates(q, env)
	if e != nil {
		return nil, e
	}
	selections, err := s.DB.Query(q.Context(), "SELECT requirement,target_organization FROM environment_selections WHERE environment_id=$1", env)
	if err != nil {
		return nil, err
	}
	organizations := map[string]any{}
	for _, r := range selections {
		organizations[store.String(r["requirement"])] = r["target_organization"]
	}
	// Only the latest check of each requirement matters (OLD-ENV-13).
	checks, e := s.DB.Query(q.Context(), "SELECT requirement,target_id,target_version,status,message,checked_at FROM environment_checks WHERE id IN (SELECT MAX(id) FROM environment_checks WHERE environment_id=$1 GROUP BY requirement) ORDER BY id DESC", env)
	if e != nil {
		return nil, e
	}
	latest := map[string]store.Row{}
	for _, c := range checks {
		key := store.String(c["requirement"])
		if latest[key] == nil {
			latest[key] = c
		}
	}
	items, missingKeys := []any{}, []any{}
	var defaultNamespace int64
	var inferredRegistry store.Row
	var pullSecrets []store.Row
	if env > 0 {
		pullSecrets, err = s.environmentPullSecrets(q, env)
		if err != nil {
			return nil, err
		}
	}
	for _, req := range requirements(raw, platform) {
		options := []store.Row{}
		var chosen store.Row
		id := store.Int(selected[req.Key])
		for _, r := range candidates[req.Type] {
			if !usableInTier(r["tiers"], tier) || (req.Type == "namespace" && (!store.Bool(r["cluster_enabled"]) || r["cluster_status"] == "draft")) {
				continue
			}
			if req.Name != "" && store.String(r["name"]) != req.Name {
				continue
			}
			if req.Type == "namespace" && store.Int(selected["cluster"]) > 0 && store.Int(r["cluster_id"]) != store.Int(selected["cluster"]) {
				continue
			}
			options = append(options, r)
			if id == store.Int(r["id"]) {
				chosen = r
			}
		}
		// An existing environment can use its sole registered namespace without rewriting its associations.
		if id == 0 && env > 0 && req.Type == "namespace" {
			for _, n := range options {
				if store.Int(n["environment_id"]) == env && (store.Int(selected["cluster"]) == 0 || store.Int(selected["cluster"]) == store.Int(n["cluster_id"])) {
					if chosen != nil {
						chosen = nil
						break
					}
					chosen = n
				}
			}
		}
		if id == 0 && env > 0 && req.Type == "cluster" {
			var cid int64
			for _, n := range candidates["namespace"] {
				if store.Int(n["environment_id"]) != env {
					continue
				}
				v := store.Int(n["cluster_id"])
				if cid != 0 && cid != v {
					cid = 0
					break
				}
				cid = v
			}
			for _, c := range options {
				if store.Int(c["id"]) == cid {
					chosen = c
				}
			}
		}
		status, reason := "missing", "尚未选择可用资源"
		if chosen != nil {
			status, reason = "configured", "已关联本地记录"
		} else if id > 0 {
			reason = s.staleSelectionReason(q.Context(), req.Type, id)
		} else if !req.Required {
			status, reason = "optional", "按需选择"
		}
		if req.Key == "namespace" && chosen != nil {
			defaultNamespace = store.Int(chosen["id"])
		}
		if req.Key == "swr" && chosen != nil {
			inferredRegistry = chosen
		}
		preparedCount := 0
		if req.Type == "image_secret" {
			reason = "需要在目标命名空间准备或引用拉取 Secret"
			for _, receipt := range pullSecrets {
				ns := store.Int(receipt["namespace_id"])
				if receipt["secret_mode"] == "manage" && inferredRegistry != nil &&
					(store.Int(receipt["registry_id"]) != store.Int(inferredRegistry["id"]) || store.Int(receipt["registry_version"]) != store.Int(inferredRegistry["version"])) {
					if ns == defaultNamespace {
						reason = "拉取仓库配置已变更，需要重新准备"
					}
					continue
				}
				if req.Name != "" && req.Name != store.String(receipt["name"]) {
					continue
				}
				preparedCount++
				if ns == defaultNamespace {
					chosen, status, reason = receipt, "configured", "已有准备回执"
				}
			}
		}
		if len(req.Actions) == 0 {
			status = "unsupported"
			reason = "预置保留此类型，SWR 尚无对应适配器"
		}
		if req.Required && (status == "missing" || status == "unsupported") {
			missingKeys = append(missingKeys, req.Key)
		}
		item := store.Row{"key": req.Key, "type": req.Type, "label": req.Label, "hint": req.Hint, "actions": req.Actions, "required": req.Required, "options": options, "selected_id": id, "target": chosen, "status": status, "reason": reason, "check_status": "untested"}
		if req.Key == "image_secret" {
			item["prepared_namespace_count"] = preparedCount
		}
		if req.Key == "swr" && organizations[req.Key] != nil {
			item["target_organization"] = organizations[req.Key]
		}
		effectiveVersion := ""
		if chosen != nil {
			effectiveVersion = store.String(chosen["version"])
		}
		if c := latest[req.Key]; c != nil && chosen != nil && store.Int(c["target_id"]) == store.Int(chosen["id"]) && store.String(c["target_version"]) == effectiveVersion {
			item["check_status"] = c["status"]
			item["check"] = c
		}
		items = append(items, item)
	}
	return store.Row{"items": items, "missing": missingKeys}, nil
}

// Why a stored selection no longer resolves. A cluster whose connection was never completed (or was
// disabled) is the common case and has its own remedy, so name it instead of calling the reference stale.
func (s *Server) staleSelectionReason(ctx context.Context, typ string, id int64) string {
	if typ == "cluster" {
		if c, err := s.DB.One(ctx, "SELECT name,enabled,status FROM clusters WHERE id=$1 AND deleted_at IS NULL", id); err == nil {
			name := "「" + store.String(c["name"]) + "」"
			switch {
			case c["status"] == "draft":
				return "集群" + name + "的连接尚未配置"
			case !store.Bool(c["enabled"]):
				return "集群" + name + "已停用"
			}
			return "集群" + name + "不适用于当前环境级别"
		}
	}
	return "原引用已失效或无权访问"
}

func publicRequestEntries(raw any) []any {
	entries := []any{}
	for _, v := range store.Array(raw) {
		r := store.Clone(store.Object(v))
		if store.Bool(r["secret"]) {
			delete(r, "ciphertext")
			delete(r, "value")
			r["has_value"] = true
		}
		entries = append(entries, r)
	}
	return entries
}

func (s *Server) saveEnvironmentRequest(q *Request, tx *sql.Tx, env int64, m, plan store.Row) error {
	ctx := q.Context()
	environment, e := store.One(ctx, tx, "SELECT id,tier,ingress,required_resources,platform FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", env)
	if e != nil {
		return e
	}
	rows, e := store.Query(ctx, tx, "SELECT entries,version FROM environment_requests WHERE environment_id=$1", env)
	if e != nil {
		return e
	}
	if _, ok := m["selections"].(map[string]any); !ok && m["selections"] != nil {
		return invalid("资源引用必须为对象")
	}
	if _, ok := m["entries"].([]any); !ok && m["entries"] != nil {
		return invalid("申请参数必须为数组")
	}
	var version int64
	old := map[string]store.Row{}
	if len(rows) > 0 {
		version = store.Int(rows[0]["version"])
		for _, v := range store.Array(rows[0]["entries"]) {
			r := store.Object(v)
			old[store.String(r["key"])] = r
		}
	}
	if version != store.Int(m["base_version"]) {
		return conflict("资源申请已更新，请刷新后重试")
	}
	runtimeRows, err := store.Query(ctx, tx, "SELECT c.kind,v.entries FROM config_sets c JOIN config_set_versions v ON v.id=c.current_version_id WHERE c.scope_type='environment' AND c.scope_id=$1 AND c.level IN ('default','global') AND c.kind IN ('env','secret_env') AND c.deleted_at IS NULL", env)
	if err != nil {
		return err
	}
	runtimeKeys := map[string]bool{}
	for _, row := range runtimeRows {
		for _, entry := range store.Array(row["entries"]) {
			runtimeKeys[store.String(row["kind"])+"/"+store.String(store.Object(entry)["key"])] = true
		}
	}
	entries := []any{}
	seen := map[string]bool{}
	for _, v := range store.Array(m["entries"]) {
		data := store.Object(v)
		k := strings.TrimSpace(store.String(data["key"]))
		if !requestKey.MatchString(k) || seen[k] {
			return invalid("申请参数名称无效或重复")
		}
		seen[k] = true
		secret := store.Bool(data["secret"])
		if (sensitiveCatalogKeys[k] || store.Bool(old[k]["secret"])) && !secret {
			return invalid("请将 " + k + " 作为敏感参数填写")
		}
		kind := "env"
		if secret {
			kind = "secret_env"
		}
		if runtimeKeys[kind+"/"+k] {
			return conflict("申请参数与环境运行配置重名：" + k)
		}
		r := store.Row{"key": k, "secret": secret, "description": store.String(data["description"])}
		value, ok := data["value"].(string)
		if len(value) > 20480 || len(store.String(r["description"])) > 512 {
			return invalid("申请参数过长")
		}
		if secret {
			if !q.User.In("environment", env, "secret.manage") && !(store.Bool(data["keep"]) && old[k]["ciphertext"] != nil) {
				return forbidden()
			}
			if store.Bool(data["keep"]) && old[k]["ciphertext"] != nil {
				r["ciphertext"] = old[k]["ciphertext"]
			} else if ok && value != "" {
				if strings.Trim(value, "*") == "" {
					return invalid("请输入实际敏感值")
				}
				cipher, err := s.Box.Encrypt(value)
				if err != nil {
					return err
				}
				r["ciphertext"] = cipher
			} else {
				return invalid("请填写敏感参数或保留原内容")
			}
		} else {
			r["value"] = value
		}
		entries = append(entries, r)
	}
	if !q.User.In("environment", env, "secret.manage") {
		for key, item := range old {
			if store.Bool(item["secret"]) && !seen[key] {
				return forbidden()
			}
		}
	}
	if err := syncRequestDirectory(ctx, tx, env, entries, old); err != nil {
		return err
	}
	if len(entries) > 1000 {
		return invalid("最多保存 1000 项申请参数")
	}
	selected := store.Object(m["selections"])
	allowed := map[string]string{}
	for _, req := range requirements(environment["required_resources"], store.String(environment["platform"])) {
		allowed[req.Key] = req.Type
	}
	previous, err := store.Query(ctx, tx, "SELECT requirement FROM environment_selections WHERE environment_id=$1 AND requirement IN ('elb','elb_certificate')", env)
	if err != nil {
		return err
	}
	oldSelected := map[string]bool{}
	for _, r := range previous {
		oldSelected[store.String(r["requirement"])] = true
	}
	oldSelections, err := store.Query(ctx, tx, "SELECT requirement,target_id,target_organization FROM environment_selections WHERE environment_id=$1", env)
	if err != nil {
		return err
	}
	previousSelections := map[string]store.Row{}
	for _, r := range oldSelections {
		previousSelections[store.String(r["requirement"])] = r
	}
	targets := map[string]store.Row{}
	for _, raw := range store.Array(plan["items"]) {
		row := store.Object(raw)
		targets[store.String(row["key"])] = store.Object(row["target"])
	}
	// An inaccessible old reference should be repairable independently of other
	// slots and INIT parameters. Preserve only its exact existing association.
	keep := map[string]bool{}
	for key, prev := range previousSelections {
		id := store.Int(selected[key])
		sameTarget := id > 0 && id == store.Int(prev["target_id"])
		sameCluster := store.Int(selected["cluster"]) == store.Int(previousSelections["cluster"]["target_id"])
		organization, hasOrganization := m["target_organization"]
		sameOrg := !hasOrganization || store.String(organization) == store.String(prev["target_organization"])
		if sameTarget && allowed[key] != "" && store.Int(targets[key]["id"]) != id &&
			(allowed[key] != "namespace" || sameCluster) && (key != "swr" || sameOrg) {
			keep[key] = true
			continue
		}
		if _, e = tx.ExecContext(ctx, "DELETE FROM environment_selections WHERE environment_id=$1 AND requirement=$2", env, key); e != nil {
			return e
		}
	}
	for key, val := range selected {
		id := store.Int(val)
		if id == 0 || keep[key] {
			continue
		}
		typ := allowed[key]
		if typ == "" || typ == "image_secret" {
			return invalid("资源要求无效")
		}
		target := targets[key]
		if store.Int(target["id"]) != id {
			return invalid("资源已不可选，请重新预览")
		}
		switch typ {
		case "namespace":
			result, err := tx.ExecContext(ctx, "UPDATE namespaces SET environment_id=$1,tier=(SELECT tier FROM environments WHERE id=$1) WHERE id=$2 AND deleted_at IS NULL AND (environment_id IS NULL OR environment_id=$1)", env, id)
			if err != nil {
				return err
			}
			n, _ := result.RowsAffected()
			if n != 1 {
				return conflict("命名空间归属已变更")
			}
		case "cluster":
			if _, e = store.One(ctx, tx, "SELECT id FROM clusters WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id); e != nil {
				return e
			}
		default:
			if _, e = store.One(ctx, tx, `SELECT r.id FROM resources r WHERE r.id=$1 AND r.deleted_at IS NULL AND r.type=$2 AND (r.scope_type='platform' OR (r.scope_type='environment' AND r.scope_id=$3) OR (r.scope_type='namespace' AND EXISTS (SELECT 1 FROM namespaces n WHERE n.id=r.scope_id AND n.environment_id=$3 AND n.deleted_at IS NULL))) FOR UPDATE`, id, typ, env); e != nil {
				return conflict("资源归属已变更")
			}
		}
		if typ == "cluster" {
			if err := pinCluster(ctx, tx, env, id, true); err != nil {
				return err
			}
		}
		organization := ""
		if typ == "cluster" {
			if err := clusterTier(ctx, tx, id, store.String(environment["tier"])); err != nil {
				return err
			}
		}
		if typ == "swr" {
			rows, err := store.Query(ctx, tx, "SELECT tiers,enabled,status FROM registry_connections WHERE resource_id=$1", id)
			if err != nil {
				return err
			}
			if len(rows) > 0 && (!store.Bool(rows[0]["enabled"]) || rows[0]["status"] == "draft" || !usableInTier(rows[0]["tiers"], store.String(environment["tier"]))) {
				return conflict("仓库已停用、未配置或不适用于当前级别")
			}
			if key == "swr" {
				if supplied, ok := m["target_organization"]; ok {
					organization = store.String(supplied)
				} else if store.Int(previousSelections[key]["target_id"]) == id {
					organization = store.String(previousSelections[key]["target_organization"])
				}
				if organization != "" && !registryOrganization.MatchString(organization) {
					return invalid("目标镜像组织格式无效")
				}
			}
		}
		// target_version 已废弃；环境仅关联资源，版本在创建任务或部署单元绑定时快照。
		if _, e = tx.ExecContext(ctx, "INSERT INTO environment_selections(environment_id,requirement,target_type,target_id,target_organization) VALUES($1,$2,$3,$4,$5)", env, key, typ, id, organization); e != nil {
			return e
		}
	}
	ingress := store.Object(environment["ingress"])
	updatedIngress := false
	for _, key := range []string{"elb", "elb_certificate"} {
		id := store.Int(selected[key])
		if id == 0 && !oldSelected[key] {
			continue
		}
		updatedIngress = true
		if key == "elb" {
			ingress["elb"] = id
		} else if id > 0 {
			ingress["certificates"] = []any{id}
		} else {
			delete(ingress, "certificates")
		}
	}
	if updatedIngress && store.Digest(ingress) != store.Digest(store.Object(environment["ingress"])) {
		if _, e = tx.ExecContext(ctx, "UPDATE environments SET ingress=$1,version=version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$2", store.JSON(ingress), env); e != nil {
			return e
		}
	}
	if len(rows) == 0 {
		_, e = tx.ExecContext(ctx, "INSERT INTO environment_requests(environment_id,entries,version,updated_by,updated_at) VALUES($1,$2,1,$3,CURRENT_TIMESTAMP)", env, store.JSON(entries), q.User.ID())
	} else {
		_, e = tx.ExecContext(ctx, "UPDATE environment_requests SET entries=$1,version=version+1,updated_by=$2,updated_at=CURRENT_TIMESTAMP WHERE environment_id=$3", store.JSON(entries), q.User.ID(), env)
	}
	return e
}

func (s *Server) requestState(q *Request) (store.Row, error) {
	if !s.envVisible(q.Context(), q.User, q.ID()) {
		return nil, missing()
	}
	env, e := s.get(q.Context(), "environments", q.ID())
	if e != nil {
		return nil, e
	}
	selected, e := s.environmentSelection(q.Context(), q.ID())
	if e != nil {
		return nil, e
	}
	plan, e := s.readiness(q, q.ID(), env["required_resources"], store.String(env["platform"]), selected, store.String(env["tier"]))
	if e != nil {
		return nil, e
	}
	rows, e := s.DB.Query(q.Context(), "SELECT version,entries FROM environment_requests WHERE environment_id=$1", q.ID())
	if e != nil {
		return nil, e
	}
	plan["selections"] = selected
	plan["version"] = 0
	plan["entries"] = []any{}
	if len(rows) > 0 {
		plan["version"] = rows[0]["version"]
		plan["entries"] = publicRequestEntries(rows[0]["entries"])
	}
	return plan, nil
}

func (s *Server) requestRoutes() {
	const path = "/api/environments/{id}/resource-request"
	s.Handle("GET", path, "authenticated", false, false, func(q *Request) (any, error) { return s.requestState(q) })
	s.Handle("PUT", path, "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		if m["entries"] == nil || m["selections"] == nil {
			return nil, invalid("保存资源申请需要完整参数和资源选择")
		}
		env, e := s.get(q.Context(), "environments", q.ID())
		if e != nil {
			return nil, e
		}
		plan, e := s.readiness(q, q.ID(), env["required_resources"], store.String(env["platform"]), store.Object(m["selections"]), store.String(env["tier"]))
		if e != nil {
			return nil, e
		}
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			return s.saveEnvironmentRequest(q, tx, q.ID(), m, plan)
		})
		if e != nil {
			return nil, e
		}
		q.Audit("environment.request.save", q.ID())
		return s.requestState(q)
	})
	s.Handle("POST", "/api/environments/{id}/checks", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		if e := s.allowEndpointCheck(q); e != nil {
			return nil, e
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		state, e := s.requestState(q)
		if e != nil {
			return nil, e
		}
		for _, v := range store.Array(state["items"]) {
			r := store.Object(v)
			if r["key"] != m["requirement"] {
				continue
			}
			target := store.Object(r["target"])
			if target["id"] == nil {
				return nil, invalid("请先选择资源")
			}
			status, msg := "success", "已核对登记的类型、作用域与版本"
			typ := store.String(r["type"])
			if typ == "cluster" || typ == "namespace" || typ == "image_secret" {
				cid := store.Int(target["cluster_id"])
				path := "/version"
				if typ == "cluster" {
					cid = store.Int(target["id"])
				} else if typ == "namespace" {
					path = "/api/v1/namespaces/" + url.PathEscape(store.String(target["name"]))
				} else {
					ns, err := s.get(q.Context(), "namespaces", store.Int(target["namespace_id"]))
					if err != nil {
						return nil, err
					}
					cid = store.Int(ns["cluster_id"])
					path = "/api/v1/namespaces/" + url.PathEscape(store.String(ns["name"])) + "/secrets/" + url.PathEscape(store.String(target["name"]))
				}
				connection, err := s.DB.One(q.Context(), effectiveClusterConnection+" AND c.enabled=TRUE AND c.status<>'draft'", cid)
				var client *delivery.KubeClient
				if err == nil {
					client, err = s.kubeForClusterCredential(q.Context(), store.String(connection["server"]), store.String(connection["credential"]), false)
				}
				if err == nil {
					var live store.Row
					live, err = client.Do(q.Context(), "GET", path, nil)
					if err != nil && typ == "cluster" && kubeAPIUnavailable(err) {
						live, err = client.Do(q.Context(), "GET", "/api/v1", nil)
					}
					if err == nil && typ == "image_secret" && !delivery.PullSecretValid(live) {
						err = fmt.Errorf("对象类型或拉取配置不正确")
					}
				}
				if err != nil {
					status, msg = "failed", err.Error()
				} else {
					msg = "集群 API 已确认目标"
				}
			}
			effectiveVersion := store.String(target["version"])
			if typ != "cluster" && typ != "namespace" && typ != "image_secret" {
				ver := store.Int(effectiveVersion)
				if ver <= 0 {
					ver = store.Int(target["version"])
				}
				row, err := s.DB.One(q.Context(), "SELECT r.*,v.attributes FROM resource_versions v JOIN resources r ON r.id=v.resource_id WHERE r.id=$1 AND v.number=$2 AND r.deleted_at IS NULL", target["id"], ver)
				if err != nil {
					return nil, err
				}
				status, msg, _ = s.verifyRegisteredResource(q.Context(), row, ver, store.Object(row["attributes"]), nil, func(x store.Row) bool { return s.resourceAllowed(q, x, false) })
				_, _ = s.DB.Exec(q.Context(), "UPDATE resources SET check_status=$1 WHERE id=$2 AND deleted_at IS NULL", status, target["id"])
			}
			_, e := store.Insert(q.Context(), s.DB.SQL, "environment_checks", store.Row{"environment_id": q.ID(), "requirement": r["key"], "target_id": target["id"], "target_version": effectiveVersion, "status": status, "message": msg, "checked_by": q.User.ID(), "checked_at": now()})
			if e != nil {
				return nil, e
			}
			s.pruneEnvironmentChecks(q.Context(), q.ID(), store.String(r["key"]))
			q.Audit("environment.resource.check", q.ID())
			return store.Row{"status": status, "message": msg}, nil
		}
		return nil, invalid("选择的资源要求不存在")
	})
}

// pruneEnvironmentChecks keeps the latest 20 checks of a requirement; older history has no reader.
func (s *Server) pruneEnvironmentChecks(ctx context.Context, env int64, requirement string) {
	if _, err := s.DB.Exec(ctx, `DELETE FROM environment_checks WHERE environment_id=$1 AND requirement=$2 AND id < (
		SELECT MIN(id) FROM (SELECT id FROM environment_checks WHERE environment_id=$1 AND requirement=$2 ORDER BY id DESC LIMIT 20) recent)`, env, requirement); err != nil && ctx.Err() == nil {
		slog.Warn("清理环境检测记录失败", "environment_id", env, "error", err)
	}
}
