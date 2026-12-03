package server

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

const defaultArtifactLog = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<Configuration status=\"WARN\"><Appenders><Console name=\"console\" target=\"SYSTEM_OUT\"><PatternLayout pattern=\"%d{ISO8601} %-5p %c - %m%n\"/></Console></Appenders><Loggers><Root level=\"info\"><AppenderRef ref=\"console\"/></Root></Loggers></Configuration>\n"

func artifactEntrySource(entry store.Row) string {
	origin := store.Object(entry["origin"])
	switch origin["scope_type"] {
	case "binding":
		return fmt.Sprintf("绑定资源 #%v · v%v", origin["config_set_id"], origin["version"])
	case "service":
		return "部署单元"
	case "application":
		return "应用预置"
	}
	if origin["level"] == "global" {
		return "环境锁定"
	}
	return "环境基础值"
}
func artifactSettings(raw any) map[string]string {
	out := map[string]string{}
	for k, v := range store.Object(raw) {
		out[k] = store.String(v)
	}
	return out
}
func artifactRefs(pack *configartifact.Package) map[string]bool {
	refs := configartifact.References(pack.Global)
	maps.Copy(refs, configartifact.References(pack.Secret))
	return refs
}
func (s *Server) artifactValues(ctx context.Context, svc, config store.Row, pack *configartifact.Package) (store.Row, store.Row, error) {
	values := store.Row{}
	for _, kind := range []string{"env", "secret_env"} {
		for _, raw := range store.Array(config[kind]) {
			e := store.Object(raw)
			k := store.String(e["key"])
			if store.Bool(e["placeholder"]) {
				continue
			}
			if kind == "secret_env" && e["ciphertext"] == nil && e["resource_ref"] == nil && e["binding_ref"] == nil {
				continue
			}
			if kind == "env" && e["value"] == nil {
				continue
			}
			v := store.Row{"source": artifactEntrySource(e), "secret": kind == "secret_env", "origin": e["origin"], "locked": e["locked"]}
			if kind == "secret_env" {
				v["entry"] = e
			} else {
				v["value"] = e["value"]
			}
			values[k] = v
		}
	}
	// A package may refer to a pinned binding directly, for example CACHE.host.
	index, err := s.bindingIndex(ctx, store.Int(svc["id"]), nil)
	if err != nil {
		return nil, nil, err
	}
	requested := artifactRefs(pack)
	for _, k := range []string{"config_center.url", "iam_endpoint.endpoint"} {
		requested[k] = true
	}
	for _, key := range slices.Sorted(maps.Keys(requested)) {
		if values[key] != nil {
			continue
		}
		value, err := artifactBindingValue(index, key)
		if err != nil {
			return nil, nil, err
		}
		if value != nil {
			values[key] = value
		}
	}
	// Like the reference platform's ConfigHandlers, derive resource and DU values only for keys the package references
	// and the environment leaves unset (DATASOURCE_URL, REDIS_URL, KAFKA_SERVER, OBS_AK …).
	inputs, err := s.boundResourceInputs(ctx, store.Int(svc["id"]))
	if err != nil {
		return nil, nil, err
	}
	existingPlain := map[string]string{}
	for k, raw := range values {
		if e := store.Object(raw); !store.Bool(e["secret"]) && e["value"] != nil {
			existingPlain[k] = store.String(e["value"])
		}
	}
	for _, d := range delivery.DeriveResourceConfig(inputs, store.Object(svc["unit_attributes"]), existingPlain) {
		if requested[d.Key] && values[d.Key] == nil {
			values[d.Key] = derivedArtifactValue(d)
		}
	}
	return values, index, nil
}

