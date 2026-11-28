package delivery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/hkdf"
	"swr.local/swr-builder/internal/store"
)

const (
	cceDateFormat        = "20060102T150405Z"
	cceDerivedDateFormat = "20060102"
	cceAuthAuto          = "auto"
	cceAuthSDK           = "sdk"
	cceAuthV11           = "v11"
)

var (
	cceID        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	cceLabel     = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	cceKey       = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{1,256}$`)
	cceErrorCode = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

type CCEClientOptions struct {
	Region        string
	DomainID      string
	AuthAlgorithm string
	NegotiatedV11 bool
}

type CCEClient struct {
	endpoint      *url.URL
	projectID     string
	region        string
	domainID      string
	authAlgorithm string
	negotiatedV11 atomic.Bool
	ak, sk        string
	http          *http.Client
}

type CCECluster struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Alias            string `json:"alias,omitempty"`
	Version          string `json:"version,omitempty"`
	Phase            string `json:"phase,omitempty"`
	Reason           string `json:"reason,omitempty"`
	InternalEndpoint string `json:"internal_endpoint,omitempty"`
	ExternalEndpoint string `json:"external_endpoint,omitempty"`
}

type cceClusterRaw struct {
	Metadata struct{ UID, Name, Alias string } `json:"metadata"`
	Spec     struct{ Version string }          `json:"spec"`
	Status   struct {
		Phase     string `json:"phase"`
		Reason    string `json:"reason"`
		Message   string `json:"message"`
		Endpoints []struct {
			URL  string `json:"url"`
			Type string `json:"type"`
		} `json:"endpoints"`
	} `json:"status"`
}

func (raw cceClusterRaw) toCluster() (CCECluster, bool) {
	name := raw.Metadata.Name
	if name == "" {
		name = raw.Metadata.Alias
	}
	if !cceID.MatchString(raw.Metadata.UID) || name == "" {
		return CCECluster{}, false
	}
	cluster := CCECluster{
		ID:      raw.Metadata.UID,
		Name:    name,
		Alias:   raw.Metadata.Alias,
		Version: raw.Spec.Version,
		Phase:   raw.Status.Phase,
		Reason:  raw.Status.Reason,
	}
	for _, ep := range raw.Status.Endpoints {
		u, err := httpsOrigin(ep.URL)
		if err != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(ep.Type)) {
		case "internal":
			if cluster.InternalEndpoint == "" {
				cluster.InternalEndpoint = u.String()
			}
		case "external", "externalotc":
			if cluster.ExternalEndpoint == "" {
				cluster.ExternalEndpoint = u.String()
			}
		}
	}
	return cluster, true
}

func InferCCERegion(endpoint string) string {
	u, err := httpsOrigin(endpoint)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if net.ParseIP(host) != nil {
		return ""
	}
	parts := strings.Split(host, ".")
	if len(parts) >= 3 && strings.EqualFold(parts[0], "cce") && cceLabel.MatchString(parts[1]) {
		return parts[1]
	}
	return ""
}

func NewCCEClient(endpoint, projectID, ak, sk, caPEM string, skipTLSVerify bool) (*CCEClient, error) {
	return NewCCEClientWithOptions(endpoint, projectID, ak, sk, caPEM, skipTLSVerify, CCEClientOptions{})
}

func NewCCEClientWithOptions(endpoint, projectID, ak, sk, caPEM string, skipTLSVerify bool, opts CCEClientOptions) (*CCEClient, error) {
	u, err := httpsOrigin(endpoint)
	if err != nil {
		return nil, fmt.Errorf("CCE Endpoint 必须是 HTTPS 主机地址，可带端口")
	}
	if !cceID.MatchString(projectID) {
		return nil, fmt.Errorf("请填写有效的 CCE 项目 ID")
	}
	region := strings.TrimSpace(opts.Region)
	if region == "" {
		region = InferCCERegion(u.String())
	}
	if region != "" && !cceID.MatchString(region) {
		return nil, fmt.Errorf("请填写有效的 CCE 区域 Region")
	}
	domainID := strings.TrimSpace(opts.DomainID)
	if domainID != "" && !cceID.MatchString(domainID) {
		return nil, fmt.Errorf("请填写有效的 CCE 账号 ID（Domain ID）")
	}
	algo := strings.ToLower(strings.TrimSpace(opts.AuthAlgorithm))
	if algo == "" {
		algo = cceAuthAuto
	}
	if algo != cceAuthAuto && algo != cceAuthSDK && algo != cceAuthV11 {
		return nil, fmt.Errorf("CCE 签名算法无效，支持 auto、sdk 或 v11")
	}
	if algo == cceAuthV11 && region == "" {
		return nil, fmt.Errorf("使用 V11 派生签名时请填写区域 Region")
	}
	if !cceKey.MatchString(ak) || !cceKey.MatchString(sk) {
		return nil, fmt.Errorf("请填写有效的 CCE AK 和 SK")
	}
	t := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: skipTLSVerify}
	if caPEM != "" {
		t.RootCAs = x509.NewCertPool()
		if !t.RootCAs.AppendCertsFromPEM([]byte(caPEM)) {
			return nil, fmt.Errorf("CCE Endpoint CA 证书无效，请使用 PEM 格式")
		}
	}
	client := kubeHTTPClient(t)
	client.Timeout = 10 * time.Second
	cceClient := &CCEClient{
		endpoint:      u,
		projectID:     projectID,
		region:        region,
		domainID:      domainID,
		authAlgorithm: algo,
		ak:            ak,
		sk:            sk,
		http:          client,
	}
	if opts.NegotiatedV11 {
		cceClient.negotiatedV11.Store(true)
	}
	return cceClient, nil
}

func httpsOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("地址必须是 HTTPS 主机，可带端口")
	}
	host, port := strings.ToLower(strings.TrimSuffix(u.Hostname(), ".")), u.Port()
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	} else if !validCCEDNS(host) {
		return nil, fmt.Errorf("主机名无效")
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n <= 0 || n > 65535 {
			return nil, fmt.Errorf("端口无效")
		}
		if n == 443 {
			port = ""
		} else {
			port = strconv.Itoa(n)
		}
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return &url.URL{Scheme: "https", Host: host}, nil
}

func validCCEDNS(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !cceLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (c *CCEClient) Endpoint() string        { return c.endpoint.String() }
func (c *CCEClient) Region() string          { return c.region }
func (c *CCEClient) NegotiatedV11() bool     { return c.negotiatedV11.Load() }
func (c *CCEClient) SetNegotiatedV11(v bool) { c.negotiatedV11.Store(v) }

func (c *CCEClient) CloseIdleConnections() {
	if c != nil && c.http != nil {
		c.http.CloseIdleConnections()
	}
}

func (c *CCEClient) clustersPath() string { return "/api/v3/projects/" + c.projectID + "/clusters" }

func (c *CCEClient) Discover(ctx context.Context) ([]CCECluster, error) {
	var result struct {
		Items []cceClusterRaw `json:"items"`
	}
	if err := c.call(ctx, http.MethodGet, c.clustersPath(), nil, &result); err != nil {
		return nil, err
	}
	items := make([]CCECluster, 0, len(result.Items))
	invalidCount := 0
	for _, item := range result.Items {
		cluster, ok := item.toCluster()
		if !ok {
			invalidCount++
			continue
		}
		items = append(items, cluster)
	}
	if len(result.Items) > 0 && len(items) == 0 && invalidCount > 0 {
		return nil, fmt.Errorf("CCE 云 API 返回了无效的集群元数据")
	}
	return items, nil
}

func (c *CCEClient) GetCluster(ctx context.Context, id string) (CCECluster, error) {
	if !cceID.MatchString(id) {
		return CCECluster{}, fmt.Errorf("CCE 集群 ID 无效")
	}
	var raw cceClusterRaw
	if err := c.call(ctx, http.MethodGet, c.clustersPath()+"/"+url.PathEscape(id), nil, &raw); err != nil {
		return CCECluster{}, err
	}
	cluster, ok := raw.toCluster()
	if !ok {
		return CCECluster{}, fmt.Errorf("CCE 云 API 返回了无效的集群元数据")
	}
	return cluster, nil
}

func (c *CCEClient) FindCluster(ctx context.Context, id string) (CCECluster, error) {
	if !cceID.MatchString(id) {
		return CCECluster{}, fmt.Errorf("请先从 CCE 项目中选择一个集群")
	}
	items, err := c.Discover(ctx)
	if err != nil {
		return CCECluster{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return CCECluster{}, fmt.Errorf("在此 CCE 项目中找不到所选集群")
}

func (c *CCEClient) Gateway(clusterID string) (*KubeClient, error) {
	id := strings.ToLower(strings.TrimSpace(clusterID))
	host := c.endpoint.Hostname()
	if !cceLabel.MatchString(id) || net.ParseIP(host) != nil || !validCCEDNS(id+"."+host) {
		return nil, fmt.Errorf("网关接入需要支持集群子域名的 CCE Endpoint 和集群 ID")
	}
	u := *c.endpoint
	u.Host = id + "." + c.endpoint.Host
	client := *c.http
	client.Timeout = 30 * time.Second
	projectID := c.projectID
	domainID := c.domainID
	signReq := func(req *http.Request, payload []byte, at time.Time, useV11 bool) error {
		if req.URL.Scheme != "https" || req.Host != u.Host {
			return fmt.Errorf("CCE 网关请求与固定集群地址不匹配")
		}
		if projectID != "" && req.Header.Get("X-Project-Id") == "" {
			req.Header.Set("X-Project-Id", projectID)
		}
		if domainID != "" && req.Header.Get("X-Domain-Id") == "" {
			req.Header.Set("X-Domain-Id", domainID)
		}
		return signCCERequestWithMode(req, payload, at, c.ak, c.sk, c.region, "cce", useV11)
	}
	kc := &KubeClient{URL: u.String(), HTTP: &client, sign: func(req *http.Request, payload []byte, at time.Time) error {
		useV11 := c.authAlgorithm == cceAuthV11 || (c.authAlgorithm == cceAuthAuto && c.negotiatedV11.Load())
		return signReq(req, payload, at, useV11)
	}}
	if c.authAlgorithm == cceAuthAuto && c.region != "" {
		kc.retrySign = func(req *http.Request, payload []byte, at time.Time) (bool, error) {
			if c.negotiatedV11.Load() {
				return false, nil
			}
			return true, signReq(req, payload, at, true)
		}
		kc.onRetrySuccess = func() {
			c.negotiatedV11.Store(true)
		}
	}
	return kc, nil
}

func (c *CCEClient) PrivateServer(ctx context.Context, clusterID string) (string, error) {
	if !cceID.MatchString(clusterID) {
		return "", fmt.Errorf("CCE 集群 ID 无效")
	}
	var result struct {
		Status struct {
			PrivateEndpoint string `json:"privateEndpoint"`
		} `json:"status"`
	}
	err := c.call(ctx, http.MethodGet, c.clustersPath()+"/"+url.PathEscape(clusterID)+"/openapi", nil, &result)
	if err == nil {
		if server, parseErr := httpsOrigin(result.Status.PrivateEndpoint); parseErr == nil {
			return server.String(), nil
		}
	}
	// Fallback to GET /api/v3/projects/{project_id}/clusters/{cluster_id} status.endpoints[Internal] per CCE 25.3.0-HCS §4.2.2
	var kubeErr *KubeError
	if err == nil || (errors.As(err, &kubeErr) && (kubeErr.Status == http.StatusNotFound || kubeErr.Status == http.StatusMethodNotAllowed)) {
		if cluster, getErr := c.GetCluster(ctx, clusterID); getErr == nil && cluster.InternalEndpoint != "" {
			return cluster.InternalEndpoint, nil
		}
	}
	if err != nil {
		return "", err
	}
	return "", fmt.Errorf("CCE 云 API 未提供有效的集群私网地址")
}

type CCECertificate struct {
	Server    string    `json:"server"`
	CA        string    `json:"ca"`
	Cert      string    `json:"cert"`
	Key       string    `json:"key"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (cert CCECertificate) Client(skipTLSVerify bool) (*KubeClient, error) {
	return NewKubeClient(cert.Server, store.Row{"ca_pem": cert.CA, "client_cert_pem": cert.Cert, "client_key_pem": cert.Key,
		"insecure_skip_tls_verify": skipTLSVerify})
}

func parsePEMCertFingerprints(pemData string) map[[32]byte]bool {
	out := map[[32]byte]bool{}
	rest := []byte(pemData)
	for len(rest) > 0 {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type == "CERTIFICATE" && len(block.Bytes) > 0 {
			out[sha256.Sum256(block.Bytes)] = true
		}
	}
	return out
}

func (cert CCECertificate) SameTrustAs(original CCECertificate) bool {
	if cert.Server != original.Server {
		return false
	}
	current, previous := x509.NewCertPool(), x509.NewCertPool()
	if !current.AppendCertsFromPEM([]byte(cert.CA)) || !previous.AppendCertsFromPEM([]byte(original.CA)) {
		return false
	}
	if current.Equal(previous) {
		return true
	}
	// Support zero-downtime CA rotation where the renewed CA bundle retains the prior root CA alongside the new CA.
	curSet, prevSet := parsePEMCertFingerprints(cert.CA), parsePEMCertFingerprints(original.CA)
	for fp := range prevSet {
		if curSet[fp] {
			return true
		}
	}
	return false
}

func (c *CCEClient) IssueCertificate(ctx context.Context, clusterID, privateServer string, days int) (CCECertificate, error) {
	if !cceID.MatchString(clusterID) || (days != -1 && (days < 1 || days > 1827)) {
		return CCECertificate{}, fmt.Errorf("CCE 集群 ID 或证书有效期无效（有效范围 1–1827 天，或 -1 表示最长 5 年）")
	}
	var raw json.RawMessage
	payload, err := json.Marshal(struct {
		Duration int `json:"duration"`
	}{days})
	if err != nil {
		return CCECertificate{}, err
	}
	if err := c.call(ctx, http.MethodPost, c.clustersPath()+"/"+url.PathEscape(clusterID)+"/clustercert", payload, &raw); err != nil {
		return CCECertificate{}, err
	}
	server, auth, credential, err := parseKubeconfig(string(raw), "internal")
	if err != nil || auth != "client_cert" || store.Bool(credential["insecure_skip_tls_verify"]) || store.String(credential["ca_pem"]) == "" {
		return CCECertificate{}, fmt.Errorf("CCE 证书缺少可验证的 internal 上下文、CA 或客户端凭据")
	}
	u, err := httpsOrigin(server)
	if err != nil || u.String() != privateServer {
		return CCECertificate{}, fmt.Errorf("CCE 证书的 internal 地址与云侧私网地址不一致")
	}
	cert := CCECertificate{Server: privateServer, CA: store.String(credential["ca_pem"]), Cert: store.String(credential["client_cert_pem"]), Key: store.String(credential["client_key_pem"])}
	pair, err := tls.X509KeyPair([]byte(cert.Cert), []byte(cert.Key))
	if err != nil {
		return CCECertificate{}, fmt.Errorf("CCE 客户端证书或私钥无效")
	}
	leaf := pair.Leaf
	if leaf == nil && len(pair.Certificate) > 0 {
		leaf, err = x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return CCECertificate{}, fmt.Errorf("CCE 客户端证书解析失败")
		}
	}
	now := time.Now()
	const clockSkew = 5 * time.Minute
	if leaf == nil || now.Add(clockSkew).Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return CCECertificate{}, fmt.Errorf("CCE 客户端证书无效或不在有效期内")
	}
	cert.ExpiresAt = leaf.NotAfter.UTC()
	return cert, nil
}

