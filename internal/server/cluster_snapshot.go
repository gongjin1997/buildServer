package server

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

var (
	systemNamespaces = map[string]bool{
		"kube-system":            true,
		"kube-public":            true,
		"kube-node-lease":        true,
		"kube-federation-system": true,
		"cce-addons":             true,
		"monitoring":             true,
	}
	jdbcURLPattern   = regexp.MustCompile(`jdbc:[a-zA-Z0-9_+-]+://[A-Za-z0-9._:,/-]+`)
	hostPortPattern  = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}:[0-9]{2,5}\b`)
	httpsHostPattern = regexp.MustCompile(`https?://[A-Za-z0-9._-]+(?::[0-9]{2,5})?`)
)

func (s *Server) clusterSnapshotRoutes() {
	s.Handle("POST", "/api/clusters/{id}/snapshot", "cluster.manage", false, false, func(q *Request) (any, error) {
		if !q.User.Can("cluster.manage") {
			return nil, forbidden()
		}
		cluster, err := s.get(q.Context(), "clusters", q.ID())
		if err != nil {
			return nil, err
		}
		m := store.Row{}
		if q.R.Body != nil && q.R.ContentLength != 0 {
			m, err = q.Body()
			if err != nil {
				return nil, err
			}
		}
		includeCMData := true
		if v, ok := m["include_configmap_data"]; ok {
			includeCMData = store.Bool(v)
		}
		includeCMData = includeCMData && q.User.Can("secret.view")
		requestedNS := store.Strings(m["namespaces"])
		readConfig := func(string) bool { return includeCMData }
		if includeCMData && !q.User.Can("production.secret") {
			rows, err := s.DB.Query(q.Context(), "SELECT id,name FROM namespaces WHERE cluster_id=$1 AND deleted_at IS NULL", q.ID())
			if err != nil {
				return nil, err
			}
			allowed := map[string]bool{}
			for _, ns := range rows {
				allowed[store.String(ns["name"])] = q.User.In("namespace", store.Int(ns["id"]), "secret.view")
			}
			readConfig = func(name string) bool {
				if permit, found := allowed[name]; found {
					return permit
				}
				return !usableInTier(cluster["tiers"], "prod")
			}
		}
		snapshot, err := s.collectClusterSnapshot(q.Context(), cluster, requestedNS, readConfig)
		if err != nil {
			return nil, err
		}
		q.AuditContext("cluster.snapshot", q.ID(), store.Row{
			"object_name": cluster["name"],
			"namespaces":  len(store.Array(snapshot["namespaces"])),
		})
		return snapshot, nil
	})
	s.Handle("GET", "/api/namespaces/{id}/snapshot", "namespace.view", false, false, func(q *Request) (any, error) {
		if !q.User.In("namespace", q.ID(), "namespace.view") {
			return nil, missing()
		}
		ns, err := s.get(q.Context(), "namespaces", q.ID())
		if err != nil {
			return nil, err
		}
		cluster, err := s.get(q.Context(), "clusters", store.Int(ns["cluster_id"]))
		if err != nil {
			return nil, err
		}
		includeCMData := q.R.URL.Query().Get("include_configmap_data") != "false" && q.User.In("namespace", q.ID(), "secret.view")
		snapshot, err := s.collectClusterSnapshot(q.Context(), cluster, []string{store.String(ns["name"])}, func(string) bool { return includeCMData })
		if err != nil {
			return nil, err
		}
		snapshot["namespace_id"] = ns["id"]
		snapshot["environment_id"] = ns["environment_id"]
		q.AuditContext("namespace.snapshot", q.ID(), store.Row{
			"object_name": ns["name"],
			"cluster_id":  cluster["id"],
		})
		return snapshot, nil
	})
}

