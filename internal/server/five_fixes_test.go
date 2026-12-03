package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestTierOrganizationsAndProjectRegistryOrgsAndCrossTierRelease(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()

	// 创建开发与测试两套仓库
	status, devReg, _ := call(t, s, "POST", "/api/registries", store.Row{
		"name": "开发仓库", "server": "swr-dev.example.com", "tiers": []string{"dev"},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create dev registry failed: %d %v", status, devReg)
	}
	status, testReg, _ := call(t, s, "POST", "/api/registries", store.Row{
		"name": "测试仓库", "server": "swr-test.example.com", "tiers": []string{"test"},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create test registry failed: %d %v", status, testReg)
	}

	// 创建项目并通过专用接口 PUT /api/projects/{id}/registry-orgs 配置仓库组织授权
	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "核智枢", "slug": "sip-demo"}, cookie, true)
	if status != 200 {
		t.Fatalf("create project failed: %d %v", status, proj)
	}
	pid := strconv.FormatInt(store.Int(proj["id"]), 10)
	status, orgResp, _ := call(t, s, "PUT", "/api/projects/"+pid+"/registry-orgs", store.Row{
		"registry_orgs": []store.Row{
			{"registry_id": devReg["id"], "namespace": "metaerp-beta15", "base_prefixes": []string{}},
			{"registry_id": testReg["id"], "namespace": "metaerp_sdk", "base_prefixes": []string{}},
		},
	}, cookie, true)
	if status != 200 || len(store.Array(orgResp["registry_orgs"])) != 2 {
		t.Fatalf("PUT /api/projects/{id}/registry-orgs failed: %d %v", status, orgResp)
	}

	// 创建应用并设置默认组织与分环境级别镜像组织
	status, app, _ := call(t, s, "POST", "/api/apps", store.Row{
		"project_id":   proj["id"],
		"name":         "sip-ioa",
		"repository":   "cnnc-coding-sip-ioa",
		"organization": "metaerp-beta15",
		"tier_organizations": store.Row{
			"dev":  "metaerp-beta15",
			"test": "metaerp_sdk",
			"prod": "cnnc-erp-pro",
		},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create app with tier_organizations failed: %d %v", status, app)
	}
	tierOrgs := store.Object(app["tier_organizations"])
	if app["organization"] != "metaerp-beta15" || tierOrgs["dev"] != "metaerp-beta15" || tierOrgs["test"] != "metaerp_sdk" || tierOrgs["prod"] != "cnnc-erp-pro" {
		t.Fatalf("unexpected app orgs: %v", app)
	}

	// 非法分环境级别组织应被拒绝
	status, _, _ = call(t, s, "PUT", "/api/apps/"+strconv.FormatInt(store.Int(app["id"]), 10), store.Row{
		"name": "sip-ioa", "project_id": proj["id"], "repository": "cnnc-coding-sip-ioa",
		"tier_organizations": store.Row{"test": "INVALID ORG!"},
	}, cookie, true)
	if status != 400 {
		t.Fatalf("invalid tier organization must return 400, got %d", status)
	}

	// 配置测试环境（不填 target_organization），验证 erpPushOptions 与跨级别 releaseImage 自动解析 test -> metaerp_sdk
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer kube.Close()
	kubeYAML := "apiVersion: v1\nkind: Config\ncurrent-context: ctx\nclusters:\n- name: c\n  cluster:\n    server: " + kube.URL + "\n    insecure-skip-tls-verify: true\nusers:\n- name: u\n  user:\n    token: fixture-token\ncontexts:\n- name: ctx\n  context:\n    cluster: c\n    user: u\n"
	status, cluster, _ := call(t, s, "POST", "/api/clusters", store.Row{"name": "test-cce", "kubeconfig": kubeYAML, "tiers": []string{"dev", "test"}}, cookie, true)
	if status != 200 {
		t.Fatalf("create cluster failed: %d %v", status, cluster)
	}
	status, devEnv, _ := call(t, s, "POST", "/api/environments", store.Row{
		"name": "SIT15", "code": "sit15", "tier": "dev",
		"selections": store.Row{"cluster": cluster["id"], "swr": devReg["id"]},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create dev env failed: %d %v", status, devEnv)
	}
	status, testEnv, _ := call(t, s, "POST", "/api/environments", store.Row{
		"name": "UAT15", "code": "uat15", "tier": "test",
		"selections": store.Row{"cluster": cluster["id"], "swr": testReg["id"]},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create test env failed: %d %v", status, testEnv)
	}
	status, testNS, _ := call(t, s, "POST", "/api/namespaces", store.Row{
		"cluster_id": cluster["id"], "environment_id": testEnv["id"], "name": "uat-ns", "tier": "test",
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create test ns failed: %d %v", status, testNS)
	}
	status, _, _ = call(t, s, "POST", "/api/projects/"+pid+"/namespaces", store.Row{"namespace_id": testNS["id"]}, cookie, true)
	if status != 200 {
		t.Fatalf("assign ns failed: %d", status)
	}

	// build-targets 在 SIT15 默认选 metaerp-beta15，在 UAT15 默认选 metaerp_sdk
	appRow, _ := s.get(ctx, "apps", store.Int(app["id"]))
	devEnvRow, _ := s.get(ctx, "environments", store.Int(devEnv["id"]))
	testEnvRow, _ := s.get(ctx, "environments", store.Int(testEnv["id"]))
	devOpts, err := s.erpPushOptions(ctx, s.DB.SQL, appRow, devEnvRow)
	if err != nil || len(devOpts) != 1 || devOpts[0]["organization"] != "metaerp-beta15" || !store.Bool(devOpts[0]["default"]) {
		t.Fatalf("dev erpPushOptions mismatch: %v %v", devOpts, err)
	}
	testOpts, err := s.erpPushOptions(ctx, s.DB.SQL, appRow, testEnvRow)
	if err != nil || len(testOpts) != 1 || testOpts[0]["organization"] != "metaerp_sdk" || !store.Bool(testOpts[0]["default"]) {
		t.Fatalf("test erpPushOptions mismatch: %v %v", testOpts, err)
	}

	// 模拟从 SIT15 (metaerp-beta15) 构建出的 Job 发布到 UAT15 (test 级别 -> 自动映射为 metaerp_sdk)
	nsRow, _ := s.get(ctx, "namespaces", store.Int(testNS["id"]))
	digest := "sha256:" + strings.Repeat("b", 64)
	devJob := store.Row{
		"id": 1, "registry_id": devReg["id"], "registry_version": 1,
		"image":  "swr-dev.example.com/metaerp-beta15/cnnc-coding-sip-ioa:1.0.8",
		"digest": digest,
	}
	svc := store.Row{"project_id": proj["id"], "app_id": app["id"], "spec": store.Row{"mode": "managed"}}
	resolved, err := s.releaseImage(ctx, svc, nsRow, devJob, "")
	if err != nil {
		t.Fatalf("cross-tier releaseImage should succeed via tier_organizations.test: %v", err)
	}
	wantImg := "swr-test.example.com/metaerp_sdk/cnnc-coding-sip-ioa@" + digest
	if resolved["image"] != wantImg {
		t.Fatalf("resolved release image = %v, want %v", resolved["image"], wantImg)
	}
}

func TestCrossEnvironmentConfigCopy(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)

	status, srcEnv, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "SIT来源", "code": "sit-src", "tier": "dev"}, cookie, true)
	if status != 200 {
		t.Fatalf("create src env failed: %d %v", status, srcEnv)
	}
	status, dstEnv, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "UAT目标", "code": "uat-dst", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatalf("create dst env failed: %d %v", status, dstEnv)
	}
	srcID := strconv.FormatInt(store.Int(srcEnv["id"]), 10)
	dstID := strconv.FormatInt(store.Int(dstEnv["id"]), 10)

	// 来源环境创建普通全局配置、锁定控制配置与敏感配置
	status, _, _ = call(t, s, "POST", "/api/environments/"+srcID+"/system-config", store.Row{
		"key": "APP_COMMON_URL", "kind": "env", "value": "https://sit.example.com", "enabled": true, "locked": false,
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create src global field failed: %d", status)
	}
	status, _, _ = call(t, s, "POST", "/api/environments/"+srcID+"/system-config", store.Row{
		"key": "ENV_LOCKED_SWITCH", "kind": "env", "value": "strict", "enabled": true, "locked": true,
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create src control field failed: %d", status)
	}
	status, _, _ = call(t, s, "POST", "/api/environments/"+srcID+"/system-config", store.Row{
		"key": "DB_ROOT_PASSWORD", "kind": "secret_env", "value": "super-secret-value-99", "enabled": true, "locked": false,
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create src secret field failed: %d", status)
	}

	// 配置不再有锁定（2026-12-03）：旧客户端提交的锁定标记被忽略，按全局配置保存。
	status, global, _ := call(t, s, "GET", "/api/environments/"+srcID+"/system-config?view=global&key=ENV_LOCKED_SWITCH", nil, cookie, false)
	if items := store.Array(global["items"]); status != 200 || len(items) != 1 || store.Bool(store.Object(items[0])["locked"]) {
		t.Fatalf("the locked flag must be ignored: %d %v", status, global)
	}

	// 1. 预览并复制全局配置
	status, prev, _ := call(t, s, "POST", "/api/environments/"+dstID+"/config-copy/preview", store.Row{
		"source_environment_id": srcEnv["id"], "view": "global", "mode": "missing_only",
	}, cookie, true)
	if status != 200 {
		t.Fatalf("config-copy preview failed: %d %v", status, prev)
	}
	if store.Int(store.Object(prev["counts"])["create"]) < 2 {
		t.Fatalf("expected at least 2 created items in preview, got %v", prev)
	}
	status, applied, _ := call(t, s, "POST", "/api/environments/"+dstID+"/config-copy", store.Row{
		"source_environment_id": srcEnv["id"], "view": "global", "mode": "missing_only",
		"keys":          []string{"APP_COMMON_URL", "ENV_LOCKED_SWITCH"},
		"preview_token": prev["preview_token"],
	}, cookie, true)
	if status != 200 || store.Int(applied["applied"]) != 2 {
		t.Fatalf("config-copy apply failed: %d %v", status, applied)
	}
	status, dstCopied, _ := call(t, s, "GET", "/api/environments/"+dstID+"/system-config?view=global&key=ENV_LOCKED_SWITCH", nil, cookie, false)
	if items := store.Array(dstCopied["items"]); status != 200 || len(items) != 1 || store.Bool(store.Object(items[0])["locked"]) {
		t.Fatalf("copied item missing on target env or still locked: %d %v", status, dstCopied)
	}

	// 2. 敏感配置跨环境复制：预览绝不泄露明文，复制后在目标环境可解密
	status, secPrev, _ := call(t, s, "POST", "/api/environments/"+dstID+"/config-copy/preview", store.Row{
		"source_environment_id": srcEnv["id"], "view": "sensitive", "mode": "missing_only",
	}, cookie, true)
	if status != 200 {
		t.Fatalf("sensitive config-copy preview failed: %d %v", status, secPrev)
	}
	rawSecPrev, _ := json.Marshal(secPrev)
	if strings.Contains(string(rawSecPrev), "super-secret-value-99") {
		t.Fatalf("sensitive copy preview leaked plaintext secret!")
	}
	status, secApplied, _ := call(t, s, "POST", "/api/environments/"+dstID+"/config-copy", store.Row{
		"source_environment_id": srcEnv["id"], "view": "sensitive", "mode": "missing_only",
		"keys":          []string{"DB_ROOT_PASSWORD"},
		"preview_token": secPrev["preview_token"],
	}, cookie, true)
	if status != 200 || store.Int(secApplied["applied"]) != 1 {
		t.Fatalf("sensitive config-copy apply failed: %d %v", status, secApplied)
	}
	status, dstSecList, _ := call(t, s, "GET", "/api/environments/"+dstID+"/system-config?view=sensitive&key=DB_ROOT_PASSWORD", nil, cookie, false)
	if status != 200 || len(store.Array(dstSecList["items"])) != 1 {
		t.Fatalf("copied secret missing on target env: %d %v", status, dstSecList)
	}
	secFieldID := strconv.FormatInt(store.Int(store.Object(store.Array(dstSecList["items"])[0])["id"]), 10)
	status, revealed, _ := call(t, s, "POST", "/api/environments/"+dstID+"/system-config/"+secFieldID+"/reveal", store.Row{}, cookie, true)
	if status != 200 || revealed["value"] != "super-secret-value-99" {
		t.Fatalf("copied secret failed to decrypt on target env: %d %v", status, revealed)
	}
}

func TestServiceLiveConfigAndClusterSnapshotRedaction(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)

	const regHost = "swr.ndc302-region-1.huaweicloud.cnnc.cn"
	const liveImage = regHost + "/cnnc-erp-pro/cnnc-sip-perm-pro:1.0.0"

	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			_, _ = w.Write([]byte(`{"gitVersion":"v1.28.10-r0"}`))
		case "/api/v1/namespaces":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"cnnc-sip"}},{"metadata":{"name":"kube-system"}}]}`))
		case "/apis/apps/v1/namespaces/cnnc-sip/deployments":
			_, _ = w.Write([]byte(`{"items":[
				{"kind":"Deployment","metadata":{"name":"cnnc-sip-perm-pro-app","namespace":"cnnc-sip","uid":"uid-perm-1","labels":{"app":"sip-perm"}},
				 "spec":{"replicas":2,"selector":{"matchLabels":{"app":"sip-perm"}},
				  "template":{"metadata":{"labels":{"app":"sip-perm"}},
				   "spec":{
				    "imagePullSecrets":[{"name":"default-secret"}],
				    "containers":[{
				      "name":"cnnc-sip-perm-pro-app",
				      "image":"` + liveImage + `",
				      "ports":[{"name":"http","containerPort":8003},{"name":"https","containerPort":8443}],
				      "resources":{"requests":{"cpu":"1","memory":"2Gi"},"limits":{"cpu":"2","memory":"4Gi"}},
				      "env":[
				        {"name":"ADS_GRAY","value":"false"},
				        {"name":"HARDCODED_PASSWORD","value":"plain-pass-should-be-redacted"},
				        {"name":"POD_IP","valueFrom":{"fieldRef":{"fieldPath":"status.podIP"}}}
				      ],
				      "envFrom":[{"configMapRef":{"name":"sip-perm-configmap"}},{"secretRef":{"name":"sip-perm-secrets"}}],
				      "volumeMounts":[{"name":"rootkeys","mountPath":"/opt/security/rootkeys"},{"name":"prod-cfg","mountPath":"/app/config/application-global.properties","subPath":"application-global.properties"}]
				    }],
				    "volumes":[
				      {"name":"rootkeys","secret":{"secretName":"certificate-secret"}},
				      {"name":"prod-cfg","configMap":{"name":"sip-perm-production-deploy-config"}}
				    ]
				   }
				  }
				 },
				 "status":{"readyReplicas":2,"availableReplicas":2}
				},
				{"kind":"Deployment","metadata":{"name":"unmanaged-worker","namespace":"cnnc-sip","uid":"uid-other-1"},
				 "spec":{"replicas":1,"template":{"metadata":{"labels":{"app":"other"}},"spec":{"containers":[{"name":"worker","image":"` + regHost + `/metaerp_sdk/other-svc:2.0"}]}}},
				 "status":{"readyReplicas":1}
				}
			]}`))
		case "/apis/apps/v1/namespaces/cnnc-sip/deployments/cnnc-sip-perm-pro-app":
			_, _ = w.Write([]byte(`{"kind":"Deployment","metadata":{"name":"cnnc-sip-perm-pro-app","namespace":"cnnc-sip","uid":"uid-perm-1","labels":{"app":"sip-perm"}},
			 "spec":{"replicas":2,"selector":{"matchLabels":{"app":"sip-perm"}},
			  "template":{"metadata":{"labels":{"app":"sip-perm"}},
			   "spec":{
			    "imagePullSecrets":[{"name":"default-secret"}],
			    "containers":[{
			      "name":"cnnc-sip-perm-pro-app",
			      "image":"` + liveImage + `",
			      "ports":[{"name":"http","containerPort":8003},{"name":"https","containerPort":8443}],
			      "resources":{"requests":{"cpu":"1","memory":"2Gi"},"limits":{"cpu":"2","memory":"4Gi"}},
			      "env":[
			        {"name":"ADS_GRAY","value":"false"},
			        {"name":"HARDCODED_PASSWORD","value":"plain-pass-should-be-redacted"},
			        {"name":"POD_IP","valueFrom":{"fieldRef":{"fieldPath":"status.podIP"}}}
			      ],
			      "envFrom":[{"configMapRef":{"name":"sip-perm-configmap"}},{"secretRef":{"name":"sip-perm-secrets"}}],
			      "volumeMounts":[{"name":"rootkeys","mountPath":"/opt/security/rootkeys"},{"name":"prod-cfg","mountPath":"/app/config/application-global.properties","subPath":"application-global.properties"}]
			    }],
			    "volumes":[
			      {"name":"rootkeys","secret":{"secretName":"certificate-secret"}},
			      {"name":"prod-cfg","configMap":{"name":"sip-perm-production-deploy-config"}}
			    ]
			   }
			  }
			 },
			 "status":{"readyReplicas":2,"availableReplicas":2}
			}`))
		case "/apis/apps/v1/namespaces/cnnc-sip/daemonsets", "/apis/apps/v1/namespaces/cnnc-sip/statefulsets", "/api/v1/namespaces/cnnc-sip/persistentvolumeclaims":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "/api/v1/namespaces/cnnc-sip/configmaps/sip-perm-configmap":
			_, _ = w.Write([]byte(`{"kind":"ConfigMap","metadata":{"name":"sip-perm-configmap","namespace":"cnnc-sip"},"data":{"docker_env":"prod","his_app_id":"SIP"}}`))
		case "/api/v1/namespaces/cnnc-sip/configmaps/sip-perm-production-deploy-config":
			_, _ = w.Write([]byte(`{"kind":"ConfigMap","metadata":{"name":"sip-perm-production-deploy-config","namespace":"cnnc-sip"},"data":{"application-global.properties":"spring.datasource.url=jdbc:postgresql://10.20.30.40:8000/erp_db\nspring.datasource.password=raw-db-pass-must-redact\nredis.host=10.20.30.41:6379\nsecret.ref=${j2c.redis.password}"}}`))
		case "/api/v1/namespaces/cnnc-sip/configmaps":
			_, _ = w.Write([]byte(`{"items":[
				{"kind":"ConfigMap","metadata":{"name":"sip-perm-configmap","namespace":"cnnc-sip"},"data":{"docker_env":"prod","his_app_id":"SIP"}},
				{"kind":"ConfigMap","metadata":{"name":"sip-perm-production-deploy-config","namespace":"cnnc-sip"},"data":{"application-global.properties":"spring.datasource.url=jdbc:postgresql://10.20.30.40:8000/erp_db\nspring.datasource.password=raw-db-pass-must-redact\nredis.host=10.20.30.41:6379"}}
			]}`))
		case "/api/v1/namespaces/cnnc-sip/secrets/sip-perm-secrets":
			_, _ = w.Write([]byte(`{"kind":"Secret","type":"Opaque","metadata":{"name":"sip-perm-secrets","namespace":"cnnc-sip"},"data":{"j2c.iam.sk":"U0VDUkVUX1ZBTFVFXzEyMw==","redis-password":"UkVESVNfU0VDUkVUXzk5OQ=="}}`))
		case "/api/v1/namespaces/cnnc-sip/secrets/certificate-secret":
			_, _ = w.Write([]byte(`{"kind":"Secret","type":"Opaque","metadata":{"name":"certificate-secret","namespace":"cnnc-sip"},"data":{"te.pfx":"QkFTRTY0X0NFUlQ=","gauss-ca.pem":"UEVNX0NB"}}`))
		case "/api/v1/namespaces/cnnc-sip/secrets/default-secret":
			_, _ = w.Write([]byte(`{"kind":"Secret","type":"kubernetes.io/dockerconfigjson","metadata":{"name":"default-secret","namespace":"cnnc-sip"},"data":{".dockerconfigjson":"RE9DS0VSX0FVVEg="}}`))
		case "/api/v1/namespaces/cnnc-sip/secrets":
			_, _ = w.Write([]byte(`{"items":[
				{"kind":"Secret","type":"Opaque","metadata":{"name":"sip-perm-secrets","namespace":"cnnc-sip"},"data":{"j2c.iam.sk":"U0VDUkVUX1ZBTFVFXzEyMw==","redis-password":"UkVESVNfU0VDUkVUXzk5OQ=="}},
				{"kind":"Secret","type":"Opaque","metadata":{"name":"certificate-secret","namespace":"cnnc-sip"},"data":{"te.pfx":"QkFTRTY0X0NFUlQ=","gauss-ca.pem":"UEVNX0NB"}}
			]}`))
		case "/api/v1/namespaces/cnnc-sip/services":
			_, _ = w.Write([]byte(`{"items":[{"kind":"Service","metadata":{"name":"sip-perm-svc","namespace":"cnnc-sip"},"spec":{"type":"NodePort","clusterIP":"10.96.1.10","selector":{"app":"sip-perm"},"ports":[{"name":"https","port":8443,"targetPort":8443,"nodePort":30443}]}}]}`))
		case "/apis/networking.k8s.io/v1/namespaces/cnnc-sip/ingresses":
			_, _ = w.Write([]byte(`{"items":[{"kind":"Ingress","metadata":{"name":"sip-perm-ing","namespace":"cnnc-sip","annotations":{"kubernetes.io/elb.class":"performance","kubernetes.io/elb.id":"elb-prod-123","kubernetes.io/elb.port":"443","kubernetes.io/elb.tls-certificate-ids":"cert-tls-999"}},"spec":{"ingressClassName":"cce","rules":[{"host":"sip.cnnc.cn","http":{"paths":[{"path":"/perm","pathType":"Prefix","backend":{"service":{"name":"sip-perm-svc","port":{"number":8443}}}}]}}]}}]}`))
		case "/apis/autoscaling/v2/namespaces/cnnc-sip/horizontalpodautoscalers":
			_, _ = w.Write([]byte(`{"items":[{"kind":"HorizontalPodAutoscaler","metadata":{"name":"sip-perm-hpa","namespace":"cnnc-sip"},"spec":{"scaleTargetRef":{"kind":"Deployment","name":"cnnc-sip-perm-pro-app"},"minReplicas":2,"maxReplicas":6},"status":{"currentReplicas":2}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer kube.Close()

	kubeYAML := "apiVersion: v1\nkind: Config\ncurrent-context: ctx\nclusters:\n- name: c\n  cluster:\n    server: " + kube.URL + "\n    insecure-skip-tls-verify: true\nusers:\n- name: u\n  user:\n    token: fixture-token\ncontexts:\n- name: ctx\n  context:\n    cluster: c\n    user: u\n"
	status, cluster, _ := call(t, s, "POST", "/api/clusters", store.Row{"name": "prod-cce", "kubeconfig": kubeYAML, "tiers": []string{"prod"}}, cookie, true)
	if status != 200 {
		t.Fatalf("create cluster failed: %d %v", status, cluster)
	}
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "生产环境", "code": "prod-1", "tier": "prod"}, cookie, true)
	if status != 200 {
		t.Fatalf("create env failed: %d %v", status, env)
	}
	status, ns, _ := call(t, s, "POST", "/api/namespaces", store.Row{"cluster_id": cluster["id"], "environment_id": env["id"], "name": "cnnc-sip", "tier": "prod"}, cookie, true)
	if status != 200 {
		t.Fatalf("create ns failed: %d %v", status, ns)
	}
	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "中核集成", "slug": "cnnc-sip"}, cookie, true)
	if status != 200 {
		t.Fatalf("create proj failed: %d %v", status, proj)
	}
	pid := strconv.FormatInt(store.Int(proj["id"]), 10)
	status, _, _ = call(t, s, "POST", "/api/projects/"+pid+"/namespaces", store.Row{"namespace_id": ns["id"]}, cookie, true)
	if status != 200 {
		t.Fatalf("assign ns failed: %d", status)
	}
	status, app, _ := call(t, s, "POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "sip-perm", "repository": "cnnc-sip-perm-pro"}, cookie, true)
	if status != 200 {
		t.Fatalf("create app failed: %d %v", status, app)
	}
	nsID := strconv.FormatInt(store.Int(ns["id"]), 10)
	status, analyzed, _ := call(t, s, "POST", "/api/namespaces/"+nsID+"/imports/analyze", store.Row{"source": "cluster"}, cookie, true)
	if status != 200 {
		t.Fatalf("import analyze failed: %d %v", status, analyzed)
	}
	status, applied, _ := call(t, s, "POST", "/api/namespaces/"+nsID+"/imports/apply", store.Row{
		"source": "cluster", "source_hash": analyzed["source_hash"],
		"selections": []store.Row{{"kind": "Deployment", "name": "cnnc-sip-perm-pro-app", "container": "cnnc-sip-perm-pro-app", "app_id": app["id"]}},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("import apply failed: %d %v", status, applied)
	}
	serviceID := strconv.FormatInt(store.Int(store.Object(store.Array(applied["items"])[0])["service_id"]), 10)

	// 纳管只给出生产级别镜像位置建议，不自动改写应用（问题清单 P0-3）。
	status, refreshedApp, _ := call(t, s, "GET", "/api/apps/"+strconv.FormatInt(store.Int(app["id"]), 10), nil, cookie, false)
	if status != 200 || refreshedApp["tier_organizations"] != nil {
		t.Fatalf("import must not write tier_organizations, got %v", refreshedApp)
	}
	suggested := false
	for _, raw := range store.Array(store.Object(store.Array(applied["items"])[0])["suggestions"]) {
		item := store.Object(raw)
		suggested = suggested || item["type"] == "app_tier_target" && item["tier"] == "prod" && item["organization"] == "cnnc-erp-pro"
	}
	if !suggested {
		t.Fatalf("import should suggest tier target prod=cnnc-erp-pro, got %v", applied)
	}

	// 1. 验证 GET /api/services/{id}/live-config
	status, liveCfg, _ := call(t, s, "GET", "/api/services/"+serviceID+"/live-config", nil, cookie, false)
	if status != 200 {
		t.Fatalf("live-config failed: %d %v", status, liveCfg)
	}
	rawLive, _ := json.Marshal(liveCfg)
	liveText := string(rawLive)
	for _, secretVal := range []string{"U0VDUkVUX1ZBTFVFXzEyMw==", "UkVESVNfU0VDUkVUXzk5OQ==", "QkFTRTY0X0NFUlQ=", "RE9DS0VSX0FVVEg=", "plain-pass-should-be-redacted", "raw-db-pass-must-redact"} {
		if strings.Contains(liveText, secretVal) {
			t.Fatalf("live-config leaked sensitive value %q!", secretVal)
		}
	}
	if !strings.Contains(liveText, "${j2c.redis.password}") {
		t.Fatalf("live-config should preserve placeholder ${j2c.redis.password}, got %s", liveText)
	}
	if len(store.Array(liveCfg["config_maps"])) != 2 || len(store.Array(liveCfg["secrets"])) != 3 ||
		len(store.Array(liveCfg["services"])) != 1 || len(store.Array(liveCfg["ingresses"])) != 1 || len(store.Array(liveCfg["hpas"])) != 1 {
		t.Fatalf("live-config missing objects: cm=%d sec=%d svc=%d ing=%d hpa=%d",
			len(store.Array(liveCfg["config_maps"])), len(store.Array(liveCfg["secrets"])),
			len(store.Array(liveCfg["services"])), len(store.Array(liveCfg["ingresses"])), len(store.Array(liveCfg["hpas"])))
	}
	ing0 := store.Object(store.Array(liveCfg["ingresses"])[0])
	if store.Object(ing0["elb"])["kubernetes.io/elb.id"] != "elb-prod-123" {
		t.Fatalf("live-config missing ELB annotations: %v", ing0)
	}

	// 2. 验证 POST /api/clusters/{id}/snapshot 与 GET /api/namespaces/{id}/snapshot
	clusterID := strconv.FormatInt(store.Int(cluster["id"]), 10)
	status, snap, _ := call(t, s, "POST", "/api/clusters/"+clusterID+"/snapshot", store.Row{"include_configmap_data": true}, cookie, true)
	if status != 200 {
		t.Fatalf("cluster snapshot failed: %d %v", status, snap)
	}
	rawSnap, _ := json.Marshal(snap)
	snapText := string(rawSnap)
	for _, secretVal := range []string{"U0VDUkVUX1ZBTFVFXzEyMw==", "UkVESVNfU0VDUkVUXzk5OQ==", "QkFTRTY0X0NFUlQ=", "plain-pass-should-be-redacted", "raw-db-pass-must-redact"} {
		if strings.Contains(snapText, secretVal) {
			t.Fatalf("cluster snapshot leaked sensitive value %q!", secretVal)
		}
	}
	sum := store.Object(snap["summary"])
	if store.Int(sum["namespaces"]) != 1 || store.Int(sum["workloads"]) != 2 || store.Int(sum["image_only"]) != 1 || store.Int(sum["unmanaged"]) != 1 {
		b, _ := json.Marshal(sum)
		t.Fatalf("snapshot summary mismatch: %s", string(b))
	}
	insights := store.Object(snap["insights"])
	if len(store.Array(insights["discovered_registries"])) != 2 || len(store.Array(insights["discovered_elbs"])) != 1 {
		t.Fatalf("snapshot insights missing registries or ELBs: %v", insights)
	}
	endpoints := store.Object(insights["discovered_endpoints"])
	if len(store.Array(endpoints["database"])) != 1 || len(store.Array(endpoints["endpoint"])) < 1 {
		t.Fatalf("snapshot insights missing discovered endpoints: %v", endpoints)
	}

	status, nsSnap, _ := call(t, s, "GET", "/api/namespaces/"+nsID+"/snapshot", nil, cookie, false)
	if status != 200 || nsSnap["format"] != "swr-cce-snapshot-v1" || store.Int(nsSnap["namespace_id"]) != store.Int(ns["id"]) {
		t.Fatalf("namespace snapshot failed: %d %v", status, nsSnap)
	}
}
