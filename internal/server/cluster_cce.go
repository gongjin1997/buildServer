package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

const (
	clusterGeneric       = "generic"
	clusterCCE           = "cce"
	cceGateway           = "gateway"
	cceDirect            = "direct"
	clusterSkipTLSVerify = "insecure_skip_tls_verify"
	// Keep new connections usable for the full deployment worker timeout.
	cceCertificateRenewBefore = time.Hour
)

type cceConnection struct {
	Provider         string                  `json:"provider"`
	Mode             string                  `json:"access_mode"`
	Endpoint         string                  `json:"endpoint"`
	Region           string                  `json:"region,omitempty"`
	ProjectID        string                  `json:"project_id"`
	DomainID         string                  `json:"domain_id,omitempty"`
	AuthAlgorithm    string                  `json:"auth_algorithm,omitempty"`
	NegotiatedAuth   string                  `json:"negotiated_auth,omitempty"`
	ClusterID        string                  `json:"cluster_id"`
	AK               string                  `json:"ak"`
	SK               string                  `json:"sk"`
	EndpointCA       string                  `json:"endpoint_ca"`
	SkipTLSVerify    bool                    `json:"insecure_skip_tls_verify,omitempty"`
	K8sSkipTLSVerify *bool                   `json:"k8s_skip_tls_verify,omitempty"`
	CertDays         int                     `json:"cert_days"`
	Certificate      delivery.CCECertificate `json:"certificate"`
}

func (c cceConnection) effectiveK8sSkipTLS() bool {
	if c.K8sSkipTLSVerify != nil {
		return *c.K8sSkipTLSVerify
	}
	return c.SkipTLSVerify
}

func (c cceConnection) cloud() (*delivery.CCEClient, error) {
	return delivery.NewCCEClientWithOptions(c.Endpoint, c.ProjectID, c.AK, c.SK, c.EndpointCA, c.SkipTLSVerify, delivery.CCEClientOptions{
		Region:        c.Region,
		DomainID:      c.DomainID,
		AuthAlgorithm: c.AuthAlgorithm,
		NegotiatedV11: c.NegotiatedAuth == "v11",
	})
}

func skipClusterTLSVerify(m store.Row) (*bool, error) {
	value, provided := m[clusterSkipTLSVerify]
	if !provided {
		return nil, nil
	}
	skip, ok := value.(bool)
	if !ok {
		return nil, invalid("跳过证书校验必须为布尔值")
	}
	return &skip, nil
}

func (c cceConnection) targetDigest(server string) string {
	if c.Provider != clusterCCE {
		return ""
	}
	return store.Digest([]string{c.Endpoint, c.ProjectID, c.ClusterID, c.Mode, server})
}

func (s *Server) openClusterCredential(encrypted string) (store.Row, cceConnection, error) {
	if encrypted == "" {
		return nil, cceConnection{}, fail(400, "CLUSTER_UNCONFIGURED", "集群连接尚未配置，请平台管理员在「基础设施 → 集群」中填写连接凭据")
	}
	clear, err := s.Box.Decrypt(encrypted)
	if err != nil {
		return nil, cceConnection{}, err
	}
	fields := store.Object(clear)
	if fields["provider"] != clusterCCE {
		return fields, cceConnection{}, nil
	}
	var cce cceConnection
	if e := json.Unmarshal([]byte(clear), &cce); e != nil {
		return nil, cceConnection{}, invalid("已保存的 CCE 连接配置无效")
	}
	return nil, cce, nil
}

func (s *Server) priorCCE(old store.Row) (cceConnection, error) {
	if old["provider"] != clusterCCE {
		return cceConnection{}, nil
	}
	_, prior, err := s.openClusterCredential(store.String(old["credential_encrypted"]))
	return prior, err
}

