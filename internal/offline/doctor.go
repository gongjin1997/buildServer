package offline

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn, fail
	Detail string `json:"detail"`
	Hint   string `json:"hint,omitempty"`
}

type DoctorReport struct {
	OS     string        `json:"os"`
	Arch   string        `json:"arch"`
	OK     bool          `json:"ok"`
	Checks []DoctorCheck `json:"checks"`
}

// Doctor inspects the local host's Docker engine, daemon configuration, and optional registry TLS/SAN compatibility.
func Doctor(ctx context.Context, registryRaw string) DoctorReport {
	report := DoctorReport{
		OS:   runtime.GOOS,
		Arch: runtime.GOARCH,
		OK:   true,
	}
	add := func(c DoctorCheck) {
		if c.Status == "fail" {
			report.OK = false
		}
		report.Checks = append(report.Checks, c)
	}

	// 1. Check Docker Engine availability & version.
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	out, err := exec.CommandContext(dctx, "docker", "version", "--format", "{{.Server.Version}}|{{.Server.Arch}}").CombinedOutput()
	cancel()
	if err != nil {
		add(DoctorCheck{
			Name:   "docker_daemon",
			Status: "fail",
			Detail: "无法连接本机 Docker daemon: " + strings.TrimSpace(string(out)),
			Hint:   "请确认 docker.service 已启动且当前用户有权访问 /var/run/docker.sock",
		})
	} else {
		parts := strings.SplitN(strings.TrimSpace(string(out)), "|", 2)
		ver := parts[0]
		arch := ""
		if len(parts) > 1 {
			arch = parts[1]
		}
		add(DoctorCheck{
			Name:   "docker_daemon",
			Status: "ok",
			Detail: fmt.Sprintf("Docker Server %s (%s)", ver, arch),
		})
	}

	// 2. Inspect /etc/docker/daemon.json for log rotation and insecure-registries.
	var insecureRegistries []string
	if raw, err := os.ReadFile("/etc/docker/daemon.json"); err == nil {
		var cfg map[string]any
		if json.Unmarshal(raw, &cfg) == nil {
			if list, ok := cfg["insecure-registries"].([]any); ok {
				for _, item := range list {
					if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
						insecureRegistries = append(insecureRegistries, strings.TrimSpace(s))
					}
				}
			}
			hasLogOpts := cfg["log-opts"] != nil
			status := "ok"
			hint := ""
			if !hasLogOpts {
				status = "warn"
				hint = `建议在 /etc/docker/daemon.json 配置 "log-opts": {"max-size": "50m", "max-file": "5"} 防止容器日志占满磁盘`
			}
			add(DoctorCheck{
				Name:   "docker_daemon_json",
				Status: status,
				Detail: fmt.Sprintf("已读取 /etc/docker/daemon.json（insecure-registries=%d, log-opts=%v）", len(insecureRegistries), hasLogOpts),
				Hint:   hint,
			})
		} else {
			add(DoctorCheck{
				Name:   "docker_daemon_json",
				Status: "fail",
				Detail: "/etc/docker/daemon.json 不是有效 JSON",
				Hint:   "请修正 /etc/docker/daemon.json 后重载 Docker",
			})
		}
	} else if os.IsNotExist(err) {
		add(DoctorCheck{
			Name:   "docker_daemon_json",
			Status: "warn",
			Detail: "/etc/docker/daemon.json 不存在",
			Hint:   `建议创建 /etc/docker/daemon.json 配置日志轮转（max-size/max-file）及必要的私有仓库策略`,
		})
	}

	// 3. Check /etc/docker/certs.d.
	if entries, err := os.ReadDir("/etc/docker/certs.d"); err == nil && len(entries) > 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		add(DoctorCheck{
			Name:   "docker_certs_d",
			Status: "ok",
			Detail: fmt.Sprintf("/etc/docker/certs.d 已配置 %d 个目录：%s", len(names), strings.Join(names, ", ")),
		})
	} else {
		add(DoctorCheck{
			Name:   "docker_certs_d",
			Status: "ok",
			Detail: "/etc/docker/certs.d 未配置自定义仓库证书",
		})
	}

	// 4. Optional target registry DNS & TLS SAN inspection.
	if strings.TrimSpace(registryRaw) != "" {
		inspectRegistry(ctx, registryRaw, insecureRegistries, add)
	}
	return report
}

