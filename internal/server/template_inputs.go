package server

import (
	"maps"
	"slices"
	"strings"

	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Describe what the same artifact and workload renderer reads, including keys
// whose missing values prevent it from producing a manifest. Return names only.
func (s *Server) environmentTemplateInputs(q *Request) (any, error) {
	if _, err := s.workspaceEnv(q); err != nil {
		return nil, err
	}
	ctx := q.Context()
	files := []contracts.TemplateFile{}
	byName := map[string]int{}
	seen := map[[3]string]bool{}
	register := func(file, object string) {
		if _, ok := byName[file]; !ok {
			byName[file] = len(files)
			files = append(files, contracts.TemplateFile{Name: file, Object: object, Inputs: []contracts.TemplateInput{}})
		}
	}
	add := func(file string, input contracts.TemplateInput) {
		identity := [3]string{file, input.Key, input.Path}
		if seen[identity] {
			return
		}
		seen[identity] = true
		i := byName[file]
		files[i].Inputs = append(files[i].Inputs, input)
	}
	// The standard config packages per unit: <unit>-production-config, <unit>-properties and <unit>-certs-secret.
	for _, file := range []string{"application.properties", "application-global.properties", "log4j2-std.xml"} {
		register(file, "部署单元 ConfigMap · production-config")
	}
	register("application-iac.properties", "被制品引用时写入 application-global.properties")
	register("application-custom.properties", "部署单元 ConfigMap · properties")
	register("application-secret.properties", "部署单元 Secret")
	register("运行变量 ConfigMap", "容器 envFrom")
	register("证书挂载", "部署单元 Secret · certs-secret")
	add("application.properties", contracts.TemplateInput{Key: "spring.profiles.include", Source: "标准配置包生成", Path: "iac,global,custom"})
	rows, e := s.DB.Query(ctx, "SELECT key_name,output_file,target_path FROM common_render_keys ORDER BY output_file,key_name")
	if e != nil {
		return nil, e
	}
	for _, row := range rows {
		file := store.String(row["output_file"])
		register(file, file)
		add(file, contracts.TemplateInput{Key: store.String(row["key_name"]), Source: "公共默认 / 环境或单元配置", Path: store.String(row["target_path"]), Editable: true})
	}
	var unit store.Row
	sid := q.Int("unit_id")
	if sid != 0 {
		unit, e = s.workspaceUnit(q, sid, false)
		if e != nil {
			return nil, e
		}
	}
	local, e := s.DB.Query(ctx, `SELECT c.key_name,c.definition FROM environment_catalog c WHERE c.environment_id=$1
 AND c.category='runtime' AND c.app_id=0 AND c.project_id=0 AND c.level IN ('default','global') AND c.deleted_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM common_render_keys k WHERE k.key_name=c.key_name AND k.category=c.category AND k.level=c.level) ORDER BY c.key_name`, q.ID())
	if e != nil {
		return nil, e
	}
	for _, r := range local {
		d := store.Object(r["definition"])
		file := store.String(d["output_file"])
		if file != "" && !store.Bool(d["secret"]) {
			register(file, file)
			key := store.String(r["key_name"])
			add(file, contracts.TemplateInput{Key: key, Path: key, Source: "环境全局配置", Editable: true})
		}
	}
	shared, e := s.sharedCCEFiles(ctx, q.ID(), store.Int(unit["namespace_id"]))
	if e != nil {
		return nil, e
	}
	for _, key := range slices.Sorted(maps.Keys(shared.Infrastructure)) {
		add("application-iac.properties", contracts.TemplateInput{Key: key, Path: key, Source: "环境基础设施"})
	}
	out := store.Row{"files": files, "profile": delivery.ConfigProfileCNNCShared}
	if unit == nil {
		if q.User.Any("certificate.view") {
			library, err := s.certificateLibrary(ctx, q.ID(), true)
			if err != nil {
				return nil, err
			}
			for _, c := range library {
				if key := store.String(c["common_key"]); key != "" {
					add("证书挂载", contracts.TemplateInput{Key: key, Path: commonCertificateDir + "/" + key, Source: "环境公共证书", Sensitive: true, Missing: store.Bool(c["pending_upload"])})
				}
			}
		}
		return out, nil
	}
	out["mode"] = serviceLifecycleMode(unit)
	out["unit_name"] = unit["name"]
	if out["mode"] != "managed" {
		out["files"] = []contracts.TemplateFile{}
		return out, nil
	}
	manifest, err := s.unitManifest(ctx, q, unit, "")
	if err != nil {
		return nil, err
	}
	out["ready"], out["missing"] = manifest["ready"], manifest["missing"]
	absent := map[string]bool{}
	for _, raw := range store.Array(manifest["missing_fields"]) {
		absent[store.String(store.Object(raw)["key"])] = true
	}
	for _, raw := range store.Array(manifest["resources"]) {
		r := store.Object(raw)
		if r["change"] == "removed" {
			continue
		}
		object := store.String(r["kind"]) + "/" + store.String(r["name"])
		for _, source := range store.Array(r["sources"]) {
			trace := store.Object(source)
			key, path := store.String(trace["key"]), store.String(trace["path"])
			if key == "" {
				continue
			}
			file := store.String(r["kind"])
			if after, ok := strings.CutPrefix(path, "data."); ok {
				if _, exists := byName[after]; exists {
					file = after
				} else if file == "ConfigMap" {
					file = "运行变量 ConfigMap"
				}
			}
			register(file, object)
			add(file, contracts.TemplateInput{Key: key, Path: path, Source: "本次渲染 · " + store.String(trace["source"]), Sensitive: r["kind"] == "Secret"})
		}
	}
	if aid := store.Int(unit["config_artifact_version_id"]); aid > 0 {
		pack, err := s.configArtifact(ctx, store.Int(unit["app_id"]), aid)
		if err != nil {
			return nil, err
		}
		out["artifact_version"] = pack.Version
		private := map[string]bool{}
		for _, k := range pack.PrivateGlobal {
			private[k] = true
		}
		for _, group := range []struct {
			data      map[string]string
			file      string
			sensitive bool
		}{{pack.Global, "application-custom.properties", false}, {pack.Secret, "application-secret.properties", true}} {
			for _, key := range slices.Sorted(maps.Keys(group.data)) {
				file, sensitive := group.file, group.sensitive
				if _, ok := pack.Secret[key]; !sensitive && ok {
					continue
				}
				if private[key] {
					file, sensitive = "application-secret.properties", true
				}
				refs := configartifact.References(map[string]string{key: group.data[key]})
				for _, ref := range slices.Sorted(maps.Keys(refs)) {
					add(file, contracts.TemplateInput{Key: ref, Path: key, Source: "应用制品 " + pack.Version, Sensitive: sensitive || sensitiveCatalogKeys[ref], Missing: absent[ref], Editable: true})
				}
			}
		}
	}
	if store.Object(unit["spec"])["mode"] != "image_only" {
		v, err := s.unitVersion(ctx, unit, q.ID())
		if err != nil {
			return nil, err
		}
		out["workload_template"] = v["name"]
		def, err := delivery.DecodeWorkloadTemplate(v["definition"])
		if err != nil {
			return nil, err
		}
		for _, param := range def.Parameters {
			file := "工作负载模板"
			register(file, store.String(v["name"]))
			add(file, contracts.TemplateInput{Key: param.Source, Path: "params." + param.Name, Source: "工作负载模板", Editable: true})
		}
		certs, err := s.effectiveCerts(ctx, unitTarget{Environment: q.ID(), App: store.Int(unit["app_id"]), Service: sid, Bound: store.Bool(unit["environment_bound"])})
		if err != nil {
			return nil, err
		}
		for _, c := range certs {
			name, source := store.String(c["name"]), "已绑定的证书版本"
			if store.Bool(c["is_common"]) {
				source = "环境公共证书"
				if key := store.String(c["common_key"]); key != "" {
					name = key
				}
			}
			add("证书挂载", contracts.TemplateInput{Key: name, Path: store.String(c["mount_path"]), Source: source, Sensitive: true})
		}
	}
	for i := range files {
		slices.SortFunc(files[i].Inputs, func(a, b contracts.TemplateInput) int {
			return strings.Compare(a.Key+"\x00"+a.Path, b.Key+"\x00"+b.Path)
		})
	}
	out["files"] = files
	return out, nil
}