func cceInput(m store.Row, prior cceConnection) (cceConnection, *delivery.CCEClient, error) {
	config := prior
	config.Provider = clusterCCE
	skip, err := skipClusterTLSVerify(m)
	if err != nil {
		return cceConnection{}, nil, err
	}
	if skip != nil {
		config.SkipTLSVerify = *skip
	}
	if v, present := m["k8s_skip_tls_verify"]; present {
		if v == nil {
			config.K8sSkipTLSVerify = nil
		} else if b, ok := v.(bool); ok {
			config.K8sSkipTLSVerify = &b
		} else {
			return cceConnection{}, nil, invalid("数据面跳过证书校验必须为布尔值")
		}
	}
	var ak, sk string
	for key, field := range map[string]*string{
		"cce_endpoint": &config.Endpoint, "cce_region": &config.Region, "cce_project_id": &config.ProjectID,
		"cce_domain_id": &config.DomainID, "cce_auth_algorithm": &config.AuthAlgorithm,
		"cce_endpoint_ca": &config.EndpointCA, "cce_ak": &ak, "cce_sk": &sk,
	} {
		if value, present := m[key]; present {
			v, ok := value.(string)
			if !ok {
				return cceConnection{}, nil, invalid("CCE 连接配置必须为文本")
			}
			*field = strings.TrimSpace(v)
		}
	}
	if (ak == "") != (sk == "") {
		return cceConnection{}, nil, invalid("请成对填写 CCE AK 和 SK")
	}
	if ak != "" {
		config.AK, config.SK = ak, sk
	}
	cloud, err := config.cloud()
	if err != nil {
		return cceConnection{}, nil, invalid(err.Error())
	}
	config.Endpoint = cloud.Endpoint()
	if config.Region == "" {
		config.Region = cloud.Region()
	}
	if config.AuthAlgorithm == "" {
		config.AuthAlgorithm = "auto"
	}
	if prior.Endpoint != "" && config.Endpoint != prior.Endpoint && ak == "" {
		return cceConnection{}, nil, invalid("更换 CCE Endpoint 时请重新填写 AK 和 SK")
	}
	return config, cloud, nil
}

func (s *Server) cceDiscovery(q *Request) (any, error) {
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	var prior cceConnection
	if id := store.Int(m["connection_id"]); id > 0 {
		old, err := s.get(q.Context(), "clusters", id)
		if err != nil {
			return nil, err
		}
		if base, ok := m["base_version"]; ok && store.Int(base) != store.Int(old["version"]) {
			return nil, conflict("集群已更新，请刷新后重试")
		}
		prior, err = s.priorCCE(old)
		if err != nil {
			return nil, err
		}
	}
	_, cloud, err := cceInput(m, prior)
	if err != nil {
		return nil, err
	}
	defer cloud.CloseIdleConnections()
	items, err := cloud.Discover(q.Context())
	if err != nil {
		return nil, fail(502, "CCE_DISCOVERY_FAILED", err.Error())
	}
	return store.Row{"items": items}, nil
}

func (s *Server) clusterConfiguration(ctx context.Context, m, old store.Row) (store.Row, error) {
	oldProvider, provider := store.String(old["provider"]), store.String(m["provider"])
	if provider == "" {
		provider = oldProvider
		if provider == "" {
			provider = clusterGeneric
		}
	}
	fields := store.Row{}
	switch provider {
	case clusterGeneric:
		if mode := store.String(m["access_mode"]); mode != "" && mode != "kubeconfig" {
			return nil, invalid("通用 Kubernetes 接入方式应为 kubeconfig")
		}
		if store.String(m["kubeconfig"]) == "" && oldProvider == clusterCCE {
			return nil, invalid("切换到通用 Kubernetes 时请填写 kubeconfig")
		}
		if err := s.clusterFields(m, old, fields); err != nil {
			return nil, err
		}
		if len(fields) == 0 {
			return fields, nil
		}
		fields["provider"], fields["access_mode"] = clusterGeneric, "kubeconfig"
		fields["cce_cluster_id"], fields["cce_cluster_name"], fields["cce_endpoint"], fields["cce_project_id"] = nil, nil, nil, nil
		fields["cce_endpoint_ca_set"], fields["credential_expires_at"], fields["cert_duration_days"] = false, nil, 30
	case clusterCCE:
		if store.String(m["kubeconfig"]) != "" {
			return nil, invalid("CCE 接入请填写云侧 AK 和 SK")
		}
		var err error
		fields, err = s.configureCCE(ctx, m, old)
		if err != nil || len(fields) == 0 {
			return fields, err
		}
	default:
		return nil, invalid("集群提供方无效")
	}
	fields["last_test_at"], fields["last_test_message"] = nil, ""
	return fields, nil
}