func (s *Server) collectClusterSnapshot(ctx context.Context, cluster store.Row, requestedNS []string, readConfig func(string) bool) (store.Row, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	clusterID := store.Int(cluster["id"])
	k, err := s.kubeForClusterCredential(ctx, store.String(cluster["server"]), store.String(cluster["credential_encrypted"]), false)
	if err != nil {
		return nil, runtimeReadError("集群连接", err)
	}

	warnings := []string{}
	clusterInfo := store.Row{
		"id":               clusterID,
		"name":             cluster["name"],
		"provider":         cluster["provider"],
		"access_mode":      cluster["access_mode"],
		"server":           cluster["server"],
		"tiers":            store.Strings(cluster["tiers"]),
		"cce_cluster_id":   cluster["cce_cluster_id"],
		"cce_cluster_name": cluster["cce_cluster_name"],
		"cce_endpoint":     cluster["cce_endpoint"],
		"cce_project_id":   cluster["cce_project_id"],
	}

	if ver, verErr := k.Do(ctx, "GET", "/version", nil); verErr == nil {
		clusterInfo["k8s_version"] = ver["gitVersion"]
	}
	if cluster["provider"] == clusterCCE {
		if _, cce, credErr := s.openClusterCredential(store.String(cluster["credential_encrypted"])); credErr == nil {
			if cce.Region != "" {
				clusterInfo["cce_region"] = cce.Region
			}
			if cloud, cErr := cce.cloud(); cErr == nil {
				defer cloud.CloseIdleConnections()
				if meta, fErr := cloud.FindCluster(ctx, cce.ClusterID); fErr == nil {
					clusterInfo["cce_phase"] = meta.Phase
					clusterInfo["cce_version"] = meta.Version
				}
			}
		}
	}

	targetNamespaces := []string{}
	if len(requestedNS) > 0 {
		seen := map[string]bool{}
		for _, n := range requestedNS {
			n = strings.TrimSpace(n)
			if n != "" && !seen[n] {
				seen[n] = true
				targetNamespaces = append(targetNamespaces, n)
			}
		}
	} else {
		nsList, nsErr := k.Do(ctx, "GET", "/api/v1/namespaces", nil)
		if nsErr != nil {
			return nil, runtimeReadError("命名空间列表", nsErr)
		}
		for _, raw := range store.Array(nsList["items"]) {
			name := store.String(store.Object(store.Object(raw)["metadata"])["name"])
			if name == "" || systemNamespaces[name] {
				continue
			}
			targetNamespaces = append(targetNamespaces, name)
		}
	}
	sort.Strings(targetNamespaces)
	if len(targetNamespaces) > 50 {
		warnings = append(warnings, fmt.Sprintf("集群包含 %d 个业务命名空间，本次快照仅采集前 50 个，可按命名空间筛选采集。", len(targetNamespaces)))
		targetNamespaces = targetNamespaces[:50]
	}

	// 读取平台已纳管服务，用于与集群实时对象对账。
	managedLookup := map[string]store.Row{}
	dbServices, _ := s.DB.Query(ctx, `SELECT s.id,s.name,s.app_id,s.project_id,n.name AS namespace_name,
		a.name AS app_name,a.data AS app_data,p.name AS project_name,r.spec_json,wt.kind AS target_kind,wt.name AS target_name,wt.ownership
		FROM services s
		JOIN namespaces n ON n.id=s.namespace_id AND n.deleted_at IS NULL
		JOIN apps a ON a.id=s.app_id AND a.deleted_at IS NULL
		JOIN projects p ON p.id=s.project_id AND p.deleted_at IS NULL
		LEFT JOIN service_revisions r ON r.id=s.current_revision_id
		LEFT JOIN workload_targets wt ON wt.service_id=s.id
		WHERE n.cluster_id=$1 AND s.deleted_at IS NULL`, clusterID)
	for _, row := range dbServices {
		nsName := store.String(row["namespace_name"])
		spec := store.Object(row["spec_json"])
		kind := store.String(row["target_kind"])
		wName := store.String(row["target_name"])
		if kind == "" {
			kind = delivery.WorkloadKind(spec)
		}
		if wName == "" {
			if spec["mode"] == "image_only" {
				wName = store.String(store.Object(spec["target"])["name"])
			} else {
				wName = store.String(row["name"]) + "-app"
			}
		}
		mode := store.String(spec["mode"])
		if mode == "" {
			mode = store.String(row["ownership"])
		}
		if mode == "" {
			mode = "managed"
		}
		managedLookup[nsName+"/"+kind+"/"+wName] = store.Row{
			"management_status": mode,
			"service_id":        row["id"],
			"service_name":      row["name"],
			"app_id":            row["app_id"],
			"app_name":          row["app_name"],
			"app_display_name":  appDisplayName(store.Object(row["app_data"])),
			"project_id":        row["project_id"],
			"project_name":      row["project_name"],
		}
	}

	// 聚合环境配置洞察（镜像组织、ELB/证书、共享 ConfigMap、根密钥 Secret、中间件端点）
	type regAgg struct {
		Host       string
		Org        string
		Repos      map[string]bool
		Namespaces map[string]bool
	}
	type elbAgg struct {
		ID         string
		Class      string
		Port       string
		Certs      map[string]bool
		Master     string
		Namespaces map[string]bool
	}
	registriesMap := map[string]*regAgg{}
	elbsMap := map[string]*elbAgg{}
	configPatterns := map[string]int{}
	secretPatterns := map[string][]string{}
	pullSecretSet := map[string]bool{}
	endpointsMap := map[string]map[string]bool{
		"database": {},
		"endpoint": {},
		"http_url": {},
	}
	summary := store.Row{
		"namespaces": len(targetNamespaces),
		"workloads":  0,
		"managed":    0,
		"image_only": 0,
		"unmanaged":  0,
		"services":   0,
		"ingresses":  0,
		"hpas":       0,
		"pvcs":       0,
		"configmaps": 0,
		"secrets":    0,
	}

	nsSnapshots := make([]store.Row, 0, len(targetNamespaces))
	for _, nsName := range targetNamespaces {
		nsEsc := url.PathEscape(nsName)
		type listSpec struct {
			key, path string
			items     []any
			err       error
		}
		lists := []listSpec{
			{key: "deployments", path: "/apis/apps/v1/namespaces/" + nsEsc + "/deployments"},
			{key: "daemonsets", path: "/apis/apps/v1/namespaces/" + nsEsc + "/daemonsets"},
			{key: "statefulsets", path: "/apis/apps/v1/namespaces/" + nsEsc + "/statefulsets"},
			{key: "services", path: "/api/v1/namespaces/" + nsEsc + "/services"},
			{key: "ingresses", path: "/apis/networking.k8s.io/v1/namespaces/" + nsEsc + "/ingresses"},
			{key: "hpas", path: "/apis/autoscaling/v2/namespaces/" + nsEsc + "/horizontalpodautoscalers"},
			{key: "pvcs", path: "/api/v1/namespaces/" + nsEsc + "/persistentvolumeclaims"},
			{key: "configmaps", path: "/api/v1/namespaces/" + nsEsc + "/configmaps"},
			{key: "secrets", path: "/api/v1/namespaces/" + nsEsc + "/secrets"},
		}
		var wg sync.WaitGroup
		for i := range lists {
			item := &lists[i]
			wg.Go(func() {
				res, e := k.Do(ctx, "GET", item.path, nil)
				item.err = e
				if e == nil {
					item.items = store.Array(res["items"])
				}
			})
		}
		wg.Wait()

		byKey := map[string][]any{}
		nsWarnings := []string{}
		for _, item := range lists {
			byKey[item.key] = item.items
			if item.err != nil && item.key != "hpas" {
				nsWarnings = append(nsWarnings, fmt.Sprintf("%s 读取失败：%s", item.key, runtimeReadError(item.key, item.err).Error()))
			}
		}

		workloads := []store.Row{}
		collectWorkload := func(kind string, rawItems []any) {
			for _, raw := range rawItems {
				o := store.Object(raw)
				meta := store.Object(o["metadata"])
				wName := store.String(meta["name"])
				spec := store.Object(o["spec"])
				status := store.Object(o["status"])
				pod := podSpec(o)
				containers := summarizeContainers(pod["containers"])
				pullSecrets := []string{}
				for _, ps := range store.Array(pod["imagePullSecrets"]) {
					if psName := store.String(store.Object(ps)["name"]); psName != "" {
						pullSecrets = append(pullSecrets, psName)
						pullSecretSet[psName] = true
					}
				}
				for _, c := range containers {
					host := store.String(c["registry_host"])
					org := store.String(c["organization"])
					repo := store.String(c["repository"])
					if host != "" && org != "" {
						rk := host + "/" + org
						if registriesMap[rk] == nil {
							registriesMap[rk] = &regAgg{Host: host, Org: org, Repos: map[string]bool{}, Namespaces: map[string]bool{}}
						}
						if repo != "" {
							registriesMap[rk].Repos[repo] = true
						}
						registriesMap[rk].Namespaces[nsName] = true
					}
				}
				refs := podReferences(pod)
				refList := make([]string, 0, len(refs))
				for rk := range refs {
					refList = append(refList, rk)
				}
				sort.Strings(refList)

				entry := store.Row{
					"kind":                 kind,
					"name":                 wName,
					"uid":                  meta["uid"],
					"replicas":             spec["replicas"],
					"readyReplicas":        status["readyReplicas"],
					"labels":               store.Object(meta["labels"]),
					"containers":           containers,
					"volumes":              summarizeVolumes(pod["volumes"]),
					"imagePullSecrets":     pullSecrets,
					"referenced_configs":   refList,
					"nodeSelector":         store.Object(pod["nodeSelector"]),
					"has_anti_affinity":    store.Object(store.Object(pod["affinity"])["podAntiAffinity"]) != nil && len(store.Object(store.Object(pod["affinity"])["podAntiAffinity"])) > 0,
					"has_topology_spread":  len(store.Array(pod["topologySpreadConstraints"])) > 0,
					"anti_affinity_mode":   antiAffinityMode(store.Object(store.Object(pod["affinity"])["podAntiAffinity"])),
					"topology_spread_mode": topologySpreadMode(store.Array(pod["topologySpreadConstraints"])),
					"management_status":    "unmanaged",
				}
				if matched := managedLookup[nsName+"/"+kind+"/"+wName]; matched != nil {
					for mk, mv := range matched {
						entry[mk] = mv
					}
				}
				switch entry["management_status"] {
				case "managed":
					summary["managed"] = store.Int(summary["managed"]) + 1
				case "image_only":
					summary["image_only"] = store.Int(summary["image_only"]) + 1
				default:
					summary["unmanaged"] = store.Int(summary["unmanaged"]) + 1
				}
				summary["workloads"] = store.Int(summary["workloads"]) + 1
				workloads = append(workloads, entry)
			}
		}
		collectWorkload("Deployment", byKey["deployments"])
		collectWorkload("DaemonSet", byKey["daemonsets"])
		collectWorkload("StatefulSet", byKey["statefulsets"])

		svcRows := make([]store.Row, 0, len(byKey["services"]))
		for _, raw := range byKey["services"] {
			svcRows = append(svcRows, summarizeService(store.Object(raw)))
		}
		ingRows := make([]store.Row, 0, len(byKey["ingresses"]))
		for _, raw := range byKey["ingresses"] {
			ing := summarizeIngress(store.Object(raw))
			ingRows = append(ingRows, ing)
			elb := store.Object(ing["elb"])
			if elbID := store.String(elb["kubernetes.io/elb.id"]); elbID != "" {
				if elbsMap[elbID] == nil {
					elbsMap[elbID] = &elbAgg{
						ID:         elbID,
						Class:      store.String(elb["kubernetes.io/elb.class"]),
						Port:       store.String(elb["kubernetes.io/elb.port"]),
						Master:     store.String(elb["kubernetes.io/elb.listener-master-ingress"]),
						Certs:      map[string]bool{},
						Namespaces: map[string]bool{},
					}
				}
				elbsMap[elbID].Namespaces[nsName] = true
				for _, cert := range strings.Split(store.String(elb["kubernetes.io/elb.tls-certificate-ids"]), ",") {
					if trimmed := strings.TrimSpace(cert); trimmed != "" {
						elbsMap[elbID].Certs[trimmed] = true
					}
				}
			}
		}
		hpaRows := make([]store.Row, 0, len(byKey["hpas"]))
		for _, raw := range byKey["hpas"] {
			hpaRows = append(hpaRows, summarizeHPA(store.Object(raw)))
		}
		pvcRows := make([]store.Row, 0, len(byKey["pvcs"]))
		for _, raw := range byKey["pvcs"] {
			o := store.Object(raw)
			meta := store.Object(o["metadata"])
			spec := store.Object(o["spec"])
			st := store.Object(o["status"])
			pvcRows = append(pvcRows, store.Row{
				"name":             meta["name"],
				"storageClassName": spec["storageClassName"],
				"accessModes":      store.Array(spec["accessModes"]),
				"phase":            st["phase"],
				"capacity":         store.Object(st["capacity"]),
			})
		}
		cmRows := make([]store.Row, 0, len(byKey["configmaps"]))
		for _, raw := range byKey["configmaps"] {
			o := store.Object(raw)
			meta := store.Object(o["metadata"])
			cmName := store.String(meta["name"])
			if cmName == "kube-root-ca.crt" {
				continue
			}
			cmSum := summarizeConfigMap(o, readConfig(nsName), 16*1024)
			cmRows = append(cmRows, cmSum)
			for _, k := range store.Strings(cmSum["keys"]) {
				if strings.HasSuffix(k, ".properties") || strings.HasSuffix(k, ".xml") || strings.HasSuffix(k, ".yaml") || strings.HasSuffix(k, ".yml") {
					configPatterns[k]++
				}
			}
			// 仅从非敏感文本抽取服务端点（域名/IP:端口/JDBC地址，不抽取凭据）
			for k, rawVal := range store.Object(o["data"]) {
				if isSensitiveConfigKey(k) {
					continue
				}
				txt := strings.ToValidUTF8(store.String(rawVal), "")
				for _, match := range jdbcURLPattern.FindAllString(txt, 10) {
					if len(endpointsMap["database"]) < 40 {
						endpointsMap["database"][match] = true
					}
				}
				for _, match := range hostPortPattern.FindAllString(txt, 10) {
					if len(endpointsMap["endpoint"]) < 60 {
						endpointsMap["endpoint"][match] = true
					}
				}
				for _, match := range httpsHostPattern.FindAllString(txt, 10) {
					if len(endpointsMap["http_url"]) < 60 {
						endpointsMap["http_url"][match] = true
					}
				}
			}
		}
		secRows := make([]store.Row, 0, len(byKey["secrets"]))
		for _, raw := range byKey["secrets"] {
			o := store.Object(raw)
			if o["type"] == "kubernetes.io/service-account-token" {
				continue
			}
			secSum := summarizeSecret(o)
			secRows = append(secRows, secSum)
			secName := store.String(secSum["name"])
			secKeys := store.Strings(secSum["keys"])
			if strings.Contains(secName, "cert") || strings.Contains(secName, "rootkey") || strings.HasSuffix(secName, "-secrets") || secName == "env-secret" {
				secretPatterns[nsName+"/"+secName] = secKeys
			}
		}

		summary["services"] = store.Int(summary["services"]) + int64(len(svcRows))
		summary["ingresses"] = store.Int(summary["ingresses"]) + int64(len(ingRows))
		summary["hpas"] = store.Int(summary["hpas"]) + int64(len(hpaRows))
		summary["pvcs"] = store.Int(summary["pvcs"]) + int64(len(pvcRows))
		summary["configmaps"] = store.Int(summary["configmaps"]) + int64(len(cmRows))
		summary["secrets"] = store.Int(summary["secrets"]) + int64(len(secRows))

		nsSnapshots = append(nsSnapshots, store.Row{
			"name":       nsName,
			"workloads":  workloads,
			"services":   svcRows,
			"ingresses":  ingRows,
			"hpas":       hpaRows,
			"pvcs":       pvcRows,
			"configmaps": cmRows,
			"secrets":    secRows,
			"warnings":   nsWarnings,
		})
	}

	sortedKeys := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}

	discoveredRegistries := []store.Row{}
	for _, r := range registriesMap {
		discoveredRegistries = append(discoveredRegistries, store.Row{
			"registry_host": r.Host,
			"organization":  r.Org,
			"repositories":  sortedKeys(r.Repos),
			"namespaces":    sortedKeys(r.Namespaces),
		})
	}
	sort.Slice(discoveredRegistries, func(i, j int) bool {
		return store.String(discoveredRegistries[i]["registry_host"])+"/"+store.String(discoveredRegistries[i]["organization"]) <
			store.String(discoveredRegistries[j]["registry_host"])+"/"+store.String(discoveredRegistries[j]["organization"])
	})

	discoveredELBs := []store.Row{}
	for _, e := range elbsMap {
		discoveredELBs = append(discoveredELBs, store.Row{
			"elb_id":                  e.ID,
			"elb_class":               e.Class,
			"elb_port":                e.Port,
			"listener_master_ingress": e.Master,
			"tls_certificate_ids":     sortedKeys(e.Certs),
			"namespaces":              sortedKeys(e.Namespaces),
		})
	}
	sort.Slice(discoveredELBs, func(i, j int) bool {
		return store.String(discoveredELBs[i]["elb_id"]) < store.String(discoveredELBs[j]["elb_id"])
	})

	discoveredConfigFiles := []store.Row{}
	for fname, cnt := range configPatterns {
		discoveredConfigFiles = append(discoveredConfigFiles, store.Row{"filename": fname, "count": cnt})
	}
	sort.Slice(discoveredConfigFiles, func(i, j int) bool {
		return store.String(discoveredConfigFiles[i]["filename"]) < store.String(discoveredConfigFiles[j]["filename"])
	})

	discoveredSecrets := []store.Row{}
	for secPath, keys := range secretPatterns {
		discoveredSecrets = append(discoveredSecrets, store.Row{"secret": secPath, "keys": keys})
	}
	sort.Slice(discoveredSecrets, func(i, j int) bool {
		return store.String(discoveredSecrets[i]["secret"]) < store.String(discoveredSecrets[j]["secret"])
	})

	pullSecretList := sortedKeys(pullSecretSet)
	slices.Sort(pullSecretList)

	return store.Row{
		"format":       "swr-cce-snapshot-v1",
		"collected_at": time.Now().UTC().Format(time.RFC3339),
		"sanitized":    true,
		"cluster":      clusterInfo,
		"summary":      summary,
		"insights": store.Row{
			"discovered_registries":   discoveredRegistries,
			"discovered_elbs":         discoveredELBs,
			"discovered_config_files": discoveredConfigFiles,
			"discovered_secrets":      discoveredSecrets,
			"image_pull_secrets":      pullSecretList,
			"discovered_endpoints": store.Row{
				"database": sortedKeys(endpointsMap["database"]),
				"endpoint": sortedKeys(endpointsMap["endpoint"]),
				"http_url": sortedKeys(endpointsMap["http_url"]),
			},
		},
		"namespaces": nsSnapshots,
		"warnings":   warnings,
	}, nil
}

// antiAffinityMode reports whether pod anti-affinity is a hard (required) or soft (preferred) rule.
func antiAffinityMode(anti store.Row) string {
	switch {
	case len(store.Array(anti["requiredDuringSchedulingIgnoredDuringExecution"])) > 0:
		return "required"
	case len(store.Array(anti["preferredDuringSchedulingIgnoredDuringExecution"])) > 0:
		return "preferred"
	}
	return ""
}

// topologySpreadMode reports whether any spread constraint blocks scheduling (required) or only prefers (preferred).
func topologySpreadMode(constraints []any) string {
	mode := ""
	for _, raw := range constraints {
		if store.Object(raw)["whenUnsatisfiable"] == "DoNotSchedule" {
			return "required"
		}
		mode = "preferred"
	}
	return mode
}