func cceErrorHint(code string) string {
	switch {
	case code == "APIGW.0301":
		return "AK/SK 签名校验失败，请核对 AK/SK、区域 Region、签名算法、服务器时钟偏差与 Endpoint"
	case code == "APIGW.0302" || code == "APIGW.0303" || code == "APIGW.0305":
		return "IAM 认证或权限不足，请检查项目 ID、区域 Region 与访问密钥权限"
	case code == "APIGW.0308":
		return "触发 API 网关流控，请稍后重试"
	case code == "CCE.01400001":
		return "请求参数格式无效，请检查项目 ID、集群 ID 与证书有效期"
	case code == "CCE.01400003":
		return "当前账号缺少 CCE 集群访问或证书签发权限"
	case code == "CCE.01400005" || code == "CCE.01404001":
		return "目标 CCE 集群不存在或当前状态不可用"
	case code == "CCE.01401001" || code == "CCE.02401001" || code == "CCE.03401001":
		return "CCE 认证失败，请核对 AK/SK、区域 Region 与签名算法"
	case code == "CCE.01403001" || code == "CCE.02403001" || code == "CCE.03403001":
		return "CCE 拒绝访问（Forbidden），请检查区域 Region、项目 ID（须为该 Region 下的项目 ID）、签名算法与账号的 CCE 权限（如 cce:cluster:list）"
	default:
		return ""
	}
}