func (s *Server) configureCCE(ctx context.Context, m, old store.Row) (store.Row, error) {
	prior, err := s.priorCCE(old)
	if err != nil {
		return nil, err
	}
	config, cloud, err := cceInput(m, prior)
	if err != nil {
		return nil, err
	}
	defer cloud.CloseIdleConnections()
	if v, ok := m["access_mode"]; ok {
		config.Mode = store.String(v)
	}
	if config.Mode != cceDirect && config.Mode != cceGateway {
		return nil, invalid("请选择 CCE 网关接入或证书直连")
	}
	if v, ok := m["cce_cluster_id"]; ok {
		config.ClusterID = store.String(v)
	} else if config.Endpoint != prior.Endpoint || config.ProjectID != prior.ProjectID {
		return nil, invalid("请选择新 Endpoint 和项目中的 CCE 集群")
	}
	if config.ClusterID == "" {
		return nil, invalid("请先发现并选择 CCE 集群")
	}
	if config.CertDays == 0 {
		config.CertDays = 30
	}
	if v, ok := m["cert_duration_days"]; ok && config.Mode == cceDirect {
		if n := store.Int(v); n == -1 || (n >= 1 && n <= 1827) {
			config.CertDays = int(n)
		} else {
			return nil, invalid("CCE 证书有效期须为 1–1827 天（或 -1 表示最长 5 年）")
		}
	}
	if config.equals(prior) {
		return nil, nil
	}
	priorCopy := prior
	priorCopy.SkipTLSVerify = config.SkipTLSVerify
	priorCopy.K8sSkipTLSVerify = config.K8sSkipTLSVerify
	if config.equals(priorCopy) {
		credential, err := s.Box.Encrypt(store.JSON(config))
		return store.Row{"credential_encrypted": credential, "k8s_skip_tls_verify": config.K8sSkipTLSVerify, "status": "unverified"}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 16*time.Second)
	defer cancel()
	selected, err := cloud.FindCluster(ctx, config.ClusterID)
	if err != nil {
		return nil, fail(422, "CCE_CLUSTER_SELECTION_FAILED", err.Error())
	}
	if selected.Phase == "Deleting" || selected.Phase == "Error" || selected.Phase == "Unavailable" || selected.Phase == "Hibernation" {
		return nil, fail(422, "CCE_CLUSTER_UNAVAILABLE", fmt.Sprintf("所选 CCE 集群当前状态为 %s，无法接入", selected.Phase))
	}
	server, authType := "", "cce_ak_sk"
	var expiresAt any
	if config.Mode == cceGateway {
		client, err := cloud.Gateway(config.ClusterID)
		if err != nil {
			return nil, invalid(err.Error())
		}
		server = client.URL
		config.Certificate = delivery.CCECertificate{}
	} else {
		privateServer, err := cloud.PrivateServer(ctx, config.ClusterID)
		if err != nil {
			return nil, fail(422, "CCE_PRIVATE_ENDPOINT_FAILED", err.Error())
		}
		config.Certificate, err = cloud.IssueCertificate(ctx, config.ClusterID, privateServer, config.CertDays)
		if err != nil {
			return nil, fail(422, "CCE_CERTIFICATE_FAILED", err.Error())
		}
		server, authType, expiresAt = config.Certificate.Server, "cce_cert", config.Certificate.ExpiresAt
	}
	if cloud.NegotiatedV11() {
		config.NegotiatedAuth = "v11"
	} else if config.AuthAlgorithm == "sdk" {
		config.NegotiatedAuth = ""
	}
	credential, err := s.Box.Encrypt(store.JSON(config))
	if err != nil {
		return nil, err
	}
	return store.Row{
		"provider": clusterCCE, "access_mode": config.Mode, "cce_endpoint": config.Endpoint, "cce_project_id": config.ProjectID,
		"cce_cluster_id": config.ClusterID, "cce_cluster_name": selected.Name, "cce_endpoint_ca_set": config.EndpointCA != "",
		"cce_negotiated_auth": config.NegotiatedAuth, "k8s_skip_tls_verify": config.K8sSkipTLSVerify,
		"server": server, "auth_type": authType, "cert_duration_days": config.CertDays, "credential_expires_at": expiresAt,
		"credential_encrypted": credential, "status": "unverified",
	}, nil
}

