package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func (s *Server) testCCE(q *Request, row store.Row) (any, error) {
	var namespace string
	if q.R.Body != nil && q.R.ContentLength != 0 {
		m, err := q.Body()
		if err != nil {
			return nil, err
		}
		namespace = strings.TrimSpace(store.String(m["namespace"]))
		if namespace != "" && !namespaceName.MatchString(namespace) {
			return nil, invalid("请填写有效的 Kubernetes 命名空间")
		}
	}
	ctx, cancel := context.WithTimeout(q.Context(), 17*time.Second)
	defer cancel()
	key, server := store.String(row["credential_encrypted"]), store.String(row["server"])
	_, config, loadErr := s.openClusterCredential(key)
	checks := []contracts.ClusterCheck{
		{Stage: "cloud", Status: "failed", Message: "CCE 连接配置无法读取"},
		{Stage: "kubernetes", Status: "failed", Message: "CCE 连接配置无法读取"},
		{Stage: "namespace", Status: "skipped", Message: "选择命名空间后可预检基础发布权限"},
		{Stage: "dry_run", Status: "skipped", Message: "请在服务的清单预览中运行服务端 Dry-run，验证当前清单的对象、字段和准入规则"},
	}
	negotiatedAuth := store.String(row["cce_negotiated_auth"])
	if loadErr == nil {
		type cloudCheckRes struct {
			auth string
			err  error
		}
		cloudRes := make(chan cloudCheckRes, 1)
		go func() {
			auth, err := checkCCECloud(ctx, config, server)
			cloudRes <- cloudCheckRes{auth: auth, err: err}
		}()
		kube, err := s.kubeForCCE(ctx, server, key, config)
		if err == nil {
			checks[1] = checkCCEKubernetes(ctx, kube, config.Mode == cceGateway)
			if namespace != "" {
				var reached bool
				checks[2], reached = checkCCEReleaseAccess(ctx, kube, namespace)
				if reached && checks[1].Status != "passed" {
					checks[1].Status = "passed"
					checks[1].Message = "已连接固定集群并读取命名空间。" + checks[1].Message
				}
			}
		} else {
			checks[1].Message = err.Error()
			if namespace != "" {
				checks[2].Message = "Kubernetes 数据面连接未建立"
			}
		}
		res := <-cloudRes
		if res.err != nil {
			checks[0].Message = res.err.Error()
		} else {
			if res.auth != "" {
				negotiatedAuth = res.auth
			}
			checks[0].Status, checks[0].Message = "passed", "AK/SK 鉴权通过，已确认项目中的目标集群"
			if config.Mode == cceDirect {
				checks[0].Message += "和私网地址"
			}
		}
	}
	state, message := "connected", "云侧鉴权与 Kubernetes 连通性检测通过"
	action := "cluster.test"
	if checks[0].Status != "passed" || checks[1].Status != "passed" {
		state, message, action = "error", "云侧鉴权或 Kubernetes 连通性检测失败", "cluster.test_failed"
	}
	result, err := s.DB.Exec(q.Context(), "UPDATE clusters SET status=$1,last_test_message=$2,cce_negotiated_auth=$3,last_test_at=CURRENT_TIMESTAMP WHERE id=$4 AND version=$5 AND deleted_at IS NULL", state, message, negotiatedAuth, q.ID(), row["version"])
	if err != nil {
		return nil, err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return nil, conflict("配置在测试期间已更新，请重试")
	}
	q.AuditContext(action, q.ID(), store.Row{"object_name": row["name"], "scope_type": "global", "version": row["version"], "result": state})
	return contracts.ClusterTestResult{OK: state == "connected" && (namespace == "" || checks[2].Status == "passed"), Status: state, Message: message, Checks: checks}, nil
}

func checkCCECloud(ctx context.Context, cce cceConnection, server string) (string, error) {
	cloud, err := cce.cloud()
	if err != nil {
		return "", err
	}
	defer cloud.CloseIdleConnections()
	cluster, err := cloud.FindCluster(ctx, cce.ClusterID)
	if err != nil {
		return "", err
	}
	if cluster.Phase == "Deleting" || cluster.Phase == "Error" || cluster.Phase == "Unavailable" || cluster.Phase == "Hibernation" {
		return "", fmt.Errorf("目标 CCE 集群当前状态为 %s，暂不可用于发布", cluster.Phase)
	}
	if cce.Mode == cceDirect {
		private, err := cloud.PrivateServer(ctx, cce.ClusterID)
		if err != nil {
			return "", err
		}
		if private != server {
			return "", errors.New("CCE 云侧私网地址与固定直连地址不一致")
		}
	}
	if cloud.NegotiatedV11() {
		return "v11", nil
	}
	return "", nil
}

func kubeAPIUnavailable(err error) bool {
	var status *delivery.KubeError
	return errors.As(err, &status) && (status.Status == http.StatusNotFound || status.Status == http.StatusMethodNotAllowed || status.Status == http.StatusNotImplemented)
}

func checkCCEKubernetes(ctx context.Context, kube *delivery.KubeClient, gateway bool) contracts.ClusterCheck {
	check := contracts.ClusterCheck{Stage: "kubernetes", Status: "failed"}
	version, err := kube.Do(ctx, http.MethodGet, "/version", nil)
	if err == nil && store.String(version["gitVersion"]) != "" {
		check.Status, check.Message = "passed", "已连接固定集群的 Kubernetes API"
		return check
	}
	if err != nil {
		check.Message = "GET /version 检查失败（" + err.Error() + "）"
	} else {
		check.Message = "GET /version 未返回 Kubernetes 版本信息"
	}
	if gateway && kubeAPIUnavailable(err) {
		check.Status, check.Message = "unsupported", "CCE 网关未提供 Kubernetes GET /version"
		resources, err := kube.Do(ctx, http.MethodGet, "/api/v1", nil)
		if err == nil && resources["groupVersion"] == "v1" {
			check.Status = "passed"
			check.Message = "已连接固定集群的 Kubernetes 核心 API。" + check.Message
		}
	}
	return check
}

