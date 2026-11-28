package ccebaseline

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var safePropKey = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,199}$`)

func IsCustomPropertySource(src string) bool {
	for _, line := range strings.Split(src, "\n") {
		if i := strings.LastIndex(line, "#"); i >= 0 {
			name := line[i+1:]
			if name == "application-custom.properties" || name == "custom.properties" {
				return true
			}
		}
	}
	return false
}

func (a *analyzer) diagnose(s *snapshot) {
	issues := []HealthIssue{}
	seenIssue := map[string]bool{}
	addIssue := func(severity, code, target, message, suggestion string) {
		key := severity + "|" + code + "|" + target + "|" + message
		if seenIssue[key] {
			return
		}
		seenIssue[key] = true
		issues = append(issues, HealthIssue{
			Severity:   severity,
			Code:       code,
			Target:     target,
			Message:    message,
			Suggestion: suggestion,
		})
	}

	// 1-6. Live-config & workload health checks across all namespaces.
	for _, ns := range s.Namespaces {
		cms := map[string]*configMap{}
		for i := range ns.ConfigMaps {
			cms[ns.ConfigMaps[i].Name] = &ns.ConfigMaps[i]
		}
		// Check 1: Plaintext secret keys inside non-Secret ConfigMaps (never expose secret values!).
		for _, cm := range ns.ConfigMaps {
			cmRef := source(ns.Name, "ConfigMap", cm.Name)
			for _, k := range keys(cm.Data) {
				v := cm.Data[k]
				if isPropertyFile(k) {
					pf := a.parseFile(&cm, k, cmRef+"#"+k)
					for _, pk := range keys(pf.values) {
						pv := strings.TrimSpace(pf.values[pk])
						if pv == "" || concealed(pv) || strings.Contains(pv, "${") || strings.Contains(pv, "$(") {
							continue
						}
						if sensitiveKey(pk) {
							addIssue("critical", "PLAINTEXT_SECRET_IN_CONFIGMAP", cmRef+"#"+k+"/"+pk,
								fmt.Sprintf("ConfigMap %s 的属性文件 %s 包含疑似明文敏感键 %s", cm.Name, k, pk),
								"请迁移至加密配置目录（secret_env）或 K8s Secret/J2C 加密制品，并轮换凭据")
						}
					}
					continue
				}
				trimmed := strings.TrimSpace(v)
				if trimmed == "" || concealed(trimmed) || strings.Contains(trimmed, "${") || strings.Contains(trimmed, "$(") {
					continue
				}
				if sensitiveKey(k) {
					addIssue("critical", "PLAINTEXT_SECRET_IN_CONFIGMAP", cmRef+"#"+k,
						fmt.Sprintf("ConfigMap %s 包含疑似明文敏感键 %s", cm.Name, k),
						"请迁移至环境/应用敏感配置项或 K8s Secret，禁止在 ConfigMap 中明文存放密钥")
				}
			}
		}

		// Track shared ConfigMap mount consistency in the namespace.
		hasSharedCM := cms["production-deploy-config"] != nil
		mountedShared := []string{}
		unmountedShared := []string{}
		for _, w := range ns.Workloads {
			wRef := source(ns.Name, w.Kind, w.Name)
			usesShared := false
			for _, v := range w.Volumes {
				if str(v["type"]) == "ConfigMap" && str(v["source"]) == "production-deploy-config" {
					usesShared = true
					break
				}
			}
			if hasSharedCM {
				if usesShared {
					mountedShared = append(mountedShared, wRef)
				} else {
					unmountedShared = append(unmountedShared, wRef)
				}
			}
			for _, c := range w.Containers {
				cRef := wRef + "/" + c.Name
				// Check 3: Stale pcloud_subapp_name mismatch.
				for _, r := range c.EnvFrom {
					if r.Kind == "ConfigMap" {
						if cm := cms[r.Name]; cm != nil {
							if sub := strings.TrimSpace(cm.Data["pcloud_subapp_name"]); sub != "" && sub != w.Name {
								addIssue("warning", "STALE_SUBAPP_NAME", cRef,
									fmt.Sprintf("ConfigMap %s 中的 pcloud_subapp_name (%s) 与工作负载名 %s 不一致", cm.Name, sub, w.Name),
									"部署单元身份以 K8s Workload 名称为准，建议修正 ConfigMap 中的陈旧标识")
							}
						}
					}
				}
				// Check 4: Missing health probes.
				if len(c.ReadinessProbe) == 0 && len(c.LivenessProbe) == 0 && len(c.StartupProbe) == 0 {
					addIssue("warning", "MISSING_PROBES", cRef,
						"容器未配置 readinessProbe / livenessProbe / startupProbe 探针",
						"请补充探针配置以避免滚动发布期间流量黑洞")
				}
				// Check 5: Missing CPU/memory limits.
				limits := obj(c.Resources["limits"])
				if limits["cpu"] == nil || limits["memory"] == nil {
					addIssue("warning", "MISSING_RESOURCE_LIMITS", cRef,
						"容器缺少完整的 CPU 或内存资源上限（resources.limits）",
						"请在部署规格或环境结构参数中补齐 CPU/内存限制")
				}
			}
		}
		// Check 6: Shared ConfigMap drift or unreferenced shared CM.
		if hasSharedCM {
			if len(mountedShared) == 0 && len(ns.Workloads) > 0 {
				addIssue("info", "SHARED_CONFIG_DRIFT", source(ns.Name, "ConfigMap", "production-deploy-config"),
					"命名空间存在 production-deploy-config，但当前没有任何工作负载挂载该共享配置包",
					"确认该 ConfigMap 是否已废弃或应由应用统一挂载")
			} else if len(mountedShared) > 0 && len(unmountedShared) > 0 {
				for _, target := range unmountedShared {
					addIssue("info", "SHARED_CONFIG_DRIFT", target,
						"同命名空间其他工作负载挂载了 production-deploy-config，但当前工作负载未挂载",
						"核对是否属于独立配置交付模式或遗漏共享配置挂载")
				}
			}
		}
	}

	// Check 2 (broken/relative endpoints) + Middleware discovery + Custom property files.
	middlewareMap := map[string]MiddlewareCandidate{}
	customFiles := map[string]map[string]string{}
	for _, f := range a.plan.Fields {
		if f.Category != CategoryRuntime || f.Secret || f.Value == nil {
			continue
		}
		val := strings.TrimSpace(*f.Value)
		if val == "" || strings.Contains(val, "${") || strings.Contains(val, "$(") || unsafeValue(val) {
			continue
		}
		// Check 2: Broken/relative endpoint detection.
		if isBrokenEndpoint(f.Key, val) {
			target := f.Unit
			if target == "" {
				target = f.Scope + "/" + f.AppKey
			}
			addIssue("warning", "BROKEN_RELATIVE_ENDPOINT", target+"#"+f.Key,
				fmt.Sprintf("端点配置 %s 的值疑似为相对路径或缺少主机地址", f.Key),
				"请核对环境配置并替换为完整的协议与主机端口地址")
		}
		// Discover middleware candidates from well-known non-secret XAC runtime keys.
		if cand, ok := detectMiddlewareCandidate(f.Key, val, f.Source); ok {
			if _, exists := middlewareMap[cand.Key]; !exists {
				middlewareMap[cand.Key] = cand
			}
		}
		// Collect per-application application-custom.properties for app_config_artifact_drafts.
		if f.Scope == ScopeApplication && !f.Pending && IsCustomPropertySource(f.Source) && safePropKey.MatchString(f.Key) && f.AppKey != "" {
			if customFiles[f.AppKey] == nil {
				customFiles[f.AppKey] = map[string]string{}
			}
			customFiles[f.AppKey][f.Key] = *f.Value
		}
	}

	sort.Slice(issues, func(i, j int) bool {
		if issues[i].Severity != issues[j].Severity {
			return severityRank(issues[i].Severity) < severityRank(issues[j].Severity)
		}
		if issues[i].Code != issues[j].Code {
			return issues[i].Code < issues[j].Code
		}
		return issues[i].Target < issues[j].Target
	})
	a.plan.HealthIssues = issues

	middleware := make([]MiddlewareCandidate, 0, len(middlewareMap))
	for _, k := range keys(middlewareMap) {
		middleware = append(middleware, middlewareMap[k])
	}
	a.plan.DiscoveredMiddleware = middleware
	a.plan.CustomPropertyFiles = customFiles

	// Collect suggested registry organizations per project.
	orgSets := map[string]map[string]bool{}
	for _, app := range a.plan.Applications {
		if app.ProjectKey == "" || app.Organization == "" {
			continue
		}
		if orgSets[app.ProjectKey] == nil {
			orgSets[app.ProjectKey] = map[string]bool{}
		}
		orgSets[app.ProjectKey][app.Organization] = true
	}
	suggestedOrgs := map[string][]string{}
	for _, pk := range keys(orgSets) {
		suggestedOrgs[pk] = keys(orgSets[pk])
	}
	a.plan.SuggestedRegistryOrgs = suggestedOrgs
}

func severityRank(s string) int {
	switch s {
	case "critical":
		return 0
	case "warning":
		return 1
	default:
		return 2
	}
}

func isBrokenEndpoint(key, val string) bool {
	upper := strings.ToUpper(key)
	endpointKey := upper == "IAM_HOST" || upper == "IAM_ENDPOINT" || upper == "OBS_ENDPOINT" ||
		upper == "DATASOURCE_URL" || upper == "GAUSS_URL" || upper == "REDIS_URL" ||
		upper == "KAFKA_SERVER" || upper == "ETCD_URL" || upper == "MQS_SERVER" ||
		upper == "CONFIG_CENTER_URL" || strings.HasSuffix(upper, "_ENDPOINT")
	if !endpointKey {
		return false
	}
	if strings.HasPrefix(val, "/") || strings.Contains(val, ":///") {
		return true
	}
	if upper == "IAM_HOST" && !strings.ContainsAny(val, ".:") && !strings.EqualFold(val, "localhost") {
		return true
	}
	return false
}

func detectMiddlewareCandidate(key, val, src string) (MiddlewareCandidate, bool) {
	lower := strings.ToLower(strings.TrimSpace(key))
	var resType string
	switch lower {
	case "datasource_url", "datasource_url_1", "gauss_url", "gauss_ip_port", "spring.datasource.url":
		resType = "gauss_db"
	case "redis_url", "redis_host", "spring.redis.host", "spring.data.redis.host":
		resType = "redis"
	case "etcd_url", "etcd_endpoints":
		resType = "etcd"
	case "mqs_server", "rocketmq_namesrv", "erp_mq_server", "mq.namesrv.addr":
		resType = "mqs"
	case "kafka_server", "spring.kafka.bootstrap-servers":
		resType = "kafka"
	case "obs_endpoint", "obs_url":
		resType = "obs"
	case "iam_host", "iam_endpoint":
		resType = "iam_endpoint"
	case "config_center_url", "spring.cloud.config.uri":
		resType = "config_center"
	default:
		return MiddlewareCandidate{}, false
	}
	endpoint := sanitizeEndpoint(val)
	if endpoint == "" || isBrokenEndpoint(key, endpoint) {
		return MiddlewareCandidate{}, false
	}
	candKey := resType + "/" + endpoint
	return MiddlewareCandidate{
		Key:      candKey,
		Type:     resType,
		Name:     resType + "-" + strings.NewReplacer("://", "-", "/", "-", ":", "-", ",", "-", ".", "-").Replace(endpoint),
		Endpoint: endpoint,
		Source:   firstSourceLine(src),
	}, true
}

func sanitizeEndpoint(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "jdbc:") {
		s = strings.TrimPrefix(s, "jdbc:")
		if idx := strings.Index(s, "://"); idx > 0 {
			s = s[idx+3:]
		}
		if q := strings.IndexAny(s, "?&;"); q > 0 {
			s = s[:q]
		}
		if at := strings.LastIndex(s, "@"); at >= 0 {
			s = s[at+1:]
		}
		return strings.TrimSpace(s)
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			return u.Scheme + "://" + u.Host
		}
		return ""
	}
	if q := strings.IndexAny(s, "?&;"); q > 0 {
		s = s[:q]
	}
	if at := strings.LastIndex(s, "@"); at >= 0 {
		s = s[at+1:]
	}
	if len(s) > 200 || !strings.ContainsAny(s, ".:") {
		return ""
	}
	return s
}

func firstSourceLine(src string) string {
	if i := strings.IndexByte(src, '\n'); i >= 0 {
		return src[:i]
	}
	return src
}