func (s *Server) kubeForCluster(ctx context.Context, id int64) (*delivery.KubeClient, error) {
	r, err := s.get(ctx, "clusters", id)
	if err != nil {
		return nil, err
	}
	return s.kubeForClusterCredential(ctx, store.String(r["server"]), store.String(r["credential_encrypted"]), false)
}

func (s *Server) kubeForClusterCredential(ctx context.Context, server, encrypted string, genericOnly bool) (*delivery.KubeClient, error) {
	credential, cce, err := s.openClusterCredential(encrypted)
	if err != nil {
		return nil, err
	}
	if cce.Provider == "" {
		cacheKey := store.Digest([]string{"generic", server, encrypted})
		if cached := s.kubeClients.get(cacheKey); cached != nil {
			return cached, nil
		}
		client, err := delivery.NewKubeClient(server, credential)
		if err != nil {
			return nil, err
		}
		s.kubeClients.put(cacheKey, client)
		return client, nil
	}
	if genericOnly {
		return nil, conflict("历史任务缺少原始集群快照，请重新提交")
	}
	return s.kubeForCCE(ctx, server, encrypted, cce)
}

func (s *Server) kubeForCCE(ctx context.Context, server, key string, cce cceConnection) (*delivery.KubeClient, error) {
	switch cce.Mode {
	case cceGateway:
		cacheKey := store.Digest([]string{"cce_gateway", server, key})
		if cached := s.kubeClients.get(cacheKey); cached != nil {
			return cached, nil
		}
		cloud, err := cce.cloud()
		if err != nil {
			return nil, err
		}
		kube, err := cloud.Gateway(cce.ClusterID)
		if err != nil {
			cloud.CloseIdleConnections()
			return nil, err
		}
		if kube.URL != server {
			cloud.CloseIdleConnections()
			return nil, conflict("CCE 网关地址与固定集群不匹配")
		}
		kube.CCETarget = cce.targetDigest(server)
		s.kubeClients.put(cacheKey, kube)
		return kube, nil
	case cceDirect:
		if cce.Certificate.Server != server {
			return nil, conflict("CCE 证书地址与固定集群不匹配")
		}
		// Renewals are shared by every credential of the same cluster (the connection and the snapshots pinned by
		// earlier releases), and a certificate renewed before a restart is read back from the cluster record.
		identity := cce.targetDigest(server)
		s.cceCertificates.adopt(identity, s.persistedCCECertificate(ctx, cce, server))
		cert, renewed, err := s.cceCertificates.current(ctx, identity, cce)
		if err != nil {
			return nil, err
		}
		if renewed {
			s.persistRenewedCCECertificate(ctx, key, cce, cert)
		}
		k8sSkip := cce.effectiveK8sSkipTLS()
		cacheKey := store.Digest([]string{"cce_direct", server, key, cert.ExpiresAt.UTC().Format(time.RFC3339Nano), fmt.Sprint(k8sSkip)})
		if cached := s.kubeClients.get(cacheKey); cached != nil {
			return cached, nil
		}
		kube, err := cert.Client(k8sSkip)
		if err != nil {
			return nil, err
		}
		kube.CCETarget = cce.targetDigest(server)
		s.kubeClients.put(cacheKey, kube)
		return kube, nil
	default:
		return nil, invalid("已保存的 CCE 接入方式无效")
	}
}