func checkCCEReleaseAccess(ctx context.Context, kube *delivery.KubeClient, namespace string) (contracts.ClusterCheck, bool) {
	check := contracts.ClusterCheck{Stage: "namespace", Status: "failed"}
	meta, err := kube.Do(ctx, http.MethodGet, "/api/v1/namespaces/"+namespace, nil)
	if err != nil {
		check.Message = "读取命名空间 " + namespace + " 失败（" + err.Error() + "）"
		return check, false
	}
	if store.Object(meta["metadata"])["name"] != namespace {
		check.Message = "Kubernetes API 未返回指定命名空间 " + namespace
		return check, false
	}
	const reviewAPI = "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews"
	// Base release permissions decide the check. The release path also deletes retired objects, lists what still
	// references them, writes Ingress, HPA and DaemonSet objects and reads Pods for the runtime view; those are
	// probed too and reported without failing the check, so a missing grant shows up before an approved release.
	resources := []struct {
		kind, group, name string
		verbs             []string
		optional          bool
	}{
		{"Deployment", "apps", "deployments", []string{"get", "create", "patch"}, false},
		{"Service", "", "services", []string{"get", "create", "patch"}, false},
		{"ConfigMap", "", "configmaps", []string{"get", "create", "patch"}, false},
		{"Secret", "", "secrets", []string{"get", "create", "patch"}, false},
		{"Deployment", "apps", "deployments", []string{"list", "delete"}, true},
		{"Service", "", "services", []string{"delete"}, true},
		{"ConfigMap", "", "configmaps", []string{"delete"}, true},
		{"Secret", "", "secrets", []string{"delete"}, true},
		{"Ingress", "networking.k8s.io", "ingresses", []string{"get", "list", "create", "patch", "delete"}, true},
		{"HorizontalPodAutoscaler", "autoscaling", "horizontalpodautoscalers", []string{"get", "create", "patch", "delete"}, true},
		{"DaemonSet", "apps", "daemonsets", []string{"get", "list", "create", "patch"}, true},
		{"Pod", "", "pods", []string{"list"}, true},
		{"ReplicaSet", "apps", "replicasets", []string{"list"}, true},
	}
	type probe struct {
		kind, group, name, verb string
		optional                bool
	}
	probes := []probe{}
	for _, resource := range resources {
		for _, verb := range resource.verbs {
			probes = append(probes, probe{resource.kind, resource.group, resource.name, verb, resource.optional})
		}
	}
	type probeResult struct {
		p       probe
		allowed bool
		err     error
		bad     bool
	}
	results := make([]probeResult, len(probes))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, p := range probes {
		wg.Add(1)
		go func(idx int, pr probe) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			attrs := store.Row{"namespace": namespace, "group": pr.group, "resource": pr.name, "verb": pr.verb}
			review := store.Row{"apiVersion": "authorization.k8s.io/v1", "kind": "SelfSubjectAccessReview", "spec": store.Row{"resourceAttributes": attrs}}
			answer, err := kube.Do(ctx, http.MethodPost, reviewAPI, review)
			if err != nil {
				results[idx] = probeResult{p: pr, err: err}
				return
			}
			allowed, ok := store.Object(answer["status"])["allowed"].(bool)
			if !ok {
				results[idx] = probeResult{p: pr, bad: true}
				return
			}
			results[idx] = probeResult{p: pr, allowed: allowed}
		}(i, p)
	}
	wg.Wait()
	for _, r := range results {
		if r.err != nil && r.p.optional && !kubeAPIUnavailable(r.err) {
			continue
		}
		if r.err != nil {
			check.Message = fmt.Sprintf("无法核对 %s 的 %s 权限（%s）", r.p.kind, r.p.verb, r.err)
			if kubeAPIUnavailable(r.err) {
				check.Status = "unsupported"
				check.Message = "当前接入路径未提供 SelfSubjectAccessReview，无法核对 " + r.p.kind + " 的 " + r.p.verb + " 权限"
			}
			return check, true
		}
		if r.bad {
			check.Message = "自查 API 未返回有效的权限结果，无法核对 " + r.p.kind + " 的 " + r.p.verb + " 权限"
			return check, true
		}
		if !r.allowed {
			status, message := "denied", ""
			if r.p.optional {
				status, message = "warning", "清理或扩展对象需要"
			}
			check.Capabilities = append(check.Capabilities, contracts.ClusterCapability{Resource: r.p.kind, Verb: r.p.verb, Status: status, Message: message})
		}
	}
	denied := false
	for _, c := range check.Capabilities {
		if c.Status == "denied" {
			denied = true
		}
	}
	switch {
	case denied:
		check.Message = "命名空间 " + namespace + " 缺少所列基础发布权限"
	case len(check.Capabilities) > 0:
		check.Status, check.Message = "passed", "基础发布权限齐全；清理旧对象或使用 Ingress、HPA、DaemonSet 时还缺所列权限"
	default:
		check.Status, check.Message = "passed", "已核对 "+namespace+" 内的发布、清理与扩展对象权限"
	}
	return check, true
}
