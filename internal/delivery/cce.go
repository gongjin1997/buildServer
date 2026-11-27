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
	"time"

	"swr.local/swr-builder/internal/store"
)

const cceDateFormat = "20060102T150405Z"

var (
	cceID        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	cceLabel     = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	cceKey       = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{1,256}$`)
	cceErrorCode = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

type CCEClient struct {
	endpoint  *url.URL
	projectID string
	ak, sk    string
	http      *http.Client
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

func NewCCEClient(endpoint, projectID, ak, sk, caPEM string, skipTLSVerify bool) (*CCEClient, error) {
	u, err := httpsOrigin(endpoint)
	if err != nil {
		return nil, fmt.Errorf("CCE Endpoint 必须是 HTTPS 主机地址，可带端口")
	}
	if !cceID.MatchString(projectID) {
		return nil, fmt.Errorf("请填写有效的 CCE 项目 ID")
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
	return &CCEClient{endpoint: u, projectID: projectID, ak: ak, sk: sk, http: client}, nil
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

func (c *CCEClient) Endpoint() string { return c.endpoint.String() }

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
	return &KubeClient{URL: u.String(), HTTP: &client, sign: func(req *http.Request, payload []byte, at time.Time) error {
		if req.URL.Scheme != "https" || req.Host != u.Host {
			return fmt.Errorf("CCE 网关请求与固定集群地址不匹配")
		}
		if projectID != "" && req.Header.Get("X-Project-Id") == "" {
			req.Header.Set("X-Project-Id", projectID)
		}
		return signCCERequest(req, payload, at, c.ak, c.sk)
	}}, nil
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
		return "AK/SK 签名校验失败，请核对 AK/SK、服务器时钟偏差与 Endpoint"
	case code == "APIGW.0302" || code == "APIGW.0303" || code == "APIGW.0305":
		return "IAM 认证或权限不足，请检查项目 ID 与访问密钥权限"
	case code == "APIGW.0308":
		return "触发 API 网关流控，请稍后重试"
	case code == "CCE.01400001":
		return "请求参数格式无效，请检查项目 ID、集群 ID 与证书有效期"
	case code == "CCE.01400003":
		return "当前账号缺少 CCE 集群访问或证书签发权限"
	case code == "CCE.01400005":
		return "目标 CCE 集群不存在或当前状态不可用"
	default:
		return ""
	}
}

func (c *CCEClient) call(ctx context.Context, method, path string, payload []byte, target any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint.String()+path, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("CCE 云 API 请求无效")
	}
	req.Header.Set("Content-Type", "application/json")
	if err := signCCERequest(req, payload, time.Now(), c.ak, c.sk); err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var timed net.Error
		if errors.As(err, &timed) && timed.Timeout() {
			slog.Warn("CCE 云 API 请求超时", "method", method, "endpoint", c.endpoint.Host, "path", path)
			return fmt.Errorf("CCE 云 API 请求超时: %w", context.DeadlineExceeded)
		}
		slog.Warn("CCE 云 API 连接失败", "method", method, "endpoint", c.endpoint.Host, "path", path, "error", err)
		return fmt.Errorf("CCE 云 API 连接失败，请检查 Endpoint、CA 和网络")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(res.Body, 16<<10))
		var meta struct {
			ErrorCode    string `json:"errorCode"`
			ErrorCodeAlt string `json:"error_code"`
			ErrorMessage string `json:"errorMessage"`
			ErrorMsgAlt  string `json:"error_msg"`
		}
		code := ""
		if json.Unmarshal(errBody, &meta) == nil {
			rawCode := strings.TrimSpace(meta.ErrorCode)
			if rawCode == "" {
				rawCode = strings.TrimSpace(meta.ErrorCodeAlt)
			}
			if cceErrorCode.MatchString(rawCode) {
				code = rawCode
			}
		}
		slog.Warn("CCE 云 API 返回异常状态", "method", method, "endpoint", c.endpoint.Host, "path", path, "status", res.StatusCode, "error_code", code)
		msg := fmt.Sprintf("CCE 云 API 返回 HTTP %d，请检查项目、集群及 AK/SK 权限", res.StatusCode)
		if code != "" {
			if hint := cceErrorHint(code); hint != "" {
				msg = fmt.Sprintf("CCE 云 API 返回 HTTP %d（%s）：%s", res.StatusCode, code, hint)
			} else {
				msg = fmt.Sprintf("CCE 云 API 返回 HTTP %d（错误码 %s），请检查项目、集群及 AK/SK 权限", res.StatusCode, code)
			}
		}
		return &KubeError{Status: res.StatusCode, Message: msg}
	}
	const maxResponseSize = 8 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseSize+1))
	if err != nil || len(body) > maxResponseSize || json.Unmarshal(body, target) != nil {
		return fmt.Errorf("CCE 云 API 响应格式无效或超过大小限制")
	}
	return nil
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
	const algorithm = "SDK-HMAC-SHA256"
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
	mac := hmac.New(sha256.New, []byte(sk))
	mac.Write([]byte(algorithm + "\n" + date + "\n" + hex.EncodeToString(canonicalHash[:])))
	req.Header.Set("Authorization", algorithm+" Access="+ak+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(mac.Sum(nil)))
	return nil
}