func (c cceConnection) equals(other cceConnection) bool {
	if (c.K8sSkipTLSVerify == nil) != (other.K8sSkipTLSVerify == nil) {
		return false
	}
	if c.K8sSkipTLSVerify != nil && *c.K8sSkipTLSVerify != *other.K8sSkipTLSVerify {
		return false
	}
	a, b := c, other
	a.K8sSkipTLSVerify, b.K8sSkipTLSVerify = nil, nil
	return a == b
}

// persistedCCECertificate returns the certificate saved on the cluster record for the same CCE cluster and server
// and signed by the same CA, or a zero certificate.
func (s *Server) persistedCCECertificate(ctx context.Context, cce cceConnection, server string) delivery.CCECertificate {
	if s.DB == nil || s.DB.SQL == nil || cce.ClusterID == "" {
		return delivery.CCECertificate{}
	}
	rows, err := s.DB.Query(ctx, "SELECT credential_encrypted FROM clusters WHERE provider='cce' AND access_mode='direct' AND cce_cluster_id=$1 AND deleted_at IS NULL", cce.ClusterID)
	if err != nil {
		return delivery.CCECertificate{}
	}
	best := delivery.CCECertificate{}
	for _, r := range rows {
		_, saved, err := s.openClusterCredential(store.String(r["credential_encrypted"]))
		if err != nil || saved.Certificate.Server != server || saved.Certificate.CA != cce.Certificate.CA || saved.Endpoint != cce.Endpoint || saved.ProjectID != cce.ProjectID {
			continue
		}
		if saved.Certificate.ExpiresAt.After(best.ExpiresAt) {
			best = saved.Certificate
		}
	}
	return best
}

func (s *Server) persistRenewedCCECertificate(ctx context.Context, oldEncrypted string, cce cceConnection, cert delivery.CCECertificate) {
	if s.DB == nil || s.DB.SQL == nil || s.Box == nil || oldEncrypted == "" {
		return
	}
	updated := cce
	updated.Certificate = cert
	cipher, err := s.Box.Encrypt(store.JSON(updated))
	if err != nil {
		slog.Warn("加密续期后的 CCE 证书失败", "cluster_id", cce.ClusterID, "error", err)
		return
	}
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.DB.Tx(dbCtx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(dbCtx, "SELECT pg_advisory_xact_lock($1)", advisoryLockKey("cce:cert", cce.ClusterID)); err != nil {
			return err
		}
		_, err := tx.ExecContext(dbCtx, "UPDATE clusters SET credential_encrypted=$1,credential_expires_at=$2,updated_at=CURRENT_TIMESTAMP WHERE provider='cce' AND access_mode='direct' AND cce_cluster_id=$3 AND credential_encrypted=$4 AND deleted_at IS NULL", cipher, cert.ExpiresAt.UTC(), cce.ClusterID, oldEncrypted)
		return err
	}); err != nil {
		slog.Warn("持久化续期后的 CCE 证书失败", "cluster_id", cce.ClusterID, "error", err)
	}
}

type cceCertificateCache struct {
	mu           sync.Mutex
	certificates map[string]delivery.CCECertificate
	failUntil    map[string]time.Time
	refresh      singleflight.Group
}

