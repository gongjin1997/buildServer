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

// the standard 1.6.4 template renders a DU with three k8s packages. This file builds their configuration objects for a unit created
// with the standard layout (delivery.LayoutStandard); units created earlier keep the projection in artifact_projection.go and
// cce_shared_config.go.

// standardRuntimeKeys are the keys of the reference platform's runtime ConfigMap (pkg/image/k8s/templates/configmap.mustache).
// EMPTY and RASP_SECRET are not among them: the reference platform's empty reference only resolves expressions, and the RASP
// credential travels in the unit's Secret.
var standardRuntimeKeys = strings.Fields("APM2_BACKEND_SERVICE APM2_ENABLED APM2_KAFKA DU_NAME JAVA_OPTS ORIGIN_DU_NAME RASP_BACKEDN_URL RASP_ENABLED RASP_TENANT_ID SERVER_SCHEMA SLICE_ID SW_CONFIG XARMOR_RUNTIMEHOME X_ARMOR_LOG_PATH X_ARMOR_RUNTIME_HOME application.appId application.appName application.projectId blue.iam.master.beta.url blue.iam.master.pro.url blue.kms.service.beta.url blue.kms.service.pro.url configcenter_ssl_verify configcenter_url docker_env docker_region docker_version enterprise guomi.encrypt.sm4.enabled guomi.gmtls.alias guomi.gmtls.ciphers guomi.gmtls.enabled guomi.gmtls.enabled-protocols guomi.gmtls.key-store guomi.hmac.enabled guomi.iamjwt.enabled hae.config.enabled his_app_id hwenvironment pcloud_app_name pcloud_subapp_name project rocketmq.client.logUseSlf4j server.ssl.key-store-provider slice_id spring.cloud.bootstrap.enabled spring.profiles.active starling.metadata.loader.init-async starling.service.mqs.start-before-ready.enabled")

// standardRuntimeInputKeys are the configuration keys the reference platform's image package reads to build the runtime ConfigMap and
// JAVA_OPTS (pkg/image/k8s/values.mustache). A standard-layout unit uses them whether or not its artifact references them, so
// a sensitive one (RASP_SECRET) reaches the unit's Secret.
var standardRuntimeInputKeys = strings.Fields("TLS_ENABLE config.tenantid configcenter.url configcenter.region docker.version docker.env hwenvironment slice_id schema.suffix RASP_ENABLED RASP_BACKEDN_URL RASP_SECRET APM2_ENABLED APM2_BACKEND_SERVICE APM2_KAFKA SW_CONFIG KMS_SERVICEBASE_URL IAM_ENDPOINT guomi.encrypt.sm4.enabled guomi.hmac.enabled guomi.gmtls.enabled business.starling.metadata.loader.init-async business.starling.service.mqs.start-before-ready.enabled business.rocketmq.client.logUseSlf4j ROCKETMQ_CLIENT_LOGUSESLF4J image.additional.java.opts image.configmap.opt.trustStorePassword image.log4j2.mount.enabled log4j2.content log4j2-std.xml")

// standardUnitRefs adds the reference platform's runtime inputs to the keys a standard-layout unit uses.
func standardUnitRefs(refs map[string]bool) map[string]bool {
	out := maps.Clone(refs)
	if out == nil {
		out = map[string]bool{}
	}
	for _, k := range standardRuntimeInputKeys {
		out[k] = true
	}
	return out
}

const (
	standardJavaDefaults  = "-Dstarling.metadata.loader.platform-metadata-report.url=/publicservices/publicservice/v1/platformMetadataReport -Dapollo.bootstrap.enabled=false"
	standardTrustStoreOpt = "-Djavax.net.ssl.trustStore=" + commonCertificateDir + "/cacerts"
)

// templateEnabled mirrors the truthiness of the reference platform's template engine (CustomObjectHandler): a missing value, false,
// disabled and 0 switch a section off.
func templateEnabled(value store.Row) bool {
	if value["value"] == nil || store.Bool(value["secret"]) {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(store.String(value["value"]))) {
	case "", "false", "disabled", "0":
		return false
	}
	return true
}

// unitTLS reports the reference platform's TLS_ENABLE switch for a unit: HTTPS probes, the https Service port, the ELB listener on
// 443 and SERVER_SCHEMA=https all follow it.
func unitTLS(config store.Row) bool {
	for _, raw := range store.Array(config["env"]) {
		if e := store.Object(raw); e["key"] == "TLS_ENABLE" {
			return templateEnabled(e)
		}
	}
	return false
}

// unitAppID is the unit's appId: the deployment attribute first, then the APP_ID value of its configuration.
func unitAppID(svc, config store.Row) string {
	if id := store.String(store.Object(svc["unit_attributes"])["appId"]); id != "" {
		return id
	}
	for _, raw := range store.Array(config["env"]) {
		if e := store.Object(raw); e["key"] == "APP_ID" && e["value"] != nil {
			return store.String(e["value"])
		}
	}
	return ""
}