// derivedArtifactValue keeps derived inputs deterministic: the release preview token hashes the
// projected recipe, so a value the reference platform treats as sensitive but the resource stores in plain text (OBS_AK)
// travels as a resource reference instead of a freshly encrypted ciphertext.
func derivedArtifactValue(d delivery.DerivedConfigEntry) store.Row {
	switch {
	case !d.Secret:
		return store.Row{"source": d.Source, "secret": false, "value": d.Value}
	case d.Ciphertext != "":
		return store.Row{"source": d.Source, "secret": true, "entry": store.Row{"ciphertext": d.Ciphertext}}
	default:
		ref := store.Row{"attributes": store.Row{"value": d.Value}, "secret_keys": []any{}, "template": "{value}"}
		return store.Row{"source": d.Source, "secret": true, "entry": store.Row{"resource_ref": ref}}
	}
}

func artifactBindingValue(index store.Row, key string) (store.Row, error) {
	alias, attr, ok := strings.Cut(key, ".")
	if !ok {
		return nil, nil
	}
	attrs := store.Object(store.Object(index["aliases"])[alias])
	if len(attrs) == 0 {
		group := store.Object(store.Object(index["types"])[strings.ToLower(alias)])
		if len(group) == 1 {
			for _, fields := range group {
				attrs = store.Object(fields)
			}
		}
	}
	entry := store.Object(attrs[attr])
	if entry["value"] == nil {
		return nil, nil
	}
	source := "绑定资源 · " + key
	if store.Bool(entry["secret"]) {
		return store.Row{"source": source, "secret": true, "entry": store.Row{"ciphertext": entry["value"]}}, nil
	}
	switch entry["value"].(type) {
	case map[string]any, store.Row, []any:
		return nil, invalid("制品引用的资源属性须为标量: " + key)
	}
	return store.Row{"source": source, "value": store.String(entry["value"])}, nil
}
func (s *Server) recipeLookup(ctx context.Context, values store.Row, clear bool) configartifact.Lookup {
	return func(k string) (configartifact.Value, bool, error) {
		row, exists := values[k]
		if !exists {
			return configartifact.Value{}, false, nil
		}
		e := store.Object(row)
		v := configartifact.Value{Text: store.String(e["value"]), Source: store.String(e["source"]), Secret: store.Bool(e["secret"])}
		if v.Secret && clear {
			str, err := s.secretValue(ctx, store.Object(e["entry"]))
			v.Text = str
			return v, true, err
		}
		return v, true, nil
	}
}

// expandSecretInputs 补齐敏感值内部 ${...} 引用的物化输入（CFG-02）。敏感值的表达式只有解密后才能看到：
// 这里只在服务端内存中解密用于发现引用键，不回传、不写日志；引用的环境值补入 selected，
// 找不到的键作为待补充敏感项返回，让对象预览和 Dry-run 就能发现，而不是审批后物化时才失败。
func (s *Server) expandSecretInputs(ctx context.Context, pack *configartifact.Package, vals, selected store.Row) ([]store.Row, error) {
	lookup := s.recipeLookup(ctx, vals, true)
	missing := map[string]bool{}
	queue := slices.Sorted(maps.Keys(selected))
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		e := store.Object(selected[k])
		if !store.Bool(e["secret"]) {
			continue
		}
		if store.Bool(store.Object(e["entry"])["placeholder"]) {
			missing[k] = true
			continue
		}
		v, ok, err := lookup(k)
		if err != nil {
			return nil, err
		}
		if !ok || !strings.Contains(v.Text, "${") {
			continue
		}
		var visit func(string) error
		visit = func(text string) error {
			_, err := configartifact.Walk(text, func(r configartifact.Reference) (string, bool, error) {
				_, done := selected[r.Key]
				_, global := pack.Global[r.Key]
				_, private := pack.Secret[r.Key]
				x, found := vals[r.Key]
				switch {
				case done || global || private:
				case found:
					selected[r.Key] = x
					queue = append(queue, r.Key)
				case r.HasDefault:
					return "", false, visit(r.Default)
				default:
					missing[r.Key] = true
				}
				return "", false, nil
			})
			return err
		}
		if err := visit(v.Text); err != nil {
			return nil, invalid("敏感配置 " + k + " 的值无法按 ${...} 表达式解析：" + err.Error())
		}
	}
	out := []store.Row{}
	for _, k := range slices.Sorted(maps.Keys(missing)) {
		out = append(out, store.Row{"key": k, "secret": true})
	}
	return out, nil
}