func (c *CCEClient) doSignedRequest(ctx context.Context, method, path string, payload []byte, useV11 bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint.String()+path, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("CCE 云 API 请求无效")
	}
	req.Header.Set("Content-Type", "application/json")
	if c.projectID != "" {
		req.Header.Set("X-Project-Id", c.projectID)
	}
	if c.domainID != "" {
		req.Header.Set("X-Domain-Id", c.domainID)
	}
	if err := signCCERequestWithMode(req, payload, time.Now(), c.ak, c.sk, c.region, "cce", useV11); err != nil {
		return nil, err
	}
	return c.http.Do(req)
}

func parseCCEErrorBody(errBody []byte) (code, message string) {
	var meta struct {
		ErrorCode    string `json:"errorCode"`
		ErrorCodeAlt string `json:"error_code"`
		ErrorMessage string `json:"errorMessage"`
		ErrorMsgAlt  string `json:"error_msg"`
		Message      string `json:"message"`
	}
	if json.Unmarshal(errBody, &meta) != nil {
		return "", ""
	}
	rawCode := strings.TrimSpace(meta.ErrorCode)
	if rawCode == "" {
		rawCode = strings.TrimSpace(meta.ErrorCodeAlt)
	}
	if cceErrorCode.MatchString(rawCode) {
		code = rawCode
	}
	for _, candidate := range []string{meta.ErrorMessage, meta.ErrorMsgAlt, meta.Message} {
		candidate = strings.TrimSpace(candidate)
		if candidate != "" {
			if len(candidate) > 240 {
				candidate = candidate[:240] + "…"
			}
			message = candidate
			break
		}
	}
	return code, message
}