// applyStandardRuntimeInputs fills the inputs of the reference platform's runtime ConfigMap the way values.mustache does: each key
// takes the unit's own value when its configuration defines one, then the reference platform's source key, then the reference platform's default.
// Keys the reference platform requires without a default (APM2_BACKEND_SERVICE, KMS_SERVICEBASE_URL …) are left out when the
// environment does not provide them.
func (s *Server) applyStandardRuntimeInputs(ctx context.Context, svc, ns, vals store.Row, pack *configartifact.Package, javaRefs, mountLog, hasCacerts bool) (map[string]bool, error) {
	name := store.String(svc["name"])
	computed := map[string]bool{}
	put := func(k, v, source string) {
		if _, ok := vals[k]; !ok {
			vals[k] = store.Row{"value": v, "source": source}
			computed[k] = true
		}
	}
	plain := func(k string) (string, string, bool) {
		v := store.Object(vals[k])
		if v["value"] == nil || store.Bool(v["secret"]) {
			return "", "", false
		}
		return store.String(v["value"]), store.String(v["source"]) + " · " + k, true
	}
	// from copies the first available source key; a constant default applies when none is set.
	from := func(target, fallback string, sources ...string) {
		for _, source := range sources {
			if v, origin, ok := plain(source); ok {
				put(target, v, origin)
				return
			}
		}
		if fallback != "\x00" {
			put(target, fallback, "标准镜像部署模板默认值")
		}
	}
	const required = "\x00"
	originDU, realDU := serviceDUIdentity(svc)
	put("DU_NAME", name, "部署单元")
	put("ORIGIN_DU_NAME", originDU, "部署单元")
	// The reference platform EMPTY (空值引用) is a parameter whose value is empty: ${EMPTY} renders as an empty string, e.g.
	// com.huawei.erp.lock.password. It is written to the global file when the artifact references it.
	if _, ok := vals["EMPTY"]; !ok {
		vals["EMPTY"] = store.Row{"value": "", "source": "空值引用"}
	}
	put("ADS_GRAY", "pro", "标准镜像部署模板默认值")
	// The reference platform sets hae.config.enabled=true because its ConfigCenter Secret carries the ACC envelope. The platform
	// delivers sensitive values through the unit's Secret instead, so the config centre client stays off.
	put("hae.config.enabled", "false", "敏感值由部署单元 Secret 交付")
	put("configcenter_ssl_verify", "false", "标准镜像部署模板默认值")
	put("spring.cloud.bootstrap.enabled", "false", "标准镜像部署模板默认值")
	put("spring.profiles.active", "uat", "标准镜像部署模板默认值")
	for key, path := range map[string]string{"X_ARMOR_LOG_PATH": "/applog/rasp/runtime", "X_ARMOR_RUNTIME_HOME": "/applog/rasp", "XARMOR_RUNTIMEHOME": "/applog/rasp"} {
		put(key, path, "标准镜像部署模板默认值")
	}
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
	from("docker_env", required, "docker.env")
	if dockerEnv := firstNonEmpty(store.String(svc["env_docker_env"]), store.String(ns["tier"])); dockerEnv != "" {
		put("docker_env", dockerEnv, "目标环境")
	}
	from("slice_id", required, "slice_id")
	if slice := strings.TrimSpace(store.String(svc["env_slice"])); slice != "" {
		put("slice_id", slice, "环境分片")
	}
	put("slice_id", "000", "标准镜像部署模板默认值")
	from("SLICE_ID", "", "schema.suffix")
	from("hwenvironment", "uat", "hwenvironment")
	from("enterprise", required, "config.tenantid")
	from("RASP_TENANT_ID", required, "enterprise", "config.tenantid")
	from("RASP_ENABLED", "false", "RASP_ENABLED")
	from("RASP_BACKEDN_URL", "", "RASP_BACKEDN_URL")
	from("APM2_ENABLED", "true", "APM2_ENABLED")
	from("configcenter_url", required, "configcenter.url", "config_center.url")
	from("docker_version", required, "docker.version")
	from("docker_region", required, "configcenter.region")
	if envID := store.Int(ns["environment_id"]); envID > 0 {
		env, err := s.DB.One(ctx, "SELECT region FROM environments WHERE id=$1", envID)
		if err != nil {
			return nil, err
		}
		if region := store.String(env["region"]); region != "" {
			put("docker_region", region, "环境区域")
		}
	}
	for _, key := range []string{"blue.kms.service.beta.url", "blue.kms.service.pro.url"} {
		from(key, required, "KMS_SERVICEBASE_URL")
	}
	for _, key := range []string{"blue.iam.master.beta.url", "blue.iam.master.pro.url"} {
		from(key, required, "IAM_ENDPOINT", "iam_endpoint.endpoint")
	}
	from("guomi.iamjwt.enabled", required, "guomi.encrypt.sm4.enabled")
	gmtls := templateEnabled(store.Object(vals["guomi.gmtls.enabled"]))
	if gmtls {
		for key, value := range map[string]string{
			"guomi.gmtls.alias":             "metasaas_guomi_sig,metasaas_guomi_enc",
			"guomi.gmtls.key-store":         commonCertificateDir + "/te_guomi_sig.pfx" + commonCertificateDir + "/te_guomi_enc.pfx",
			"guomi.gmtls.enabled-protocols": "GMTLS",
			"guomi.gmtls.ciphers":           "ECC_SM4_GCM_SM3,ECDHE_SM4_GCM_SM3",
			"server.ssl.key-store-provider": "BC",
		} {
			put(key, value, "标准镜像部署模板 · 国密 TLS")
		}
	}
	from("rocketmq.client.logUseSlf4j", "true", "business.rocketmq.client.logUseSlf4j")
	from("starling.metadata.loader.init-async", "false", "business.starling.metadata.loader.init-async")
	from("starling.service.mqs.start-before-ready.enabled", "false", "business.starling.service.mqs.start-before-ready.enabled")
	schema := "http"
	if templateEnabled(store.Object(vals["TLS_ENABLE"])) {
		schema = "https"
	}
	put("SERVER_SCHEMA", schema, "TLS_ENABLE")

	// JAVA_OPTS = default + apm + caCerts + guomi + mqs + custom, as in values.mustache.
	additional := store.Object(vals["image.additional.java.opts"])
	custom := store.String(additional["value"])
	if javaRefs && vals["JAVA_OPTS"] == nil && store.Bool(additional["secret"]) {
		return nil, invalid("敏感 JVM 参数请通过敏感配置 JAVA_OPTS 提供")
	}
	if custom == "" && (!javaRefs || vals["image.additional.java.opts"] == nil) {
		if _, sensitive := pack.Secret["java.opts"]; !sensitive {
			custom = pack.Global["java.opts"]
		}
	}
	parts := []string{standardJavaDefaults}
	if sw, _, ok := plain("SW_CONFIG"); ok {
		parts = append(parts, "-Dskywalking.plugin.kafka.producer_config_json="+sw)
	} else if vals["SW_CONFIG"] == nil {
		parts = append(parts, "-Dskywalking.plugin.kafka.producer_config_json=")
	}
	if hasCacerts {
		parts = append(parts, standardTrustStoreOpt)
	}
	if gmtls {
		password, _, _ := plain("image.configmap.opt.trustStorePassword")
		parts = append(parts, "-Djavax.net.ssl.trustStoreType=PKCS12 -Djavax.net.ssl.trustStoreProvider=BC -Djavax.net.ssl.trustStorePassword="+password+" -Djdk.tls.client.protocols=TLSv1.2,TLSv1.3")
	}
	slf4j := "true"
	if v, _, ok := plain("ROCKETMQ_CLIENT_LOGUSESLF4J"); ok {
		slf4j = v
	}
	parts = append(parts, "-Drocketmq.client.logUseSlf4j="+slf4j)
	if custom != "" {
		parts = append(parts, custom)
	}
	javaOpts := cceJavaOptions(strings.Join(parts, " "), mountLog)
	if current := store.Object(vals["JAVA_OPTS"]); current["value"] != nil && !store.Bool(current["secret"]) {
		current["value"] = cceJavaOptions(store.String(current["value"]), mountLog)
	}
	if javaRefs && additional["value"] != nil && vals["JAVA_OPTS"] == nil {
		vals["JAVA_OPTS"] = store.Row{"value": javaOpts, "source": store.String(additional["source"]) + " · image.additional.java.opts", "origin": additional["origin"], "locked": additional["locked"]}
	}
	put("JAVA_OPTS", javaOpts, "标准镜像部署模板 · Java 启动参数")
	return computed, nil
}

