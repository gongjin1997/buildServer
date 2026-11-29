package delivery

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"swr.local/swr-builder/internal/store"
)

type KubeError struct {
	Status         int
	Message        string
	dryRunRejected bool
}

func (e *KubeError) Error() string { return e.Message }

type KubeClient struct {
	URL, Token     string
	HTTP           *http.Client
	CCETarget      string
	sign           func(*http.Request, []byte, time.Time) error
	retrySign      func(*http.Request, []byte, time.Time) (bool, error)
	onRetrySuccess func()
}

func ParseKubeconfig(raw string) (string, string, store.Row, error) {
	return parseKubeconfig(raw, "")
}

func parseKubeconfig(raw, contextName string) (string, string, store.Row, error) {
	if len(raw) == 0 || len(raw) > 1<<20 {
		return "", "", nil, fmt.Errorf("kubeconfig 为空或超过 1 MiB")
	}
	var doc store.Row
	if e := yaml.Unmarshal([]byte(raw), &doc); e != nil {
		return "", "", nil, fmt.Errorf("kubeconfig 格式无效")
	}
	if doc["kind"] != "Config" || doc["apiVersion"] != "v1" {
		return "", "", nil, fmt.Errorf("仅支持 apiVersion v1 的 kubeconfig")
	}
	named := func(v any, key string) map[string]store.Row {
		out := map[string]store.Row{}
		for _, x := range store.Array(v) {
			m := store.Object(x)
			out[store.String(m["name"])] = store.Object(m[key])
		}
		return out
	}
	contexts := named(doc["contexts"], "context")
	if contextName == "" {
		contextName = store.String(doc["current-context"])
	}
	current := contexts[contextName]
	cluster := named(doc["clusters"], "cluster")[store.String(current["cluster"])]
	user := named(doc["users"], "user")[store.String(current["user"])]
	if cluster == nil || user == nil {
		return "", "", nil, fmt.Errorf("kubeconfig 上下文必须引用有效集群和用户")
	}
	for _, k := range []string{"exec", "auth-provider", "tokenFile", "client-certificate", "client-key", "username", "password"} {
		if hasNonEmptyKubeValue(user[k]) {
			return "", "", nil, fmt.Errorf("不支持 kubeconfig 的 %s，请使用内嵌静态凭据", k)
		}
	}
	for _, k := range []string{"certificate-authority", "proxy-url"} {
		if hasNonEmptyKubeValue(cluster[k]) {
			return "", "", nil, fmt.Errorf("不支持 kubeconfig 的 %s", k)
		}
	}
	decode := func(v any) (string, error) {
		if v == nil {
			return "", nil
		}
		rawStr := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
				return -1
			}
			return r
		}, store.String(v))
		if rawStr == "" {
			return "", nil
		}
		b, e := base64.StdEncoding.DecodeString(rawStr)
		if e != nil {
			return "", fmt.Errorf("kubeconfig 内嵌证书编码错误")
		}
		return string(b), nil
	}
	ca, e := decode(cluster["certificate-authority-data"])
	if e != nil {
		return "", "", nil, e
	}
	insecure := store.Bool(cluster["insecure-skip-tls-verify"])
	if insecure && ca != "" {
		return "", "", nil, fmt.Errorf("不能同时提供 CA 与跳过 TLS 校验")
	}
	credentials := store.Row{"ca_pem": ca, "insecure_skip_tls_verify": insecure}
	if sni := strings.TrimSpace(store.String(cluster["tls-server-name"])); sni != "" {
		if !validCCEDNS(strings.ToLower(strings.TrimSuffix(sni, "."))) {
			return "", "", nil, fmt.Errorf("kubeconfig 的 tls-server-name 格式无效")
		}
		credentials["tls_server_name"] = sni
	}
	kind := "sa_token"
	token := store.String(user["token"])
	if token != "" {
		if strings.ContainsAny(token, "\r\n") || user["client-certificate-data"] != nil {
			return "", "", nil, fmt.Errorf("静态凭据只能选择一种认证方式")
		}
		credentials["token"] = token
	} else {
		cert, e := decode(user["client-certificate-data"])
		if e != nil {
			return "", "", nil, e
		}
		key, e := decode(user["client-key-data"])
		if e != nil {
			return "", "", nil, e
		}
		if cert == "" || key == "" {
			return "", "", nil, fmt.Errorf("请提供静态 Token 或内嵌客户端证书")
		}
		if _, e = tls.X509KeyPair([]byte(cert), []byte(key)); e != nil {
			return "", "", nil, fmt.Errorf("客户端证书与私钥不匹配")
		}
		credentials["client_cert_pem"] = cert
		credentials["client_key_pem"] = key
		kind = "client_cert"
	}
	server := strings.TrimRight(store.String(cluster["server"]), "/")
	if _, e = NewKubeClient(server, credentials); e != nil {
		return "", "", nil, e
	}
	return server, kind, credentials, nil
}
func hasNonEmptyKubeValue(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) != ""
	case map[string]any:
		return len(x) > 0
	case store.Row:
		return len(x) > 0
	case []any:
		return len(x) > 0
	default:
		return true
	}
}