func (c *CCEClient) call(ctx context.Context, method, path string, payload []byte, target any) error {
	useV11 := c.authAlgorithm == cceAuthV11 || (c.authAlgorithm == cceAuthAuto && c.negotiatedV11.Load())
	res, err := c.doSignedRequest(ctx, method, path, payload, useV11)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var timed net.Error
		if errors.As(err, &timed) && timed.Timeout() {
			slog.Warn("CCE 云 API 请求超时", "method", method, "endpoint", c.endpoint.Host, "region", c.region, "path", path)
			return fmt.Errorf("CCE 云 API 请求超时: %w", context.DeadlineExceeded)
		}
		slog.Warn("CCE 云 API 连接失败", "method", method, "endpoint", c.endpoint.Host, "region", c.region, "path", path, "error", err)
		return fmt.Errorf("CCE 云 API 连接失败，请检查 Endpoint、CA 和网络")
	}
	if (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden) && c.authAlgorithm == cceAuthAuto && !useV11 && c.region != "" {
		firstStatus := res.StatusCode
		firstBody, _ := io.ReadAll(io.LimitReader(res.Body, 16<<10))
		res.Body.Close()
		retryRes, retryErr := c.doSignedRequest(ctx, method, path, payload, true)
		if retryErr == nil && retryRes.StatusCode >= 200 && retryRes.StatusCode < 300 {
			c.negotiatedV11.Store(true)
			res = retryRes
		} else {
			retryCode, retryMsg := "", ""
			retryStatus := 0
			if retryErr == nil {
				retryStatus = retryRes.StatusCode
				retryBody, _ := io.ReadAll(io.LimitReader(retryRes.Body, 16<<10))
				retryRes.Body.Close()
				retryCode, retryMsg = parseCCEErrorBody(retryBody)
			}
			firstCode, firstMsg := parseCCEErrorBody(firstBody)
			slog.Warn("CCE 云 API 自动切换 V11 派生签名仍失败", "method", method, "endpoint", c.endpoint.Host, "region", c.region, "path", path,
				"sdk_status", firstStatus, "sdk_error_code", firstCode, "sdk_error_message", firstMsg,
				"v11_status", retryStatus, "v11_error_code", retryCode, "v11_error_message", retryMsg)
			status, code := firstStatus, firstCode
			if code == "" && retryCode != "" {
				status, code = retryStatus, retryCode
			}
			return cceHTTPError(status, code)
		}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(res.Body, 16<<10))
		code, upstreamMsg := parseCCEErrorBody(errBody)
		algo := "SDK-HMAC-SHA256"
		if useV11 || c.negotiatedV11.Load() {
			algo = "V11-HMAC-SHA256"
		}
		slog.Warn("CCE 云 API 返回异常状态", "method", method, "endpoint", c.endpoint.Host, "region", c.region, "auth_algorithm", algo, "path", path, "status", res.StatusCode, "error_code", code, "error_message", upstreamMsg)
		return cceHTTPError(res.StatusCode, code)
	}
	const maxResponseSize = 8 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseSize+1))
	if err != nil || len(body) > maxResponseSize || json.Unmarshal(body, target) != nil {
		return fmt.Errorf("CCE 云 API 响应格式无效或超过大小限制")
	}
	return nil
}