// projectStandardArtifact turns a standard-layout unit's configuration artifact and effective configuration into the objects of
// the standard 1.6.4 config packages (pkg/global/k8s, pkg/secret/k8s, pkg/image/k8s); a unit without an artifact projects
// an empty one:
//   - <unit>-properties holds application-custom.properties, the artifact's properties as written;
//   - <unit>-production-config holds application.properties, log4j2-std.xml and application-global.properties,
//     which carries only the keys the artifact references (GlobalDeployParamsBuilder.buildExternalParams);
//   - <unit>-certs-secret holds the unit's certificates, mounted file by file;
//   - <unit>-configmap holds the runtime variables of configmap.mustache.
//
// The reference platform encrypts sensitive values into the ConfigCenter Secret with Huawei's ACC codec. The platform does not
// implement that codec: sensitive variables stay in the unit's Secret (envFrom) and an artifact's private
// properties in the application-secret.properties Secret file, which is why the profile list gains "secret"
// for a unit that has such properties.
func (s *Server) projectStandardArtifact(ctx context.Context, svc, ns, profile, spec, config, template store.Row, pack *configartifact.Package) (store.Row, store.Row, delivery.WorkloadSources, []store.Row, error) {
	vals, bindingIndex, err := s.artifactValues(ctx, svc, config, pack)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	// Environment values and the public keys derived from the environment's own resource instances remain a
	// source for references the unit does not resolve itself.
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
	// The reference platform always ships log4j2-std.xml with its JVM option (log4j2.content, or the platform's default file).
	// The switch image.log4j2.mount.enabled, whose public default is off, governs units created before the standard layout.
	const mountLog = true
	computed, err := s.applyStandardRuntimeInputs(ctx, svc, ns, vals, pack, javaRefs, mountLog, certNames["cacerts"])
	if err != nil {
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
	if plainName == "" {
		plainName = name + "-properties"
	}
	secName := name + "-secret-properties"

	// The runtime ConfigMap: the reference platform's keys, the unit's declared parameters and the JAVA_OPTS references.
	// The runtime ConfigMap: the reference platform's keys, the application template's declared parameters (required_params), the
	// template parameters and the JAVA_OPTS references. Other configuration keys are parameters: they reach the
	// unit through the references of its artifact (application-global.properties).
	publicEnv := requiredKeys(profile, store.Int(svc["app_id"]), "required_params")
	publicEnv["spring_start_class"] = true
	for _, k := range standardRuntimeKeys {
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

	logXML := defaultArtifactLog
	for _, key := range []string{"log4j2.content", "log4j2-std.xml"} {
		if src := store.Object(vals[key]); src["value"] != nil && !store.Bool(src["secret"]) && store.String(src["value"]) != "" {
			logXML = store.String(src["value"])
			break
		}
	}
	// application-custom.properties is the artifact as written. application-global.properties holds the
	// configuration parameters the artifact references (GlobalDeployParamsBuilder.buildExternalParams); values the
	// image package computes itself (DU_NAME, his_app_id …) are not parameters and reach Spring through the
	// container's environment.
	prodName := store.String(names["production"])
	custom := maps.Clone(plan.Custom)
	global := map[string]string{}
	for k, v := range plan.Global {
		if !computed[k] {
			global[k] = v
		}
	}
	if err = addFile(plainName, "files", []any{entry("application-custom.properties", configartifact.Text(custom))}); err != nil {
		return nil, nil, nil, nil, err
	}
	// The reference platform includes iac, global and custom. The platform's own Secret file for an artifact's private properties
	// (application-secret.properties) is loaded only when its profile is listed, so "secret" joins when it exists.
	profiles := "iac,global,custom"
	if len(plan.Private) > 0 {
		profiles += ",secret"
	}
	production := []any{entry("application.properties", "spring.profiles.include="+profiles+"\n"), entry("application-global.properties", configartifact.Text(global))}
	if mountLog {
		production = append(production, entry("log4j2-std.xml", logXML))
	}
	if err = addFile(prodName, "files", production); err != nil {
		return nil, nil, nil, nil, err
	}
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
	certName := store.String(names["certs"])
	if len(certs) > 0 {
		if err = addFile(certName, "secret_files", certs); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	result["files"] = files
	// The unit's Secret (envFrom) carries the sensitive variables the unit uses: the field projection already keeps
	// only those its artifact references, the unit references explicitly, its application template declares
	// (secret_refs) or its application presets. The reference platform hands them to the ConfigCenter envelope instead.
	result["secret_env"] = store.Array(config["secret_env"])
	addTrace := func(object, path, k, source string) {
		trace[object] = append(trace[object], store.Row{"path": path, "key": k, "source": source, "artifact_version_id": id})
	}
	for _, k := range slices.Sorted(maps.Keys(plan.Custom)) {
		addTrace("ConfigMap/"+plainName, "data.application-custom.properties", k, "普通配置制品 · "+pack.GlobalVersion)
	}
	for _, k := range slices.Sorted(maps.Keys(global)) {
		addTrace("ConfigMap/"+prodName, "data.application-global.properties", k, plan.Sources[k])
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
		addTrace("Secret/"+certName, "data."+store.String(v["key"]), store.String(v["field_key"]), fmt.Sprintf("证书 %v · %v", v["field_key"], v["mount_path"]))
	}
	if id > 0 {
		result["artifact"] = meta
	}
	return result, spec, trace, nil, nil
}