func (s *Server) materializeArtifact(ctx context.Context, recipe store.Row, property string) (string, error) {
	if sealed := store.String(recipe["sealed"]); sealed != "" {
		clear, err := s.Box.Decrypt(sealed)
		if err != nil {
			return "", err
		}
		recipe = store.Object(clear)
	}
	p, err := s.configArtifact(ctx, store.Int(recipe["app_id"]), store.Int(recipe["version_id"]))
	if err != nil {
		return "", err
	}
	keys := store.Strings(recipe["keys"])
	if property != "" {
		keys = []string{property}
	}
	vals, err := configartifact.ResolvePrivate(p, keys, s.recipeLookup(ctx, store.Object(recipe["inputs"]), true))
	if err != nil {
		return "", err
	}
	if property != "" {
		return vals[property], nil
	}
	return configartifact.Text(vals), nil
}

// serviceDUIdentity resolves the reference platform's originDu and realDuName for a service: explicit service values first,
// then the application's, then the DU name; realDuName maps the origin DU through standardDuToRealDuMap.
func serviceDUIdentity(svc store.Row) (string, string) {
	origin := delivery.ResolveOriginDU(store.String(svc["name"]), firstNonEmpty(store.String(svc["origin_du"]), store.String(svc["app_origin_du"])))
	return origin, delivery.ResolveRealDU(origin, firstNonEmpty(store.String(svc["real_du_name"]), store.String(svc["app_real_du_name"])))
}

func explicitArtifactLog(vals store.Row) bool {
	src := store.Object(vals["log4j2-std.xml"])
	return src["value"] != nil && !store.Bool(src["secret"])
}

var artifactRuntimeKeys = strings.Fields("APM2_BACKEND_SERVICE APM2_ENABLED APM2_KAFKA DU_NAME EMPTY JAVA_OPTS ORIGIN_DU_NAME RASP_BACKEDN_URL RASP_ENABLED RASP_TENANT_ID SERVER_SCHEMA SLICE_ID SW_CONFIG XARMOR_RUNTIMEHOME X_ARMOR_LOG_PATH X_ARMOR_RUNTIME_HOME application.appId application.appName application.projectId blue.iam.master.beta.url blue.iam.master.pro.url blue.kms.service.beta.url blue.kms.service.pro.url configcenter_ssl_verify configcenter_url docker_env docker_region docker_version enterprise guomi.encrypt.sm4.enabled guomi.gmtls.enabled guomi.hmac.enabled hae.config.enabled his_app_id hwenvironment pcloud_app_name pcloud_subapp_name project rocketmq.client.logUseSlf4j slice_id spring.cloud.bootstrap.enabled spring.profiles.active starling.metadata.loader.init-async starling.service.mqs.start-before-ready.enabled")

var cnncCustomRuntimeKeys = strings.Fields("ADS_GRAY SERVER_PORT SERVER_SSL_ENABLED IAM_HOST CONFIG_CENTER_URL EUREKA_URL NACOS_ADDR SPRING_PROFILES_ACTIVE TZ LANG")