func cceHTTPError(status int, code string) error {
	msg := fmt.Sprintf("CCE 云 API 返回 HTTP %d，请检查项目、区域、集群及 AK/SK 权限", status)
	if code != "" {
		if hint := cceErrorHint(code); hint != "" {
			msg = fmt.Sprintf("CCE 云 API 返回 HTTP %d（%s）：%s", status, code, hint)
		} else {
			msg = fmt.Sprintf("CCE 云 API 返回 HTTP %d（错误码 %s），请检查项目、区域、集群及 AK/SK 权限", status, code)
		}
	}
	return &KubeError{Status: status, Message: msg}
}

func cceEscape(value string) string { return strings.ReplaceAll(url.QueryEscape(value), "+", "%20") }

func parseRawQueryPreservingPlus(rawQuery string) (url.Values, error) {
	if rawQuery == "" {
		return url.Values{}, nil
	}
	values := url.Values{}
	for _, part := range strings.Split(rawQuery, "&") {
		if part == "" {
			continue
		}
		rawKey, rawVal, _ := strings.Cut(part, "=")
		key, err := url.PathUnescape(rawKey)
		if err != nil {
			return nil, err
		}
		val, err := url.PathUnescape(rawVal)
		if err != nil {
			return nil, err
		}
		values.Add(key, val)
	}
	return values, nil
}