func inspectRegistry(ctx context.Context, raw string, insecureRegistries []string, add func(DoctorCheck)) {
	target := strings.TrimSpace(raw)
	if !strings.Contains(target, "://") {
		target = "https://" + target
	}
	u, err := url.Parse(target)
	if err != nil || u.Hostname() == "" {
		add(DoctorCheck{Name: "registry_url", Status: "fail", Detail: "仓库地址格式无效: " + raw})
		return
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if u.Scheme == "http" {
			port = "80"
		} else {
			port = "443"
		}
	}
	hostPort := net.JoinHostPort(host, port)
	registryKey := host
	if u.Port() != "" {
		registryKey = hostPort
	}

	dnsCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	addrs, dnsErr := net.DefaultResolver.LookupHost(dnsCtx, host)
	cancel()
	if dnsErr != nil {
		add(DoctorCheck{
			Name:   "registry_dns",
			Status: "fail",
			Detail: fmt.Sprintf("域名 %s 解析失败: %v", host, dnsErr),
			Hint:   "请检查宿主机与容器的 /etc/resolv.conf 和 /etc/hosts 配置",
		})
		return
	}
	add(DoctorCheck{
		Name:   "registry_dns",
		Status: "ok",
		Detail: fmt.Sprintf("%s -> %s", host, strings.Join(addrs, ", ")),
	})

	if u.Scheme == "http" {
		dialer := &net.Dialer{Timeout: 5 * time.Second}
		conn, derr := dialer.DialContext(ctx, "tcp", hostPort)
		if derr != nil {
			add(DoctorCheck{Name: "registry_tcp", Status: "fail", Detail: fmt.Sprintf("TCP %s 连接失败: %v", hostPort, derr)})
			return
		}
		_ = conn.Close()
		add(DoctorCheck{Name: "registry_tcp", Status: "ok", Detail: fmt.Sprintf("TCP %s 连通（明文 HTTP）", hostPort)})
		return
	}

	// Probe TLS leaf certificate metadata first (even if self-signed or lacking SANs).
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	probeConn, probeErr := tls.DialWithDialer(dialer, "tcp", hostPort, &tls.Config{
		ServerName:         host,
		InsecureSkipVerify: true, //nolint:gosec // Diagnostic cert inspection only; verified dial runs right below.
	})
	if probeErr != nil {
		add(DoctorCheck{
			Name:   "registry_tls_handshake",
			Status: "fail",
			Detail: fmt.Sprintf("TLS 连接 %s 失败: %v", hostPort, probeErr),
			Hint:   "请检查防火墙、端口及协议（是否实际为 HTTP 端口）",
		})
		return
	}
	state := probeConn.ConnectionState()
	_ = probeConn.Close()

	var leafSANCount int
	if len(state.PeerCertificates) > 0 {
		leaf := state.PeerCertificates[0]
		leafSANCount = len(leaf.DNSNames) + len(leaf.IPAddresses)
		if leafSANCount == 0 {
			inInsecure := false
			for _, entry := range insecureRegistries {
				if strings.EqualFold(entry, host) || strings.EqualFold(entry, registryKey) {
					inInsecure = true
					break
				}
			}
			status := "fail"
			hint := fmt.Sprintf(`服务端证书（CN=%s）缺少 SAN（Subject Alternative Names），Go/Docker/BuildKit 即使配置 /etc/docker/certs.d CA 仍会拒绝校验证书。请在 /etc/docker/daemon.json 中添加 "insecure-registries": ["%s"] 并重启 Docker，同时在平台仓库连接中勾选「跳过证书校验」。`, leaf.Subject.CommonName, registryKey)
			if inInsecure {
				status = "warn"
				hint = fmt.Sprintf("服务端证书缺少 SAN（CN=%s），当前 daemon.json 已将 %s 加入 insecure-registries。", leaf.Subject.CommonName, registryKey)
			}
			add(DoctorCheck{
				Name:   "registry_tls_san",
				Status: status,
				Detail: fmt.Sprintf("证书 CN=%s, Issuer=%s, DNSNames=[], NotAfter=%s", leaf.Subject.CommonName, leaf.Issuer.CommonName, leaf.NotAfter.UTC().Format(time.RFC3339)),
				Hint:   hint,
			})
		} else {
			add(DoctorCheck{
				Name:   "registry_tls_san",
				Status: "ok",
				Detail: fmt.Sprintf("证书 CN=%s, DNSNames=%v, NotAfter=%s", leaf.Subject.CommonName, leaf.DNSNames, leaf.NotAfter.UTC().Format(time.RFC3339)),
			})
		}
	}

	// Verified TLS dial against system trust store.
	vConn, vErr := tls.DialWithDialer(dialer, "tcp", hostPort, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	if vErr != nil {
		certDir := filepath.Join("/etc/docker/certs.d", registryKey)
		hint := fmt.Sprintf("请将仓库 CA 证书放入 %s/ca.crt（Docker/BuildKit）并在平台仓库连接中上传 CA PEM", certDir)
		if leafSANCount == 0 {
			hint = fmt.Sprintf(`由于证书缺少 SAN，仅放 ca.crt 无效；请配置 /etc/docker/daemon.json 的 "insecure-registries": ["%s"]`, registryKey)
		}
		add(DoctorCheck{
			Name:   "registry_tls_verify",
			Status: "warn",
			Detail: fmt.Sprintf("系统 CA 校验未通过: %v", vErr),
			Hint:   hint,
		})
	} else {
		_ = vConn.Close()
		add(DoctorCheck{Name: "registry_tls_verify", Status: "ok", Detail: "系统 CA 证书校验通过"})
	}
}