func (s *Server) applyArtifactRuntimeInputs(ctx context.Context, svc, ns, vals store.Row, pack *configartifact.Package, javaRefs, mountLog bool) error {
	name := store.String(svc["name"])
	put := func(k, v, source string) {
		if _, ok := vals[k]; !ok {
			vals[k] = store.Row{"value": v, "source": source}
		}
	}
	originDU, realDU := serviceDUIdentity(svc)
	put("DU_NAME", name, "部署单元")
	put("ORIGIN_DU_NAME", originDU, "部署单元")
	// The reference platform EMPTY (空值引用): ${EMPTY} renders as an empty string, e.g. com.huawei.erp.lock.password.
	put("EMPTY", "", "空值引用")
	put("ADS_GRAY", "pro", "CCE 共享配置包")
	put("hae.config.enabled", "false", "CCE 共享配置包")
	put("spring.cloud.bootstrap.enabled", "false", "镜像运行模板")
	aid := store.String(store.Object(svc["unit_attributes"])["appId"])
	if aid == "" {
		aid = store.String(store.Object(vals["APP_ID"])["value"])
	}
	if aid != "" {
		for _, k := range []string{"application.appId", "application.projectId", "application.appName", "his_app_id", "pcloud_app_name", "project"} {
			put(k, aid, "部署单元 · appId")
		}
	}
	// The reference platform renders pcloud_subapp_name from realDuName (standardDuToRealDuMap of the origin DU).
	put("pcloud_subapp_name", realDU, "部署单元")
	if startup, declared := pack.Global["spring_start_class"]; declared {
		if _, private := pack.Secret["spring_start_class"]; !private {
			put("spring_start_class", startup, "应用启动类")
		}
	}
	dockerEnv := firstNonEmpty(store.String(svc["env_docker_env"]), store.String(ns["tier"]))
	if dockerEnv != "" {
		put("docker_env", dockerEnv, "目标环境")
	}
	if slice := strings.TrimSpace(store.String(svc["env_slice"])); slice != "" {
		put("SLICE_ID", slice, "环境分片")
		put("slice_id", slice, "环境分片")
	}
	for source, targets := range map[string][]string{
		"config_center.url": {"configcenter_url"}, "iam_endpoint.endpoint": {"blue.iam.master.beta.url", "blue.iam.master.pro.url"},
		"KMS_SERVICEBASE_URL": {"blue.kms.service.beta.url", "blue.kms.service.pro.url"}, "config.tenantid": {"enterprise", "RASP_TENANT_ID"},
		"docker.version": {"docker_version"}, "configcenter.region": {"docker_region"}, "schema.suffix": {"SLICE_ID"},
	} {
		if v := store.Object(vals[source]); v["value"] != nil && !store.Bool(v["secret"]) {
			for _, key := range targets {
				put(key, store.String(v["value"]), store.String(v["source"])+" · "+source)
			}
		}
	}
	if envID := store.Int(ns["environment_id"]); envID > 0 {
		env, err := s.DB.One(ctx, "SELECT region FROM environments WHERE id=$1", envID)
		if err != nil {
			return err
		}
		if region := store.String(env["region"]); region != "" {
			put("docker_region", region, "环境区域")
		}
	}
	additional := store.Object(vals["image.additional.java.opts"])
	opts := store.String(additional["value"])
	if javaRefs && vals["JAVA_OPTS"] == nil && store.Bool(additional["secret"]) {
		return invalid("敏感 JVM 参数请通过敏感配置 JAVA_OPTS 提供")
	}
	if opts == "" && (!javaRefs || vals["image.additional.java.opts"] == nil) {
		if _, sensitive := pack.Secret["java.opts"]; !sensitive {
			opts = pack.Global["java.opts"]
		}
	}
	javaOpts := cceJavaOptions(opts, mountLog)
	if current := store.Object(vals["JAVA_OPTS"]); current["value"] != nil && !store.Bool(current["secret"]) {
		current["value"] = cceJavaOptions(store.String(current["value"]), mountLog)
	}
	if javaRefs && additional["value"] != nil && vals["JAVA_OPTS"] == nil {
		vals["JAVA_OPTS"] = store.Row{"value": javaOpts, "source": store.String(additional["source"]) + " · image.additional.java.opts", "origin": additional["origin"], "locked": additional["locked"]}
	}
	put("JAVA_OPTS", javaOpts, "镜像运行模板 · Java 启动参数")
	return nil
}