func signCCERequest(req *http.Request, payload []byte, at time.Time, ak, sk string) error {
	return signCCERequestWithMode(req, payload, at, ak, sk, "", "cce", false)
}

func signCCERequestV11(req *http.Request, payload []byte, at time.Time, ak, sk, region, service string) error {
	return signCCERequestWithMode(req, payload, at, ak, sk, region, service, true)
}

func signCCERequestWithMode(req *http.Request, payload []byte, at time.Time, ak, sk, region, service string, v11 bool) error {
	parts := strings.Split(req.URL.EscapedPath(), "/")
	for i, part := range parts {
		value, err := url.PathUnescape(part)
		if err != nil {
			return fmt.Errorf("CCE 请求路径无效")
		}
		parts[i] = cceEscape(value)
	}
	path := strings.Join(parts, "/")
	if !strings.HasSuffix(path, "/") {
		path += "/"
	}
	query, err := parseRawQueryPreservingPlus(req.URL.RawQuery)
	if err != nil {
		return fmt.Errorf("CCE 请求查询参数无效")
	}
	keys := make([]string, 0, len(query))
	for key := range query {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var pairs []string
	for _, key := range keys {
		values := query[key]
		sort.Strings(values)
		for _, value := range values {
			pairs = append(pairs, cceEscape(key)+"="+cceEscape(value))
		}
	}
	date := at.UTC().Format(cceDateFormat)
	req.Header.Set("X-Sdk-Date", date)
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	headerVals := map[string]string{
		"host":       strings.TrimSpace(host),
		"x-sdk-date": date,
	}
	if ct := strings.TrimSpace(req.Header.Get("Content-Type")); ct != "" {
		headerVals["content-type"] = ct
	}
	if pid := strings.TrimSpace(req.Header.Get("X-Project-Id")); pid != "" {
		headerVals["x-project-id"] = pid
	}
	if did := strings.TrimSpace(req.Header.Get("X-Domain-Id")); did != "" {
		headerVals["x-domain-id"] = did
	}
	headerNames := make([]string, 0, len(headerVals))
	for k := range headerVals {
		headerNames = append(headerNames, k)
	}
	sort.Strings(headerNames)
	var headersBuilder strings.Builder
	for _, k := range headerNames {
		headersBuilder.WriteString(k)
		headersBuilder.WriteByte(':')
		headersBuilder.WriteString(headerVals[k])
		headersBuilder.WriteByte('\n')
	}
	signed := strings.Join(headerNames, ";")
	bodyHash := sha256.Sum256(payload)
	canonical := strings.Join([]string{req.Method, path, strings.Join(pairs, "&"), headersBuilder.String(), signed, hex.EncodeToString(bodyHash[:])}, "\n")
	canonicalHash := sha256.Sum256([]byte(canonical))
	canonicalHashHex := hex.EncodeToString(canonicalHash[:])
	if v11 {
		if region == "" {
			return fmt.Errorf("V11 派生签名缺少区域 Region")
		}
		if service == "" {
			service = "cce"
		}
		const algorithm = "V11-HMAC-SHA256"
		info := at.UTC().Format(cceDerivedDateFormat) + "/" + region + "/" + service
		reader := hkdf.New(sha256.New, []byte(sk), []byte(ak), []byte(info))
		var derived [32]byte
		if _, err := io.ReadFull(reader, derived[:]); err != nil {
			return fmt.Errorf("CCE 派生签名密钥计算失败")
		}
		derKeyHex := hex.EncodeToString(derived[:])
		mac := hmac.New(sha256.New, []byte(derKeyHex))
		mac.Write([]byte(algorithm + "\n" + date + "\n" + info + "\n" + canonicalHashHex))
		req.Header.Set("Authorization", algorithm+" Credential="+ak+"/"+info+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(mac.Sum(nil)))
		return nil
	}
	const algorithm = "SDK-HMAC-SHA256"
	mac := hmac.New(sha256.New, []byte(sk))
	mac.Write([]byte(algorithm + "\n" + date + "\n" + canonicalHashHex))
	req.Header.Set("Authorization", algorithm+" Access="+ak+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(mac.Sum(nil)))
	return nil
}