func NewKubeClient(server string, credential store.Row) (*KubeClient, error) {
	u, e := url.Parse(server)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("API Server 必须是无凭据的 HTTPS 地址")
	}
	t := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: store.Bool(credential["insecure_skip_tls_verify"]),
		ServerName:         strings.TrimSpace(store.String(credential["tls_server_name"])),
	}
	if ca := store.String(credential["ca_pem"]); ca != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(ca)) {
			return nil, fmt.Errorf("CA 证书无效")
		}
		t.RootCAs = pool
	}
	if cert := store.String(credential["client_cert_pem"]); cert != "" {
		pair, e := tls.X509KeyPair([]byte(cert), []byte(store.String(credential["client_key_pem"])))
		if e != nil {
			return nil, fmt.Errorf("客户端证书或私钥无效")
		}
		t.Certificates = []tls.Certificate{pair}
	}
	return &KubeClient{URL: server, Token: store.String(credential["token"]), HTTP: kubeHTTPClient(t)}, nil
}

func kubeHTTPClient(tlsConfig *tls.Config) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig
	transport.IdleConnTimeout = 30 * time.Second
	transport.MaxIdleConns = 64
	transport.MaxIdleConnsPerHost = 16
	transport.ForceAttemptHTTP2 = true
	return &http.Client{
		Timeout:       30 * time.Second,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type KubeDiagnostic struct {
	Field string `json:"field,omitempty"`
	Code  string `json:"code"`
	Level string `json:"level"`
}

var reportedField = regexp.MustCompile(`(?i)(?:unknown field|duplicate field) "([a-zA-Z0-9_.\[\]/-]{1,200})"`)
var fieldPath = regexp.MustCompile(`^[a-zA-Z0-9_.\[\]/-]{1,200}$`)
var knownCause = map[string]bool{"FieldValueRequired": true, "FieldValueInvalid": true, "FieldValueForbidden": true, "FieldValueNotSupported": true, "FieldValueDuplicate": true, "FieldValueNotFound": true, "FieldValueTypeInvalid": true}

var knownKubeReasons = map[string]string{
	"Unauthorized":        "认证失败",
	"Forbidden":           "权限不足",
	"NotFound":            "对象不存在",
	"AlreadyExists":       "对象已存在",
	"Conflict":            "字段或版本冲突",
	"Invalid":             "对象字段校验未通过",
	"UnprocessableEntity": "对象校验未通过",
	"Timeout":             "服务端处理超时",
	"TooManyRequests":     "触发集群 API 限流",
	"ServiceUnavailable":  "集群服务暂不可用",
}

func kubeDiagnostics(header http.Header, status int, response []byte, cceTarget bool) []KubeDiagnostic {
	out := []KubeDiagnostic{}
	for _, warning := range header.Values("Warning") {
		if path := reportedField.FindStringSubmatch(warning); len(path) > 0 {
			// On CCE targets, Ingress path property extensions may trigger an OpenAPI warning even when CCE admits them;
			// cceIngressDiagnostics verifies whether the cluster actually echoed the property.
			if cceTarget && strings.HasSuffix(path[1], ".property") {
				out = append(out, KubeDiagnostic{path[1], "API_WARNING", "warning"})
			} else {
				out = append(out, KubeDiagnostic{path[1], "FIELD_REJECTED", "error"})
			}
		} else {
			out = append(out, KubeDiagnostic{Code: "API_WARNING", Level: "warning"})
		}
	}
	if status < 400 {
		return out
	}
	var details store.Row
	if json.Unmarshal(response, &details) == nil {
		for _, raw := range store.Array(store.Object(details["details"])["causes"]) {
			cause := store.Object(raw)
			if path := store.String(cause["field"]); fieldPath.MatchString(path) {
				code := "FIELD_REJECTED"
				if r := store.String(cause["reason"]); knownCause[r] {
					code = r
				}
				out = append(out, KubeDiagnostic{path, code, "error"})
			}
		}
		for _, path := range reportedField.FindAllStringSubmatch(store.String(details["message"]), -1) {
			out = append(out, KubeDiagnostic{path[1], "FIELD_REJECTED", "error"})
		}
	}
	return out
}

func (k *KubeClient) Do(ctx context.Context, method, path string, body any) (store.Row, error) {
	return k.do(ctx, method, path, body, nil)
}

func (k *KubeClient) do(ctx context.Context, method, path string, body any, diagnostics *[]KubeDiagnostic) (store.Row, error) {
	contentType := "application/apply-patch+yaml"
	if m, ok := body.(store.Row); ok {
		if store.Bool(m["x-swr-image-only"]) || m["x-swr-role"] != nil {
			m = store.Clone(m)
			if store.Bool(m["x-swr-image-only"]) {
				delete(m, "x-swr-image-only")
				contentType = "application/strategic-merge-patch+json"
			}
			delete(m, "x-swr-role")
			body = m
		}
	}
	var data []byte
	var e error
	if body != nil {
		data, e = json.Marshal(body)
		if e != nil {
			return nil, e
		}
	}
	req, e := http.NewRequestWithContext(ctx, method, k.URL+path, bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	if k.Token != "" {
		req.Header.Set("Authorization", "Bearer "+k.Token)
	}
	if method == "PATCH" {
		req.Header.Set("Content-Type", contentType)
	} else {
		req.Header.Set("Content-Type", "application/json")
	}
	if k.sign != nil {
		if e := k.sign(req, data, time.Now()); e != nil {
			return nil, e
		}
	}
	resp, e := k.HTTP.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var timed net.Error
		if errors.As(e, &timed) && timed.Timeout() {
			return nil, fmt.Errorf("集群请求超时: %w", context.DeadlineExceeded)
		}
		return nil, fmt.Errorf("集群连接失败，请检查地址、证书与网络")
	}
	if (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) && k.retrySign != nil {
		retryReq, reqErr := http.NewRequestWithContext(ctx, method, k.URL+path, bytes.NewReader(data))
		if reqErr == nil {
			if k.Token != "" {
				retryReq.Header.Set("Authorization", "Bearer "+k.Token)
			}
			if method == "PATCH" {
				retryReq.Header.Set("Content-Type", contentType)
			} else {
				retryReq.Header.Set("Content-Type", "application/json")
			}
			if ok, signErr := k.retrySign(retryReq, data, time.Now()); ok && signErr == nil {
				if retryResp, retryErr := k.HTTP.Do(retryReq); retryErr == nil {
					if retryResp.StatusCode >= 200 && retryResp.StatusCode < 300 {
						_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
						resp.Body.Close()
						resp = retryResp
						if k.onRetrySuccess != nil {
							k.onRetrySuccess()
						}
					} else {
						_, _ = io.Copy(io.Discard, io.LimitReader(retryResp.Body, 16<<10))
						retryResp.Body.Close()
					}
				}
			}
		}
	}
	defer resp.Body.Close()
	const maxKubeResponse = 16 << 20
	b, e := io.ReadAll(io.LimitReader(resp.Body, maxKubeResponse+1))
	if e != nil {
		return nil, e
	}
	if len(b) > maxKubeResponse {
		return nil, fmt.Errorf("集群响应超过 16 MiB 大小限制")
	}
	if diagnostics != nil {
		*diagnostics = append(*diagnostics, kubeDiagnostics(resp.Header, resp.StatusCode, b, k.CCETarget != "")...)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := fmt.Sprintf("集群返回 HTTP %d，请检查权限、对象状态或字段冲突", resp.StatusCode)
		var kstatus struct {
			Reason string `json:"reason"`
		}
		if json.Unmarshal(b, &kstatus) == nil {
			if desc, ok := knownKubeReasons[kstatus.Reason]; ok {
				msg = fmt.Sprintf("集群返回 HTTP %d（%s：%s）", resp.StatusCode, kstatus.Reason, desc)
			}
		}
		status := &KubeError{Status: resp.StatusCode, Message: msg}
		if req.URL.Query().Get("dryRun") == "All" && (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity) {
			message := strings.ToLower(string(b))
			status.dryRunRejected = strings.Contains(message, "dryrun") || strings.Contains(message, "dry-run") || strings.Contains(message, "dry run")
		}
		return nil, status
	}
	var out store.Row
	if len(b) > 0 {
		if e = json.Unmarshal(b, &out); e != nil {
			return nil, fmt.Errorf("集群响应格式错误")
		}
	}
	return out, nil
}

func cceIngressDiagnostics(wanted, admitted store.Row) []KubeDiagnostic {
	out := []KubeDiagnostic{}
	desiredRules := store.Array(store.Object(wanted["spec"])["rules"])
	actualRules := store.Array(store.Object(admitted["spec"])["rules"])
	for i, rule := range desiredRules {
		paths := store.Array(store.Object(store.Object(rule)["http"])["paths"])
		for j, raw := range paths {
			extension := store.Object(raw)["property"]
			if extension == nil {
				continue
			}
			var value any
			if i < len(actualRules) {
				actualPaths := store.Array(store.Object(store.Object(actualRules[i])["http"])["paths"])
				if j < len(actualPaths) {
					value = store.Object(actualPaths[j])["property"]
				}
			}
			if store.Digest(value) != store.Digest(extension) {
				out = append(out, KubeDiagnostic{fmt.Sprintf("spec.rules[%d].http.paths[%d].property", i, j), "FIELD_REJECTED", "error"})
			}
		}
	}
	return out
}

func (k *KubeClient) DryRunApply(ctx context.Context, obj store.Row, adopt bool) error {
	_, err := k.DryRunDiagnostics(ctx, obj, adopt)
	return err
}

func (k *KubeClient) DryRunDiagnostics(ctx context.Context, obj store.Row, adopt bool) ([]KubeDiagnostic, error) {
	_, diagnostics, err := k.DryRunResult(ctx, obj, adopt)
	return diagnostics, err
}

func (k *KubeClient) DryRunResult(ctx context.Context, obj store.Row, adopt bool) (store.Row, []KubeDiagnostic, error) {
	diagnostics := []KubeDiagnostic{}
	admitted, err := k.apply(ctx, obj, true, adopt, &diagnostics)
	if err == nil {
		if k.CCETarget != "" && obj["kind"] == "Ingress" {
			diagnostics = append(diagnostics, cceIngressDiagnostics(obj, admitted)...)
		}
		for _, d := range diagnostics {
			if d.Level == "error" {
				return nil, diagnostics, fmt.Errorf("%s/%s 集群未接收声明字段 %s", obj["kind"], store.Object(obj["metadata"])["name"], d.Field)
			}
		}
		return admitted, diagnostics, nil
	}
	method := http.MethodPatch
	if adopt {
		method = http.MethodPut
	}
	message := "服务端 Dry-run 检查失败"
	var status *KubeError
	if errors.As(err, &status) {
		switch {
		case status.dryRunRejected:
			message = "目标拒绝 dryRun=All，请检查接入路径和对象准入规则"
		case status.Status == http.StatusNotFound:
			message = "目标资源 API 或对象不可用"
		case status.Status == http.StatusMethodNotAllowed || status.Status == http.StatusNotImplemented:
			message = "目标资源 API 缺少 " + method + " 能力"
		case status.Status == http.StatusUnsupportedMediaType:
			message = "目标资源 API 不支持当前 " + method + " 请求格式"
		case status.Status == http.StatusForbidden || status.Status == http.StatusUnauthorized:
			message = "读取或提交 " + method + " Dry-run 的权限不足"
		}
	}
	return nil, diagnostics, fmt.Errorf("%s/%s %s（%w）", obj["kind"], store.Object(obj["metadata"])["name"], message, err)
}

func (k *KubeClient) ReadObject(ctx context.Context, obj store.Row) (store.Row, error) {
	path, err := ObjectPath(obj)
	if err != nil {
		return nil, err
	}
	live, err := k.Do(ctx, http.MethodGet, path, nil)
	var status *KubeError
	if errors.As(err, &status) && status.Status == http.StatusNotFound {
		return nil, nil
	}
	return live, err
}

func ObjectPath(obj store.Row) (string, error) {
	meta := store.Object(obj["metadata"])
	ns, name := url.PathEscape(store.String(meta["namespace"])), url.PathEscape(store.String(meta["name"]))
	if ns == "" || name == "" {
		return "", fmt.Errorf("对象缺少命名空间或名称")
	}
	// Every kind a workload template may declare (workloadAPIs) needs a path here, or apply and cleanup fail.
	groups := map[string]string{"Deployment": "/apis/apps/v1", "DaemonSet": "/apis/apps/v1", "Service": "/api/v1", "ConfigMap": "/api/v1", "Secret": "/api/v1", "ServiceAccount": "/api/v1",
		"Ingress": "/apis/networking.k8s.io/v1", "NetworkPolicy": "/apis/networking.k8s.io/v1", "HorizontalPodAutoscaler": "/apis/autoscaling/v2", "PodDisruptionBudget": "/apis/policy/v1"}
	plural := map[string]string{"Deployment": "deployments", "DaemonSet": "daemonsets", "Service": "services", "ConfigMap": "configmaps", "Secret": "secrets", "ServiceAccount": "serviceaccounts",
		"Ingress": "ingresses", "NetworkPolicy": "networkpolicies", "HorizontalPodAutoscaler": "horizontalpodautoscalers", "PodDisruptionBudget": "poddisruptionbudgets"}
	kind := store.String(obj["kind"])
	group, ok := groups[kind]
	if !ok {
		return "", fmt.Errorf("不支持的 Kubernetes 对象类型")
	}
	return group + "/namespaces/" + ns + "/" + plural[kind] + "/" + name, nil
}

// DeleteOwned 只删除仍归本服务管理的已停用对象；UID/版本前置条件避免误删同名新对象。
func (k *KubeClient) DeleteOwned(ctx context.Context, obj store.Row, dryRun bool) error {
	path, e := ObjectPath(obj)
	if e != nil {
		return e
	}
	live, e := k.Do(ctx, "GET", path, nil)
	if ke, ok := e.(*KubeError); ok && ke.Status == 404 {
		return nil
	}
	if e != nil {
		return e
	}
	meta := store.Object(live["metadata"])
	labels := store.Object(meta["labels"])
	wanted := store.Object(store.Object(obj["metadata"])["labels"])
	if rv := store.String(store.Object(obj["metadata"])["resourceVersion"]); rv != "" && rv != store.String(meta["resourceVersion"]) {
		return fmt.Errorf("对象在删除检查期间已变化，请重新核对")
	}
	if uid := store.String(store.Object(obj["metadata"])["uid"]); uid != "" && uid != store.String(meta["uid"]) {
		return fmt.Errorf("同名对象的 UID 已改变，停止删除")
	}
	if labels["app.kubernetes.io/managed-by"] != "swr-builder" || store.String(labels["swr-builder/service"]) == "" || labels["swr-builder/service"] != wanted["swr-builder/service"] {
		return fmt.Errorf("旧对象已变更归属，不能自动删除")
	}
	if store.String(meta["uid"]) == "" {
		return fmt.Errorf("旧对象没有 UID，停止删除")
	}
	pre := store.Row{"uid": meta["uid"]}
	if store.String(meta["resourceVersion"]) != "" {
		pre["resourceVersion"] = meta["resourceVersion"]
	}
	if dryRun {
		path += "?dryRun=All&propagationPolicy=Background"
	} else {
		path += "?propagationPolicy=Background"
	}
	_, e = k.Do(ctx, "DELETE", path, store.Row{"apiVersion": "v1", "kind": "DeleteOptions", "propagationPolicy": "Background", "preconditions": pre})
	return e
}
func (k *KubeClient) ValidateOwnership(ctx context.Context, obj store.Row, adopt bool) error {
	path, e := ObjectPath(obj)
	if e != nil {
		return e
	}
	_, e = k.ownedObject(ctx, path, obj, adopt)
	return e
}

func (k *KubeClient) ownedObject(ctx context.Context, path string, obj store.Row, adopt bool) (store.Row, error) {
	live, e := k.Do(ctx, "GET", path, nil)
	if ke, ok := e.(*KubeError); ok && ke.Status == 404 {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if err := ValidateApplyTarget(live, obj, adopt); err != nil {
		return nil, err
	}
	return store.Object(live["metadata"]), nil
}

func ValidateApplyTarget(live, obj store.Row, adopt bool) error {
	wanted := store.Object(store.Object(obj["metadata"])["labels"])
	meta := store.Object(live["metadata"])
	labels := store.Object(meta["labels"])
	owner := store.String(labels["swr-builder/service"])
	if store.Bool(obj["x-swr-image-only"]) {
		targetPod := store.Object(store.Object(store.Object(obj["spec"])["template"])["spec"])
		targets := store.Array(targetPod["containers"])
		found := false
		if len(targets) == 1 {
			want := store.Object(targets[0])["name"]
			pod := store.Object(store.Object(store.Object(live["spec"])["template"])["spec"])
			for _, c := range store.Array(pod["containers"]) {
				if store.Object(c)["name"] == want {
					found = true
				}
			}
		}
		if !found {
			return fmt.Errorf("线上工作负载缺少选定容器")
		}
		if uid := store.String(store.Object(obj["metadata"])["uid"]); uid != "" && uid != store.String(meta["uid"]) {
			return fmt.Errorf("工作负载已替换，请重新纳管")
		}
		if (owner != "" && owner != store.String(wanted["swr-builder/service"])) || meta["deletionTimestamp"] != nil {
			return fmt.Errorf("线上对象已归其他服务管理")
		}
		return nil
	}
	if store.String(wanted["swr-builder/shared"]) == "true" {
		// 旧版模板曾给共享对象误写 service 标签；线上同为平台共享对象时允许纠正。
		if owner != "" && (store.String(labels["swr-builder/shared"]) != "true" || labels["app.kubernetes.io/managed-by"] != "swr-builder") {
			return fmt.Errorf("对象已归其他服务管理，不能接管")
		}
		if meta["deletionTimestamp"] != nil || len(store.Array(meta["ownerReferences"])) != 0 {
			return fmt.Errorf("对象正在删除或已由其他控制器管理")
		}
		if !adopt && labels["app.kubernetes.io/managed-by"] != "swr-builder" {
			return fmt.Errorf("对象未由平台管理，请通过接管发布确认")
		}
		return nil
	}
	if owner != "" && owner != store.String(wanted["swr-builder/service"]) {
		return fmt.Errorf("对象已归其他服务管理，不能接管")
	}
	if meta["deletionTimestamp"] != nil || len(store.Array(meta["ownerReferences"])) != 0 {
		return fmt.Errorf("对象正在删除或已由其他控制器管理")
	}
	if !adopt && (labels["app.kubernetes.io/managed-by"] != "swr-builder" || owner == "") {
		return fmt.Errorf("对象未由平台管理，请通过接管发布确认")
	}
	return nil
}
func (k *KubeClient) Apply(ctx context.Context, obj store.Row, dryRun, adopt bool) (store.Row, error) {
	return k.apply(ctx, obj, dryRun, adopt, nil)
}

func (k *KubeClient) mutationPath(path string, dryRun bool) string {
	if !dryRun {
		return path
	}
	validation := "Strict"
	if k.CCETarget != "" {
		validation = "Warn"
	}
	return path + "&dryRun=All&fieldValidation=" + validation
}

func managerOwnsReplicas(live store.Row, manager string) bool {
	for _, raw := range store.Array(store.Object(live["metadata"])["managedFields"]) {
		entry := store.Object(raw)
		if store.String(entry["manager"]) != manager {
			continue
		}
		fields := store.Object(entry["fieldsV1"])
		if store.Object(fields["f:spec"])["f:replicas"] != nil {
			return true
		}
	}
	return false
}

func (k *KubeClient) apply(ctx context.Context, obj store.Row, dryRun, adopt bool, diagnostics *[]KubeDiagnostic) (store.Row, error) {
	path, e := ObjectPath(obj)
	if e != nil {
		return nil, e
	}
	if store.Bool(obj["x-swr-image-only"]) {
		for attempt := range 2 {
			live, err := k.Do(ctx, "GET", path, nil)
			if err != nil {
				return nil, err
			}
			meta := store.Object(live["metadata"])
			if err := ValidateApplyTarget(live, obj, false); err != nil {
				return nil, err
			}
			patched := store.Clone(obj)
			desired := store.Object(patched["metadata"])
			delete(desired, "labels")
			delete(desired, "uid")
			desired["resourceVersion"] = meta["resourceVersion"]
			res, err := k.do(ctx, "PATCH", k.mutationPath(path+"?fieldManager=swr-builder", dryRun), patched, diagnostics)
			var ke *KubeError
			if err != nil && attempt == 0 && errors.As(err, &ke) && ke.Status == http.StatusConflict {
				continue
			}
			return res, err
		}
	}
	live, e := k.Do(ctx, "GET", path, nil)
	if ke, ok := e.(*KubeError); ok && ke.Status == 404 {
		live, e = nil, nil
	}
	if e != nil {
		return nil, e
	}
	var liveMeta store.Row
	if live != nil {
		if err := ValidateApplyTarget(live, obj, adopt); err != nil {
			return nil, err
		}
		liveMeta = store.Object(live["metadata"])
	}
	if adopt {
		// Updating the pinned native document changes ownership labels without forcing
		// SSA conflicts or rewriting unmanaged Pod template fields.
		obj = store.Clone(obj)
		delete(obj, "x-swr-native-object")
		delete(obj, "x-swr-role")
		meta := store.Object(obj["metadata"])
		if store.String(meta["uid"]) == "" || store.String(meta["resourceVersion"]) == "" || meta["uid"] != liveMeta["uid"] || meta["resourceVersion"] != liveMeta["resourceVersion"] {
			return nil, fmt.Errorf("接管对象缺少线上版本")
		}
		path += "?fieldManager=swr-builder-takeover"
		return k.do(ctx, "PUT", k.mutationPath(path, dryRun), obj, diagnostics)
	}
	// HPA enablement replica handover: if HPA is enabled (desired Deployment omits spec.replicas)
	// and swr-builder previously owned spec.replicas, transfer ownership to swr-builder-handover first
	// so SSA does not reset spec.replicas to nil (1 replica) and cause an accidental scale-down.
	if !dryRun && live != nil && obj["kind"] == "Deployment" && store.Object(obj["spec"])["replicas"] == nil {
		if liveReplicas := store.Object(live["spec"])["replicas"]; liveReplicas != nil && managerOwnsReplicas(live, "swr-builder") {
			handover := store.Row{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata":   store.Row{"name": store.Object(obj["metadata"])["name"], "namespace": store.Object(obj["metadata"])["namespace"]},
				"spec":       store.Row{"replicas": liveReplicas},
			}
			if _, err := k.do(ctx, "PATCH", path+"?fieldManager=swr-builder-handover&force=true", handover, nil); err != nil {
				return nil, fmt.Errorf("启用 HPA 前移交副本数管理权失败: %w", err)
			}
			// Re-read live metadata so resourceVersion stays fresh after handover.
			if refreshed, err := k.Do(ctx, "GET", path, nil); err == nil {
				liveMeta = store.Object(refreshed["metadata"])
			}
		}
	}
	obj = store.Clone(obj)
	delete(obj, "x-swr-native-object")
	delete(obj, "x-swr-role")
	if store.String(obj["apiVersion"]) == "" {
		group := strings.SplitN(path, "/namespaces/", 2)[0]
		obj["apiVersion"] = strings.TrimPrefix(strings.TrimPrefix(group, "/apis/"), "/api/")
	}
	meta := store.Object(obj["metadata"])
	if expected := store.String(meta["resourceVersion"]); dryRun && expected != "" && expected != store.String(liveMeta["resourceVersion"]) {
		return nil, fmt.Errorf("对象在现场核对期间已变化")
	}
	applyPath := k.mutationPath(path+"?fieldManager=swr-builder&force=true", dryRun)
	maxAttempts := 3
	if dryRun {
		maxAttempts = 1
	}
	for attempt := range maxAttempts {
		if attempt > 0 {
			before := store.String(liveMeta["uid"])
			live, e = k.Do(ctx, "GET", path, nil)
			if ke, ok := e.(*KubeError); ok && ke.Status == 404 {
				live, e = nil, nil
			}
			if e != nil {
				return nil, e
			}
			liveMeta = nil
			if live != nil {
				if err := ValidateApplyTarget(live, obj, false); err != nil {
					return nil, err
				}
				liveMeta = store.Object(live["metadata"])
			}
			// A conflict retry must not land on a different object created under the same name meanwhile.
			if before != "" && before != store.String(liveMeta["uid"]) {
				return nil, fmt.Errorf("对象在下发期间被替换，请核对集群")
			}
		}
		if liveMeta != nil && liveMeta["resourceVersion"] != nil {
			meta["resourceVersion"] = liveMeta["resourceVersion"]
		} else {
			delete(meta, "resourceVersion")
		}
		// Use force=true for managed SSA applies (matching SWR-v2 and avoiding 409 conflicts with CCE cfe-apiserver / HPA / ELB controllers).
		res, err := k.do(ctx, "PATCH", applyPath, obj, diagnostics)
		var ke *KubeError
		if err != nil && attempt+1 < maxAttempts && errors.As(err, &ke) && ke.Status == http.StatusConflict {
			continue
		}
		return res, err
	}
	return nil, fmt.Errorf("对象下发冲突重试耗尽")
}