func (s *Server) projectArtifact(ctx context.Context, svc, ns, profile, spec, config, template store.Row, pack *configartifact.Package) (store.Row, store.Row, delivery.WorkloadSources, []store.Row, error) {
	vals, bindingIndex, err := s.artifactValues(ctx, svc, config, pack)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	shared, err := s.sharedCCEFiles(ctx, store.Int(ns["environment_id"]), store.Int(ns["id"]))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for _, layer := range []map[string]string{shared.Global, shared.Infrastructure} {
		for k, v := range layer {
			if vals[k] == nil {
				vals[k] = store.Row{"value": v, "source": "环境共享配置包"}
			}
		}
	}
	name := store.String(svc["name"])
	id := store.Int(svc["config_artifact_version_id"])
	javaRefs := artifactJavaRefsEnabled(template["definition"])
	mountLog := store.String(store.Object(vals["image.log4j2.mount.enabled"])["value"]) == "true"
	if err = s.applyArtifactRuntimeInputs(ctx, svc, ns, vals, pack, javaRefs, mountLog); err != nil {
		return nil, nil, nil, nil, err
	}
	runtime := artifactSettings(svc["artifact_runtime_sources"])
	declaredSecretRefs := configartifact.References(pack.Secret)
	plan, err := configartifact.Project(pack, s.recipeLookup(ctx, vals, false), runtime, func(k string) bool { return sensitiveCatalogKeys[k] || declaredSecretRefs[k] })
	if err != nil {
		return nil, nil, nil, nil, invalid(err.Error())
	}
	privateKeys := map[string]bool{}
	for _, k := range plan.Private {
		privateKeys[k] = true
	}
	javaKeys := map[string]bool{}
	if javaRefs {
		secretKeys := requiredKeys(profile, store.Int(svc["app_id"]), "secret_refs")
		for _, raw := range store.Array(config["secret_env"]) {
			secretKeys[store.String(store.Object(raw)["key"])] = true
		}
		javaKeys, err = artifactJavaRuntimeKeys(vals, bindingIndex, func(key string) bool {
			return sensitiveCatalogKeys[key] || declaredSecretRefs[key] || privateKeys[key] || secretKeys[key]
		})
		if err != nil {
			return nil, nil, nil, nil, invalid(err.Error())
		}
	}
	meta := store.Row{"id": id, "version": pack.Version, "digest": pack.Digest}
	missingFields := []store.Row{}
	for _, k := range slices.Sorted(maps.Keys(plan.Missing)) {
		missingFields = append(missingFields, store.Row{"key": k, "secret": plan.Missing[k]})
	}
	if len(missingFields) > 0 {
		return config, spec, nil, missingFields, nil
	}
	selected := store.Row{}
	for k := range plan.Sources {
		if v, ok := vals[k]; ok {
			selected[k] = v
		}
	}
	nested, err := s.expandSecretInputs(ctx, pack, vals, selected)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if len(nested) > 0 {
		return config, spec, nil, nested, nil
	}
	recipe := store.Row{"app_id": svc["app_id"], "version_id": id, "keys": plan.Private, "inputs": selected}
	// Resolve with masked values to catch local cycles without decrypting any credentials in the preview.
	if _, err = configartifact.ResolvePrivate(pack, plan.Private, s.recipeLookup(ctx, selected, false)); err != nil {
		return nil, nil, nil, nil, invalid(err.Error())
	}
	result := store.Clone(config)
	spec = store.Clone(spec)
	files := []any{}
	certs := []any{}
	certNames := map[string]bool{}
	for _, raw := range store.Array(config["files"]) {
		f := store.Object(raw)
		entries := store.Array(f["entries"])
		if len(entries) > 0 && store.Int(store.Object(entries[0])["certificate_version_id"]) > 0 {
			for _, v := range entries {
				k := store.String(store.Object(v)["key"])
				if certNames[k] {
					return nil, nil, nil, nil, invalid("证书文件名重复: " + k)
				}
				certNames[k] = true
				certs = append(certs, v)
			}
		} else {
			files = append(files, f)
		}
	}
	fileNames := map[string]bool{}
	paths := map[string]bool{}
	for _, raw := range files {
		f := store.Object(raw)
		fileNames[store.String(f["name"])] = true
	}
	addFile := func(n, kind string, entries []any) error {
		if fileNames[n] {
			return invalid("配置制品与已有文件对象重名: " + n)
		}
		fileNames[n] = true
		for _, v := range entries {
			p := store.String(store.Object(v)["mount_path"])
			if p != "" {
				if paths[p] {
					return invalid("配置制品挂载路径冲突: " + p)
				}
				paths[p] = true
			}
		}
		files = append(files, store.Row{"name": n, "kind": kind, "entries": entries, "origin": meta})
		return nil
	}
	entry := func(k, v string) store.Row { return store.Row{"key": k, "value": v, "mount_path": "/app/config/" + k} }
	trace := delivery.WorkloadSources{}
	names := delivery.ObjectNames(delivery.RenderInput{Name: name, Spec: spec, Profile: delivery.Merge(delivery.Defaults.Profile, profile)})
	plainName := store.String(names["properties"])
	prodName := sharedCCEPackageName
	secName := name + "-secret-properties"
	if plainName == "" {
		plainName = name + "-properties"
	}
	// A binding or unit override must never rewrite a namespace-wide ConfigMap.
	// Spring reads custom after iac/global, so a unit can override their values.
	custom := map[string]string{}
	for k, v := range plan.Global {
		if base, ok := shared.value(k); !ok || base != v {
			custom[k] = v
		}
	}
	maps.Copy(custom, plan.Custom)
	for _, raw := range store.Array(config["env"]) {
		r := store.Object(raw)
		key := store.String(r["key"])
		if !sharedFileEntry(r) || r["value"] == nil || privateKeys[key] || declaredSecretRefs[key] || store.Bool(store.Object(vals[key])["secret"]) {
			continue
		}
		value := store.String(r["value"])
		base, ok := shared.value(key)
		if !ok || base != value {
			custom[key] = value
		} else if store.Bool(r["locked"]) || store.Object(r["origin"])["level"] == "global" {
			delete(custom, key)
		}
	}
	unitEntries := []any{entry("application-custom.properties", configartifact.Text(custom))}
	if mountLog {
		logXML := defaultArtifactLog
		if explicitArtifactLog(vals) {
			logXML = store.String(store.Object(vals["log4j2-std.xml"])["value"])
		}
		unitEntries = append(unitEntries, entry("log4j2-std.xml", logXML))
	}
	if err = addFile(plainName, "files", unitEntries); err != nil {
		return nil, nil, nil, nil, err
	}
	if err = addFile(prodName, "files", shared.entries()); err != nil {
		return nil, nil, nil, nil, err
	}
	production := store.Object(files[len(files)-1])
	production["origin"] = store.Row{"scope_type": "environment", "scope_id": ns["environment_id"]}
	production["external"] = store.Bool(spec["native_origin"])
	if len(plan.Private) > 0 {
		entries := []any{store.Row{"key": "application-secret.properties", "artifact_recipe": recipe, "mount_path": "/app/config/application-secret.properties"}}
		if _, ok := pack.Secret["spring_start_class"]; ok {
			entries = append(entries, store.Row{"key": "spring_start_class", "artifact_recipe": recipe, "property": "spring_start_class"})
			c := store.Object(spec["container"])
			env := store.Array(c["env"])
			for _, v := range env {
				if store.Object(v)["name"] == "spring_start_class" {
					return nil, nil, nil, nil, invalid("启动类已在容器变量中定义")
				}
			}
			c["env"] = append(env, store.Row{"name": "spring_start_class", "valueFrom": store.Row{"secretKeyRef": store.Row{"name": secName, "key": "spring_start_class"}}})
			spec["container"] = c
		}
		if err = addFile(secName, "secret_files", entries); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	if len(certs) > 0 {
		if err = addFile(name+"-env-secret", "secret_files", certs); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	result["files"] = files
	publicEnv := requiredKeys(profile, store.Int(svc["app_id"]), "required_params")
	privateEnv := requiredKeys(profile, store.Int(svc["app_id"]), "secret_refs")
	privateEnv["RASP_SECRET"] = true
	if javaRefs {
		privateEnv["JAVA_OPTS"] = true
	}
	publicEnv["spring_start_class"] = true
	for _, k := range artifactRuntimeKeys {
		publicEnv[k] = true
	}
	for _, k := range cnncCustomRuntimeKeys {
		publicEnv[k] = true
	}
	maps.Copy(publicEnv, javaKeys)
	for _, param := range store.Array(store.Object(template["definition"])["parameters"]) {
		publicEnv[store.String(store.Object(param)["source"])] = true
	}
	rows := []any{}
	for _, k := range slices.Sorted(maps.Keys(publicEnv)) {
		v := store.Object(vals[k])
		if v["value"] != nil && !store.Bool(v["secret"]) && !sensitiveCatalogKeys[k] && !declaredSecretRefs[k] && !privateKeys[k] {
			origin := v["origin"]
			if origin == nil {
				origin = store.Row{"scope_type": "service", "version": id}
			}
			rows = append(rows, store.Row{"key": k, "value": v["value"], "origin": origin, "locked": v["locked"]})
			key := "ConfigMap/" + store.String(names["configmap"])
			trace[key] = append(trace[key], store.Row{"key": k, "path": "data." + k, "source": v["source"]})
		}
	}
	result["env"] = rows
	definition := store.JSON(template["definition"])
	secretRows := []any{}
	for _, v := range store.Array(config["secret_env"]) {
		k := store.String(store.Object(v)["key"])
		if privateEnv[k] || strings.Contains(definition, "${secret."+k+"}") {
			secretRows = append(secretRows, v)
		}
	}
	result["secret_env"] = secretRows
	addTrace := func(object, path, k, source string) {
		trace[object] = append(trace[object], store.Row{"path": path, "key": k, "source": source, "artifact_version_id": id})
	}
	for _, k := range slices.Sorted(maps.Keys(plan.Custom)) {
		addTrace("ConfigMap/"+plainName, "data.application-custom.properties", k, "普通配置制品 · "+pack.GlobalVersion)
	}
	for _, k := range slices.Sorted(maps.Keys(plan.Global)) {
		if _, local := custom[k]; local {
			addTrace("ConfigMap/"+plainName, "data.application-custom.properties", k, plan.Sources[k])
		}
	}
	for _, k := range slices.Sorted(maps.Keys(shared.Global)) {
		addTrace("ConfigMap/"+prodName, "data.application-global.properties", k, "公共或环境配置")
	}
	for _, k := range slices.Sorted(maps.Keys(shared.Infrastructure)) {
		addTrace("ConfigMap/"+prodName, "data.application-iac.properties", k, "环境基础设施")
	}
	for _, k := range plan.Private {
		addTrace("Secret/"+secName, "data.application-secret.properties", k, "原生敏感属性 · "+pack.Version)
	}
	for _, k := range slices.Sorted(maps.Keys(plan.Sources)) {
		if _, ok := plan.Global[k]; ok {
			continue
		}
		target := "ConfigMap/" + plainName
		if declaredSecretRefs[k] || store.Bool(store.Object(vals[k])["secret"]) {
			target = "Secret/" + secName
		}
		addTrace(target, "引用", k, plan.Sources[k])
	}
	for _, entry := range certs {
		v := store.Object(entry)
		addTrace("Secret/"+name+"-env-secret", "data."+store.String(v["key"]), store.String(v["field_key"]), fmt.Sprintf("证书 %v · %v", v["field_key"], v["mount_path"]))
	}
	result["artifact"] = meta
	return result, spec, trace, nil, nil
}
