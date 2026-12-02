package delivery

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"swr.local/swr-builder/internal/store"
)

// Builtin renderers supply typed pod settings, fixed resource/secret references and policy defaults.
// A template selects these objects, edits their native fields, or contributes another namespaced object.
type WorkloadTemplate struct {
	ListMerge     string              `json:"list_merge,omitempty"`
	PreStopAction string              `json:"pre_stop_action,omitempty"`
	JavaOptsRefs  bool                `json:"java_opts_refs,omitempty"`
	Parameters    []TemplateParameter `json:"parameters"`
	Objects       []TemplateObject    `json:"objects"`
}
type TemplateParameter struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Source   string `json:"source,omitempty"`
	Default  any    `json:"default,omitempty"`
	Required bool   `json:"required,omitempty"`
}
type TemplateObject struct {
	Enabled *bool  `json:"enabled,omitempty"`
	Key     string `json:"key"`
	Base    string `json:"base"`
	When    string `json:"when,omitempty"`
	YAML    string `json:"yaml"`
	fields  store.Row
}

var templateName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]{0,126}$`)
var templateVariable = regexp.MustCompile(`\$\{([^{}]+)\}`)
var workloadAPIs = map[string]string{
	"ConfigMap":               "v1",
	"Secret":                  "v1",
	"ServiceAccount":          "v1",
	"Deployment":              "apps/v1",
	"DaemonSet":               "apps/v1",
	"Service":                 "v1",
	"Ingress":                 "networking.k8s.io/v1",
	"NetworkPolicy":           "networking.k8s.io/v1",
	"HorizontalPodAutoscaler": "autoscaling/v2",
	"PodDisruptionBudget":     "policy/v1",
}

func DecodeWorkloadTemplate(raw any) (*WorkloadTemplate, error) {
	var t WorkloadTemplate
	doc := store.JSON(raw)
	dec := json.NewDecoder(strings.NewReader(doc))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if len(doc) > 1024*1024 || dec.Decode(&t) != nil || len(t.Objects) == 0 || len(t.Objects) > 80 || len(t.Parameters) > 150 {
		return nil, fmt.Errorf("请提供有效的参数与对象清单（最多 80 个对象、150 个参数）")
	}
	if t.ListMerge != "" && t.ListMerge != "position" && t.ListMerge != "identity" {
		return nil, fmt.Errorf("模板列表合并方式无效")
	}
	if t.PreStopAction != "" && t.PreStopAction != "exec" && t.PreStopAction != "sleep" {
		return nil, fmt.Errorf("模板退出等待方式无效")
	}
	params := map[string]string{}
	for _, p := range t.Parameters {
		if !templateName.MatchString(p.Name) || params[p.Name] != "" || p.Source != "" && !templateName.MatchString(p.Source) {
			return nil, fmt.Errorf("参数名称或来源重复或无效：%s", p.Name)
		}
		switch p.Type {
		case "string", "integer", "boolean":
		default:
			return nil, fmt.Errorf("参数 %s 类型无效", p.Name)
		}
		if p.Default != nil {
			if _, err := parameterValue(p, p.Default); err != nil {
				return nil, err
			}
		}
		params[p.Name] = p.Type
	}
	keys, bases := map[string]bool{}, map[string]bool{}
	for pos := range t.Objects {
		o := &t.Objects[pos]
		if !templateName.MatchString(o.Key) || keys[o.Key] {
			return nil, fmt.Errorf("对象标识重复或无效：%s", o.Key)
		}
		keys[o.Key] = true
		if o.Enabled != nil && (o.When != "" || !optionalRole(o.Base)) {
			return nil, fmt.Errorf("只有 Service、Ingress、HPA 支持固定启用状态，且不能同时指定条件参数")
		}
		switch o.Base {
		case "workload", "configmap", "secret", "files", "service", "ingress", "hpa":
			if bases[o.Base] {
				return nil, fmt.Errorf("基础对象 %s 重复", o.Base)
			}
			bases[o.Base] = true
		case "custom":
		default:
			return nil, fmt.Errorf("对象 %s 的基础类型无效", o.Key)
		}
		if o.When != "" && (params[o.When] != "boolean" || o.Base == "workload") {
			return nil, fmt.Errorf("对象 %s 的启用条件须为布尔参数，主工作负载必须存在", o.Key)
		}
		for _, m := range templateVariable.FindAllStringSubmatch(o.YAML, -1) {
			k := m[1]
			if k != "unit.name" && k != "unit.namespace" && k != "container.name" && k != "image" && !(strings.HasPrefix(k, "params.") && params[strings.TrimPrefix(k, "params.")] != "") && !(strings.HasPrefix(k, "secret.") && templateName.MatchString(strings.TrimPrefix(k, "secret."))) {
				return nil, fmt.Errorf("对象 %s 引用了未声明的变量 %s", o.Key, k)
			}
		}
		var err error
		o.fields, err = parseTemplateYAML(o.YAML)
		if err != nil {
			return nil, fmt.Errorf("对象 %s：%w", o.Key, err)
		}
		if err := validateTemplateWhen(o.fields, params); err != nil {
			return nil, fmt.Errorf("对象 %s：%w", o.Key, err)
		}
		if o.Base == "custom" {
			kind := store.String(o.fields["kind"])
			if workloadAPIs[kind] == "" || IsWorkload(kind) || o.fields["apiVersion"] != workloadAPIs[kind] || store.String(store.Object(o.fields["metadata"])["name"]) == "" {
				return nil, fmt.Errorf("自定义对象 %s 需要受支持的 apiVersion、kind 和名称，主工作负载请使用 workload", o.Key)
			}
		}
		for _, f := range []string{"status", "managedFields", "ownerReferences", "finalizers", "uid", "resourceVersion", "generateName"} {
			if _, ok := store.Object(o.fields["metadata"])[f]; ok {
				return nil, fmt.Errorf("对象 %s 含只读元数据 %s", o.Key, f)
			}
		}
		if _, ok := o.fields["status"]; ok {
			return nil, fmt.Errorf("对象 %s 不可设置 status", o.Key)
		}
		if o.Base == "files" {
			for _, key := range []string{"data", "stringData", "binaryData"} {
				if _, ok := o.fields[key]; ok {
					return nil, fmt.Errorf("共享文件组的内容由配置与证书管理，请单独声明需要定制的对象")
				}
			}
		}
		if o.fields["kind"] == "Secret" || o.Base == "secret" {
			if _, ok := o.fields["binaryData"]; ok {
				return nil, fmt.Errorf("敏感对象请使用已声明敏感引用")
			}
			for _, section := range []string{"data", "stringData"} {
				if raw, ok := o.fields[section]; ok {
					fields, ok := raw.(map[string]any)
					if !ok {
						return nil, fmt.Errorf("Secret 字段 %s 格式无效", section)
					}
					for _, v := range fields {
						m := templateVariable.FindStringSubmatch(store.String(v))
						if len(m) != 2 || m[0] != v || !strings.HasPrefix(m[1], "secret.") {
							return nil, fmt.Errorf("Secret 仅接受引用环境或单元的敏感键")
						}
					}
				}
			}
		}
	}
	if !bases["workload"] {
		return nil, fmt.Errorf("模板需要一个主工作负载")
	}
	return &t, nil
}
func parseTemplateYAML(text string) (store.Row, error) {
	if strings.TrimSpace(text) == "" {
		return store.Row{}, nil
	}
	var n yaml.Node
	d := yaml.NewDecoder(strings.NewReader(text))
	if e := d.Decode(&n); e != nil {
		return nil, fmt.Errorf("YAML 格式无效")
	}
	if e := d.Decode(&yaml.Node{}); e != io.EOF {
		return nil, fmt.Errorf("每个对象应为一份 YAML 文档")
	}
	var walk func(*yaml.Node, int) error
	walk = func(n *yaml.Node, depth int) error {
		if depth > 55 || n.Kind == yaml.AliasNode || n.Anchor != "" {
			return fmt.Errorf("YAML 嵌套过深或含锚点")
		}
		for i, c := range n.Content {
			if n.Kind == yaml.MappingNode && i%2 == 0 && (c.Tag != "!!str" || strings.HasPrefix(c.Value, "x-swr-") || strings.Contains(c.Value, "${")) {
				return fmt.Errorf("YAML 键无效或为系统保留")
			}
			if e := walk(c, depth+1); e != nil {
				return e
			}
		}
		return nil
	}
	if err := walk(&n, 0); err != nil {
		return nil, err
	}
	var m map[string]any
	if err := n.Decode(&m); err != nil || m == nil {
		return nil, fmt.Errorf("YAML 需要单个对象且字段名应唯一")
	}
	// Only JSON-compatible values are allowed in Kubernetes manifests.
	bytes, e := json.Marshal(m)
	if e != nil {
		return nil, fmt.Errorf("对象无法转换为 Kubernetes JSON")
	}
	var result store.Row
	e = json.Unmarshal(bytes, &result)
	return result, e
}
func parameterValue(p TemplateParameter, v any) (any, error) {
	switch p.Type {
	case "string":
		if s, ok := v.(string); ok {
			return s, nil
		}
	case "integer":
		if n, e := strconv.ParseInt(store.String(v), 10, 64); e == nil {
			return n, nil
		}
	case "boolean":
		switch store.String(v) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
	}
	return nil, fmt.Errorf("参数 %s 需要 %s 类型的值", p.Name, p.Type)
}

func optionalRole(base string) bool { return base == "service" || base == "ingress" || base == "hpa" }
func resolveTemplateParameter(p TemplateParameter, entry, overrides store.Row) (any, store.Row, bool, error) {
	v := p.Default
	src := store.Row{"key": p.Name, "source": "模板默认值"}
	if entry != nil {
		v = entry["value"]
		src = entrySource(entry)
	}
	if own, ok := overrides[p.Name]; ok && store.Object(entry["origin"])["level"] != "global" && !store.Bool(entry["locked"]) {
		v = own
		src = store.Row{"key": p.Name, "source": "部署单元模板参数"}
	}
	if v == nil {
		if p.Required {
			return nil, nil, false, fmt.Errorf("模板参数 %s 待补充", p.Name)
		}
		return nil, nil, false, nil
	}
	typed, err := parameterValue(p, v)
	return typed, src, true, err
}

// Resolve optional object switches before rendering the workload. This also drives replica
// ownership, ingress dependency validation and the namespace's HPA/Service policies.
func (t *WorkloadTemplate) SelectObjects(spec, config, overrides store.Row) (store.Row, error) {
	out := store.Clone(spec)
	env := map[string]store.Row{}
	for _, r := range store.Array(config["env"]) {
		v := store.Object(r)
		env[store.String(v["key"])] = v
	}
	on := map[string]bool{}
	for _, o := range t.Objects {
		if !optionalRole(o.Base) {
			continue
		}
		enabled := store.Bool(store.Object(spec[o.Base])["enabled"])
		if o.Enabled != nil {
			enabled = *o.Enabled
		}
		if o.When != "" {
			for _, p := range t.Parameters {
				if p.Name == o.When {
					v, _, ok, e := resolveTemplateParameter(p, env[p.Source], overrides)
					if e != nil {
						return nil, e
					}
					enabled = ok && store.Bool(v)
					break
				}
			}
		}
		on[o.Base] = enabled
	}
	for _, role := range []string{"service", "ingress", "hpa"} {
		m := store.Object(out[role])
		m["enabled"] = on[role]
		out[role] = m
	}
	return out, nil
}

type WorkloadSources map[string][]store.Row

func workloadBases(generated []store.Row) map[string][]store.Row {
	roleByKind := map[string]string{"Deployment": "workload", "DaemonSet": "workload", "Service": "service", "Ingress": "ingress", "HorizontalPodAutoscaler": "hpa", "Secret": "files", "ConfigMap": "files"}
	bases := map[string][]store.Row{}
	for idx, obj := range generated {
		base := store.String(obj["x-swr-role"])
		if base == "" {
			base = roleByKind[store.String(obj["kind"])]
			if idx == 0 {
				base = "configmap"
			} else if idx == 1 {
				base = "secret"
			}
		}
		delete(obj, "x-swr-role")
		bases[base] = append(bases[base], obj)
	}
	return bases
}

func (t *WorkloadTemplate) Apply(i RenderInput, generated []store.Row, overrides store.Row) ([]store.Row, WorkloadSources, error) {
	variables := workloadVariables(i)
	origins := map[string]store.Row{}
	env, secrets := map[string]store.Row{}, map[string]store.Row{}
	for _, raw := range store.Array(i.Config["env"]) {
		e := store.Object(raw)
		env[store.String(e["key"])] = e
	}
	for _, raw := range store.Array(i.Config["secret_env"]) {
		e := store.Object(raw)
		secrets[store.String(e["key"])] = e
	}
	for _, p := range t.Parameters {
		val, src, present, err := resolveTemplateParameter(p, env[p.Source], overrides)
		if err != nil {
			return nil, nil, err
		}
		if present {
			variables["params."+p.Name] = val
			origins["params."+p.Name] = src
		}
	}
	for key := range overrides {
		found := false
		for _, p := range t.Parameters {
			if p.Name == key {
				found = true
				break
			}
		}
		if !found {
			return nil, nil, fmt.Errorf("未知模板参数 %s", key)
		}
	}
	bases := workloadBases(generated)
	out := []store.Row{}
	trace := WorkloadSources{}
	seen := map[string]bool{}
	for _, part := range t.Objects {
		if part.When != "" && !store.Bool(variables["params."+part.When]) {
			continue
		}
		batch := bases[part.Base]
		if part.Base == "custom" {
			batch = []store.Row{{}}
		}
		for _, base := range batch {
			patch := store.Clone(part.fields)
			kind := store.String(base["kind"])
			if kind == "" {
				kind = store.String(patch["kind"])
			}
			refs := []store.Row{}
			if kind == "Secret" {
				entries := store.Clone(store.Object(base["x-swr-secret-entries"]))
				for _, section := range []string{"data", "stringData"} {
					for k, v := range store.Object(patch[section]) {
						name := strings.TrimSuffix(strings.TrimPrefix(store.String(v), "${secret."), "}")
						entry := secrets[name]
						if entry == nil {
							return nil, nil, fmt.Errorf("敏感配置 %s 待引用或补充", name)
						}
						entries[k] = entry
						refs = append(refs, store.Row{"path": "data." + k, "key": name, "source": "敏感配置引用"})
					}
					delete(patch, section)
				}
				if len(entries) > 0 {
					patch["x-swr-secret-entries"] = entries
				}
			}
			secretEntries := patch["x-swr-secret-entries"]
			delete(patch, "x-swr-secret-entries")
			resolved, err := expandTemplate(map[string]any(patch), "", variables, origins, &refs)
			if err != nil {
				return nil, nil, fmt.Errorf("对象 %s：%w", part.Key, err)
			}
			if resolved == omitTemplateNode {
				continue
			}
			paths := map[string]string{}
			o, err := t.mergeObject(base, resolved, paths, false)
			if err != nil {
				return nil, nil, fmt.Errorf("对象 %s：%w", part.Key, err)
			}
			tplOrigins := map[string]bool{}
			for _, item := range refs {
				item["path"] = templateResultPath(store.String(item["path"]), paths)
				tplOrigins[store.String(item["path"])] = true
			}
			addTemplateLiteralPaths(resolved, "", paths, tplOrigins, &refs)
			if secretEntries != nil {
				o["x-swr-secret-entries"] = secretEntries
			}
			m := store.Object(o["metadata"])
			if kind != store.String(o["kind"]) || o["apiVersion"] != workloadAPIs[kind] || workloadAPIs[kind] == "" || !objectName.MatchString(store.String(m["name"])) || len(store.String(m["name"])) > 253 {
				return nil, nil, fmt.Errorf("对象 %s 的类型、版本或名称无效", part.Key)
			}
			if ns := store.String(m["namespace"]); ns != "" && ns != i.Namespace {
				return nil, nil, fmt.Errorf("对象 %s 超出目标命名空间", part.Key)
			}
			if part.Base != "custom" && m["name"] != store.Object(base["metadata"])["name"] {
				return nil, nil, fmt.Errorf("基础对象名称继承部署单元，请通过对象命名配置维护")
			}
			m["namespace"] = i.Namespace
			labels := store.Object(m["labels"])
			// 环境级及以上的共享文件对象不归属单个服务（与 Render 一致），否则第二个服务发布时会被判为他人对象。
			if store.String(store.Object(store.Object(base["metadata"])["labels"])["swr-builder/shared"]) == "true" {
				delete(labels, "swr-builder/service")
				labels["swr-builder/shared"] = "true"
			} else {
				labels["swr-builder/service"] = fmt.Sprint(i.ServiceID)
			}
			labels["app.kubernetes.io/managed-by"] = "swr-builder"
			m["labels"] = labels
			o["metadata"] = m
			key := kind + "/" + store.String(m["name"])
			if seen[key] {
				return nil, nil, fmt.Errorf("模板产生同名对象 %s", key)
			}
			seen[key] = true
			if part.Base == "configmap" {
				for k, entry := range env {
					// A key the template writes on the container itself is not part of the ConfigMap.
					if _, present := store.Object(o["data"])[k]; !present {
						continue
					}
					if _, changed := store.Object(part.fields["data"])[k]; !changed {
						f := entrySource(entry)
						f["path"] = "data." + k
						refs = append(refs, f)
					}
				}
			}
			sort.SliceStable(refs, func(a, b int) bool { return store.String(refs[a]["path"]) < store.String(refs[b]["path"]) })
			trace[key] = refs
			out = append(out, o)
		}
	}
	return out, trace, nil
}

func workloadVariables(i RenderInput) store.Row {
	return store.Row{"unit.name": i.Name, "unit.namespace": i.Namespace, "image": i.Image, "container.name": ObjectNames(i)["container"]}
}

func (t *WorkloadTemplate) mergeObject(base store.Row, patch any, paths map[string]string, symbolic bool) (store.Row, error) {
	if t.ListMerge == "identity" {
		merged, err := mergeTemplateIdentity(store.Clone(base), patch, "", "", paths, symbolic)
		return store.Object(merged), err
	}
	return store.Object(mergeTemplateNode(store.Clone(base), patch)), nil
}

// Indexed edits preserve untouched fields of generated containers, ports and volume mounts.
func mergeTemplateNode(base, patch any) any {
	switch p := patch.(type) {
	case map[string]any:
		m := store.Object(base)
		for k, v := range p {
			if v == nil {
				delete(m, k)
			} else {
				m[k] = mergeTemplateNode(m[k], v)
			}
		}
		return m
	case []any:
		if len(p) == 0 {
			return p
		}
		list := store.Array(base)
		for i, v := range p {
			if i < len(list) {
				list[i] = mergeTemplateNode(list[i], v)
			} else {
				list = append(list, v)
			}
		}
		return list
	default:
		return patch
	}
}
func addTemplateLiteralPaths(patch any, path string, actual map[string]string, existing map[string]bool, trace *[]store.Row) {
	switch value := patch.(type) {
	case map[string]any:
		if value["$patch"] == "delete" {
			return
		}
		for key, v := range value {
			addTemplateLiteralPaths(v, childPath(path, key), actual, existing, trace)
		}
	case []any:
		for i, v := range value {
			addTemplateLiteralPaths(v, fmt.Sprintf("%s[%d]", path, i), actual, existing, trace)
		}
	default:
		path = templateResultPath(path, actual)
		if value != nil && !existing[path] && !strings.HasSuffix(path, ".$patch") && !strings.HasSuffix(path, ".$when") {
			*trace = append(*trace, store.Row{"path": path, "source": "工作负载模板"})
		}
	}
}

var omitTemplateNode = &struct{}{}

func parseWhenCondition(raw any) (paramName string, negate bool, literal *bool, err error) {
	switch v := raw.(type) {
	case bool:
		return "", false, &v, nil
	case string:
		expr := strings.TrimSpace(v)
		if expr == "" {
			return "", false, nil, fmt.Errorf("$when 条件不能为空")
		}
		if strings.HasPrefix(expr, "!") {
			negate = true
			expr = strings.TrimSpace(strings.TrimPrefix(expr, "!"))
		}
		if strings.HasPrefix(expr, "${") && strings.HasSuffix(expr, "}") {
			expr = strings.TrimSpace(expr[2 : len(expr)-1])
		}
		switch expr {
		case "true":
			b := !negate
			return "", false, &b, nil
		case "false":
			b := negate
			return "", false, &b, nil
		}
		if !strings.HasPrefix(expr, "params.") {
			return "", false, nil, fmt.Errorf("$when 条件须引用 params.<参数名>：%s", v)
		}
		name := strings.TrimPrefix(expr, "params.")
		if !templateName.MatchString(name) {
			return "", false, nil, fmt.Errorf("$when 参数名无效：%s", name)
		}
		return name, negate, nil, nil
	default:
		return "", false, nil, fmt.Errorf("$when 条件须为布尔值或条件表达式")
	}
}

func validateTemplateWhen(node any, params map[string]string) error {
	switch x := node.(type) {
	case store.Row:
		return validateTemplateWhen(map[string]any(x), params)
	case map[string]any:
		if cond, ok := x["$when"]; ok {
			name, _, _, err := parseWhenCondition(cond)
			if err != nil {
				return err
			}
			if name != "" && params[name] == "" {
				return fmt.Errorf("$when 引用了未声明的参数 params.%s", name)
			}
		}
		for _, v := range x {
			if err := validateTemplateWhen(v, params); err != nil {
				return err
			}
		}
	case []any:
		for _, v := range x {
			if err := validateTemplateWhen(v, params); err != nil {
				return err
			}
		}
	}
	return nil
}

func evalTemplateWhen(raw any, vars store.Row) (bool, error) {
	name, negate, literal, err := parseWhenCondition(raw)
	if err != nil {
		return false, err
	}
	if literal != nil {
		return *literal, nil
	}
	val, exists := vars["params."+name]
	truthy := false
	if exists && val != nil {
		switch typed := val.(type) {
		case bool:
			truthy = typed
		case int64:
			truthy = typed != 0
		case float64:
			truthy = typed != 0
		default:
			s := strings.TrimSpace(store.String(val))
			truthy = s != "" && s != "false" && s != "0"
		}
	}
	if negate {
		return !truthy, nil
	}
	return truthy, nil
}

func templateResultPath(path string, actual map[string]string) string {
	for parent := path; parent != ""; {
		if target := actual[parent]; target != "" {
			return target + path[len(parent):]
		}
		end := strings.LastIndexAny(parent, ".[")
		if end < 0 {
			break
		}
		parent = parent[:end]
	}
	return path
}

func entrySource(entry store.Row) store.Row {
	origin := store.Object(entry["origin"])
	src := store.String(origin["scope_type"])
	if v := store.Object(entry["resource_ref"]); len(v) > 0 {
		src = "绑定资源"
	}
	return store.Row{"key": entry["key"], "source": src, "version": origin["version"]}
}
func expandTemplate(value any, path string, vars store.Row, origins map[string]store.Row, trace *[]store.Row) (any, error) {
	switch a := value.(type) {
	case map[string]any:
		if cond, hasWhen := a["$when"]; hasWhen {
			keep, err := evalTemplateWhen(cond, vars)
			if err != nil {
				return nil, err
			}
			if !keep {
				return omitTemplateNode, nil
			}
			delete(a, "$when")
		}
		for k, v := range a {
			p := k
			if path != "" {
				p = path + "." + k
			}
			next, e := expandTemplate(v, p, vars, origins, trace)
			if e != nil {
				return nil, e
			}
			if next == omitTemplateNode {
				delete(a, k)
				continue
			}
			a[k] = next
		}
		return a, nil
	case []any:
		out := make([]any, 0, len(a))
		for i, v := range a {
			n, e := expandTemplate(v, fmt.Sprintf("%s[%d]", path, i), vars, origins, trace)
			if e != nil {
				return nil, e
			}
			if n == omitTemplateNode {
				continue
			}
			out = append(out, n)
		}
		return out, nil
	case string:
		matches := templateVariable.FindAllStringSubmatchIndex(a, -1)
		if len(matches) == 0 {
			return a, nil
		}
		var out strings.Builder
		end := 0
		for _, m := range matches {
			key := a[m[2]:m[3]]
			val, ok := vars[key]
			if !ok {
				return nil, fmt.Errorf("变量 %s 未就绪或不允许在此字段引用", key)
			}
			src := store.Clone(origins[key])
			if src == nil {
				src = store.Row{}
			}
			if src["key"] == nil {
				src["key"] = key
				src["source"] = "部署上下文"
			}
			src["path"] = path
			*trace = append(*trace, src)
			if m[0] == 0 && m[1] == len(a) {
				return val, nil
			}
			out.WriteString(a[end:m[0]])
			out.WriteString(store.String(val))
			end = m[1]
		}
		out.WriteString(a[end:])
		return out.String(), nil
	default:
		return value, nil
	}
}
