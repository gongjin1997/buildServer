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
	"errors"
	"fmt"
	"io"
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
	cceID    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	cceLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	cceKey   = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{1,256}$`)
)

type CCEClient struct {
	endpoint  *url.URL
	projectID string
	ak, sk    string
	http      *http.Client
}

type CCECluster struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Phase   string `json:"phase,omitempty"`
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
		Items []struct {
			Metadata struct{ UID, Name, Alias string }
			Spec     struct{ Version string }
			Status   struct{ Phase string }
		}
	}
	if err := c.call(ctx, http.MethodGet, c.clustersPath(), nil, &result); err != nil {
		return nil, err
	}
	items := make([]CCECluster, 0, len(result.Items))
	for _, item := range result.Items {
		name := item.Metadata.Name
		if name == "" {
			name = item.Metadata.Alias
		}
		if !cceID.MatchString(item.Metadata.UID) || name == "" {
			return nil, fmt.Errorf("CCE 云 API 返回了无效的集群元数据")
		}
		items = append(items, CCECluster{ID: item.Metadata.UID, Name: name, Version: item.Spec.Version, Phase: item.Status.Phase})
	}
	return items, nil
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
	host := c.endpoint.Hostname()
	if !cceLabel.MatchString(clusterID) || net.ParseIP(host) != nil || !validCCEDNS(clusterID+"."+host) {
		return nil, fmt.Errorf("网关接入需要支持集群子域名的 CCE Endpoint 和集群 ID")
	}
	u := *c.endpoint
	u.Host = clusterID + "." + c.endpoint.Host
	client := *c.http
	client.Timeout = 30 * time.Second
	return &KubeClient{URL: u.String(), HTTP: &client, sign: func(req *http.Request, payload []byte, at time.Time) error {
		if req.URL.Scheme != "https" || req.Host != u.Host {
			return fmt.Errorf("CCE 网关请求与固定集群地址不匹配")
		}
		return signCCERequest(req, payload, at, c.ak, c.sk)
	}}, nil
}

func (c *CCEClient) PrivateServer(ctx context.Context, clusterID string) (string, error) {
	if !cceID.MatchString(clusterID) {
		return "", fmt.Errorf("CCE 集群 ID 无效")
	}
	var result struct {
		Status struct{ PrivateEndpoint string }
	}
	if err := c.call(ctx, http.MethodGet, c.clustersPath()+"/"+clusterID+"/openapi", nil, &result); err != nil {
		return "", err
	}
	server, err := httpsOrigin(result.Status.PrivateEndpoint)
	if err != nil {
		return "", fmt.Errorf("CCE 云 API 未提供有效的集群私网地址")
	}
	return server.String(), nil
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

func (cert CCECertificate) SameTrustAs(original CCECertificate) bool {
	current, previous := x509.NewCertPool(), x509.NewCertPool()
	return cert.Server == original.Server && current.AppendCertsFromPEM([]byte(cert.CA)) && previous.AppendCertsFromPEM([]byte(original.CA)) && current.Equal(previous)
}

func (c *CCEClient) IssueCertificate(ctx context.Context, clusterID, privateServer string, days int) (CCECertificate, error) {
	if !cceID.MatchString(clusterID) || days < 1 || days > 1827 {
		return CCECertificate{}, fmt.Errorf("CCE 集群 ID 或证书有效期无效")
	}
	var raw json.RawMessage
	payload, err := json.Marshal(struct {
		Duration int `json:"duration"`
	}{days})
	if err != nil {
		return CCECertificate{}, err
	}
	if err := c.call(ctx, http.MethodPost, c.clustersPath()+"/"+clusterID+"/clustercert", payload, &raw); err != nil {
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
	if err != nil || pair.Leaf == nil || time.Now().Before(pair.Leaf.NotBefore) || !time.Now().Before(pair.Leaf.NotAfter) {
		return CCECertificate{}, fmt.Errorf("CCE 客户端证书无效或不在有效期内")
	}
	cert.ExpiresAt = pair.Leaf.NotAfter.UTC()
	return cert, nil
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
			return fmt.Errorf("CCE 云 API 请求超时: %w", context.DeadlineExceeded)
		}
		return fmt.Errorf("CCE 云 API 连接失败，请检查 Endpoint、CA 和网络")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		return &KubeError{Status: res.StatusCode, Message: fmt.Sprintf("CCE 云 API 返回 HTTP %d，请检查项目、集群及 AK/SK 权限", res.StatusCode)}
	}
	const maxResponseSize = 8 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseSize+1))
	if err != nil || len(body) > maxResponseSize || json.Unmarshal(body, target) != nil {
		return fmt.Errorf("CCE 云 API 响应格式无效或超过大小限制")
	}
	return nil
}

func cceEscape(value string) string { return strings.ReplaceAll(url.QueryEscape(value), "+", "%20") }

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
	query, err := url.ParseQuery(req.URL.RawQuery)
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
	const signed = "content-type;host;x-sdk-date"
	headers := "content-type:" + strings.TrimSpace(req.Header.Get("Content-Type")) + "\nhost:" + req.Host + "\nx-sdk-date:" + date + "\n"
	bodyHash := sha256.Sum256(payload)
	canonical := strings.Join([]string{req.Method, path, strings.Join(pairs, "&"), headers, signed, hex.EncodeToString(bodyHash[:])}, "\n")
	canonicalHash := sha256.Sum256([]byte(canonical))
	mac := hmac.New(sha256.New, []byte(sk))
	mac.Write([]byte(algorithm + "\n" + date + "\n" + hex.EncodeToString(canonicalHash[:])))
	req.Header.Set("Authorization", algorithm+" Access="+ak+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(mac.Sum(nil)))
	return nil
}