func (cache *cceCertificateCache) current(ctx context.Context, key string, cce cceConnection) (delivery.CCECertificate, bool, error) {
	if cert := cache.valid(key, cce.Certificate); time.Until(cert.ExpiresAt) > cceCertificateRenewBefore {
		return cert, false, nil
	} else if time.Now().Before(cert.ExpiresAt) && cache.coolingDown(key) {
		return cert, false, nil
	}
	if err := ctx.Err(); err != nil {
		return delivery.CCECertificate{}, false, err
	}
	type renewOutcome struct {
		cert    delivery.CCECertificate
		renewed bool
	}
	result := cache.refresh.DoChan(key, func() (any, error) {
		cert := cache.valid(key, cce.Certificate)
		if time.Until(cert.ExpiresAt) > cceCertificateRenewBefore {
			return renewOutcome{cert: cert, renewed: false}, nil
		}
		if time.Now().Before(cert.ExpiresAt) && cache.coolingDown(key) {
			return renewOutcome{cert: cert, renewed: false}, nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		fresh, err := cce.renew(ctx)
		if err != nil {
			if time.Now().Before(cert.ExpiresAt) {
				cache.markFailed(key, time.Minute)
				return renewOutcome{cert: cert, renewed: false}, nil
			}
			return renewOutcome{}, err
		}
		cache.save(key, fresh)
		return renewOutcome{cert: fresh, renewed: true}, nil
	})
	select {
	case r := <-result:
		if r.Err != nil {
			return delivery.CCECertificate{}, false, r.Err
		}
		out := r.Val.(renewOutcome)
		return out.cert, out.renewed, nil
	case <-ctx.Done():
		return delivery.CCECertificate{}, false, ctx.Err()
	}
}

func (cache *cceCertificateCache) coolingDown(key string) bool {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	until, ok := cache.failUntil[key]
	return ok && time.Now().Before(until)
}

func (cache *cceCertificateCache) markFailed(key string, d time.Duration) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.failUntil == nil {
		cache.failUntil = map[string]time.Time{}
	}
	cache.failUntil[key] = time.Now().Add(d)
}

func (cache *cceCertificateCache) expiresAt(key string) (time.Time, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cert, ok := cache.certificates[key]
	if !ok || cert.ExpiresAt.IsZero() {
		return time.Time{}, false
	}
	return cert.ExpiresAt, true
}

func (cache *cceCertificateCache) valid(key string, original delivery.CCECertificate) delivery.CCECertificate {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cert := cache.certificates[key]; cert.ExpiresAt.After(original.ExpiresAt) {
		return cert
	}
	return original
}

// adopt keeps a known-good certificate (for example one persisted before a restart) when it outlives the cache.
func (cache *cceCertificateCache) adopt(key string, cert delivery.CCECertificate) {
	if cert.Cert == "" || !time.Now().Before(cert.ExpiresAt) {
		return
	}
	cache.mu.Lock()
	current := cache.certificates[key]
	cache.mu.Unlock()
	if cert.ExpiresAt.After(current.ExpiresAt) {
		cache.save(key, cert)
	}
}

func (cache *cceCertificateCache) save(key string, cert delivery.CCECertificate) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.certificates == nil {
		cache.certificates = map[string]delivery.CCECertificate{}
	}
	now := time.Now()
	oldestKey, oldest := "", time.Time{}
	for k, value := range cache.certificates {
		if !now.Before(value.ExpiresAt) {
			delete(cache.certificates, k)
		} else if oldest.IsZero() || value.ExpiresAt.Before(oldest) {
			oldestKey, oldest = k, value.ExpiresAt
		}
	}
	if len(cache.certificates) >= 256 && oldestKey != key {
		delete(cache.certificates, oldestKey)
	}
	cache.certificates[key] = cert
}

func (c cceConnection) renew(ctx context.Context) (delivery.CCECertificate, error) {
	cloud, err := c.cloud()
	if err != nil {
		return delivery.CCECertificate{}, err
	}
	defer cloud.CloseIdleConnections()
	server, err := cloud.PrivateServer(ctx, c.ClusterID)
	if err != nil {
		return delivery.CCECertificate{}, err
	}
	if server != c.Certificate.Server {
		return delivery.CCECertificate{}, conflict("CCE 私网地址已变更，固定目标的证书无法续期")
	}
	cert, err := cloud.IssueCertificate(ctx, c.ClusterID, server, c.CertDays)
	if err != nil {
		return delivery.CCECertificate{}, err
	}
	if !cert.SameTrustAs(c.Certificate) {
		return delivery.CCECertificate{}, conflict("CCE 集群 CA 已变更，固定目标的证书无法续期")
	}
	return cert, nil
}

func (s *Server) cceRoutes() {
	s.Handle(http.MethodPost, "/api/clusters/cce/discover", "cluster.manage", false, false, s.cceDiscovery)
}
