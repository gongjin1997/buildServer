// Package config 读取配置与环境覆盖，不在日志中输出凭据。
package config

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"gopkg.in/yaml.v3"
	"log/slog"
	"math"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type RegistryConfig struct {
	TimeoutSeconds        float64 `yaml:"timeout"`
	MaskUsername          bool    `yaml:"-" json:",omitempty"`
	Server                string  `yaml:"server"`
	Organization          string  `yaml:"organization"`
	Username              string  `yaml:"username"`
	Password              string  `yaml:"password"`
	Insecure              bool    `yaml:"insecure"`
	InsecureSkipTLSVerify bool    `yaml:"insecure_skip_tls_verify"`
	CAPEM                 string  `yaml:"ca_pem"`
	AuthServer            string  `yaml:"auth_server"`
}

// RegistryLogin 可使用 Docker 登录口令，也可用 SWR AK/SK 在本地派生长期登录密钥。
func RegistryLogin(username, password, project, ak, sk string) (string, string, bool, error) {
	if password != "" || (ak == "" && sk == "") {
		return username, password, false, nil
	}
	if ak == "" || sk == "" {
		return "", "", false, fmt.Errorf("请同时填写 SWR AK 和 SK")
	}
	mac := hmac.New(sha256.New, []byte(sk))
	mac.Write([]byte(ak))
	if username == "" {
		username = ak
		if project != "" {
			username = project + "@" + ak
		}
	}
	return username, hex.EncodeToString(mac.Sum(nil)), username == ak, nil
}

func (r RegistryConfig) RequestTimeout() time.Duration {
	if r.TimeoutSeconds == 0 {
		return 30 * time.Second
	}
	return time.Duration(r.TimeoutSeconds * float64(time.Second))
}

func ValidRegistryTimeout(value float64) bool {
	return !math.IsNaN(value) && value >= 1 && value <= 300
}

type registryFileInputs struct {
	Address string `yaml:"address"`
	AK      string `yaml:"ak"`
	SK      string `yaml:"sk"`
	Project string `yaml:"project"`
	CAFile  string `yaml:"ca_file"`
}

type Config struct {
	Server struct {
		Host                    string `yaml:"host"`
		Port                    int    `yaml:"port"`
		SecureCookie            bool   `yaml:"secure_cookie"`
		AdminPassword           string `yaml:"admin_password"`
		SessionCookie           string `yaml:"session_cookie"`
		BootstrapPasswordCompat bool   `yaml:"bootstrap_password_compat"`
		// TrustedProxies lists reverse proxies (IP or CIDR) whose X-Forwarded-For names the real client.
		TrustedProxies []string `yaml:"trusted_proxies"`
	} `yaml:"server"`
	Database struct {
		URL      string `yaml:"url"`
		Driver   string `yaml:"driver"`
		PoolSize int    `yaml:"pool_size"`
	} `yaml:"database"`
	Registry RegistryConfig `yaml:"registry"`
	Build    struct {
		MaxConcurrent      int      `yaml:"max_concurrent"`
		MaxUploadMB        int64    `yaml:"max_upload_mb"`
		TimeoutSeconds     int      `yaml:"timeout_seconds"`
		DockerBinary       string   `yaml:"docker_binary"`
		MaxExtractMB       int64    `yaml:"max_extract_mb"`
		KeepContext        bool     `yaml:"keep_context"`
		CleanupLocalImages bool     `yaml:"cleanup_local_images"`
		ExtraBuildArgs     []string `yaml:"extra_build_args"`
		LogRetentionDays   int      `yaml:"log_retention_days"`
	} `yaml:"build"`
	Security struct {
		PasswordMinLength int `yaml:"password_min_length"`
		SessionHours      int `yaml:"session_hours"`
		RememberHours     int `yaml:"remember_hours"`
		// InitialPasswordHours bounds how long an issued initial password can still be used to sign in.
		InitialPasswordHours int `yaml:"initial_password_hours"`
		// AuditRetentionDays removes older audit records; 0 keeps everything, otherwise at least 180.
		AuditRetentionDays int `yaml:"audit_retention_days"`
		MaxLoginFailures   int `yaml:"max_login_failures"`
		LockMinutes        int `yaml:"lock_minutes"`
	} `yaml:"security"`
	General struct {
		SiteName      string `yaml:"site_name"`
		DeployEnabled bool   `yaml:"deploy_enabled"`
	} `yaml:"general"`
	DataDir string `yaml:"data_dir"`
	WebDir  string `yaml:"web_dir"`
	// SeedDir holds the site seed bundle applied to a new database; empty means <data_dir>/seed.
	SeedDir string `yaml:"seed_dir"`
}

func Load(path string) (Config, error) {
	var c Config
	c.Server.Host = "127.0.0.1"
	c.Server.Port = 12821
	c.Server.SessionCookie = "swr_v4_session"
	c.Database.Driver = "postgres"
	c.Database.PoolSize = 25
	c.Build.MaxConcurrent = 2
	c.Build.MaxUploadMB = 1024
	c.Build.TimeoutSeconds = 3600
	c.Build.DockerBinary = "docker"
	c.Build.MaxExtractMB = 4096
	c.Build.CleanupLocalImages = true
	c.Build.LogRetentionDays = 180
	c.Security.PasswordMinLength = 10
	c.Security.SessionHours = 8
	c.Security.RememberHours = 168
	c.Security.InitialPasswordHours = 72
	c.Security.MaxLoginFailures = 5
	c.Security.LockMinutes = 15
	c.General.SiteName = "SWR 镜像构建平台"
	c.General.DeployEnabled = true
	c.DataDir = "data"
	c.WebDir = "web/dist"
	var inputs struct {
		Registry registryFileInputs `yaml:"registry"`
	}
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return c, fmt.Errorf("读取配置失败: %w", err)
		}
		if err = yaml.Unmarshal(b, &inputs); err != nil {
			return c, fmt.Errorf("仓库配置格式无效")
		}
		if err = yaml.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("配置格式错误: %w", err)
		}
	}
	// v2 的 address 默认使用 HTTPS，insecure 表示仅跳过证书校验。v4 的 server 保留原有 HTTP 开关。
	yamlServer := strings.TrimSpace(c.Registry.Server)
	legacyAddress := yamlServer == "" && (inputs.Registry.Address != "" || os.Getenv("SWR_ADDRESS") != "")
	if legacyAddress {
		c.Registry.Server = inputs.Registry.Address
	}
	for key, dst := range map[string]*string{"SWR_ADDRESS": &c.Registry.Server, "SWR_ORGANIZATION": &c.Registry.Organization, "SWR_AK": &inputs.Registry.AK, "SWR_SK": &inputs.Registry.SK, "SWR_PROJECT": &inputs.Registry.Project, "BUILDER_DATABASE_URL": &c.Database.URL, "BUILDER_DATABASE_DRIVER": &c.Database.Driver, "BUILDER_DATA_DIR": &c.DataDir, "BUILDER_WEB_DIR": &c.WebDir, "BUILDER_SEED_DIR": &c.SeedDir, "BUILDER_HOST": &c.Server.Host, "BUILDER_ADMIN_PASSWORD": &c.Server.AdminPassword, "SWR_USERNAME": &c.Registry.Username, "SWR_PASSWORD": &c.Registry.Password} {
		if v, ok := os.LookupEnv(key); ok {
			*dst = v
		}
	}
	if legacyAddress {
		c.Registry.InsecureSkipTLSVerify = c.Registry.InsecureSkipTLSVerify || c.Registry.Insecure
		c.Registry.Insecure = strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Registry.Server)), "http://")
	}
	if v, ok := os.LookupEnv("BUILDER_SECURE_COOKIE"); ok && v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Server.SecureCookie = b
		} else {
			slog.Warn("BUILDER_SECURE_COOKIE 不是有效的布尔值，已忽略", "value", v)
		}
	}
	if c.Registry.TimeoutSeconds != 0 && !ValidRegistryTimeout(c.Registry.TimeoutSeconds) {
		return c, fmt.Errorf("仓库请求超时须为 1 到 300 秒")
	}
	if c.Registry.CAPEM == "" && inputs.Registry.CAFile != "" {
		name := inputs.Registry.CAFile
		if !filepath.IsAbs(name) {
			name = filepath.Join(filepath.Dir(path), name)
		}
		pem, err := os.ReadFile(name)
		if err != nil {
			return c, fmt.Errorf("无法读取仓库 CA 文件: %w", err)
		}
		c.Registry.CAPEM = string(pem)
	}
	var loginErr error
	c.Registry.Username, c.Registry.Password, c.Registry.MaskUsername, loginErr = RegistryLogin(c.Registry.Username, c.Registry.Password, inputs.Registry.Project, inputs.Registry.AK, inputs.Registry.SK)
	if loginErr != nil {
		return c, loginErr
	}
	if v := os.Getenv("BUILDER_PORT"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil {
			return c, fmt.Errorf("端口必须是整数")
		}
		c.Server.Port = n
	}
	if c.Database.URL == "" {
		return c, fmt.Errorf("请配置 database.url 或 BUILDER_DATABASE_URL")
	}
	if c.Server.Port < 1 || c.Server.Port > 65535 || c.Build.MaxConcurrent < 1 || c.Build.MaxUploadMB < 1 || c.Security.PasswordMinLength < 8 {
		return c, fmt.Errorf("端口、并发或安全配置无效")
	}
	if v := strings.TrimSpace(os.Getenv("BUILDER_TRUSTED_PROXIES")); v != "" {
		c.Server.TrustedProxies = strings.Split(v, ",")
	}
	if _, err := c.TrustedProxyNets(); err != nil {
		return c, err
	}
	normalizeSecurity(&c)
	if c.Security.AuditRetentionDays < 0 || (c.Security.AuditRetentionDays > 0 && c.Security.AuditRetentionDays < 180) {
		slog.Warn("审计保留期须为 0（不清理）或至少 180 天，已改为 180", "value", c.Security.AuditRetentionDays)
		c.Security.AuditRetentionDays = 180
	}
	abs, e := filepath.Abs(c.DataDir)
	if e != nil {
		return c, e
	}
	c.DataDir = abs
	if strings.TrimSpace(c.SeedDir) == "" {
		c.SeedDir = filepath.Join(c.DataDir, "seed")
	} else if c.SeedDir, e = filepath.Abs(c.SeedDir); e != nil {
		return c, e
	}
	return c, nil
}

var sessionCookieName = regexp.MustCompile(`^swr_v4_[A-Za-z0-9_]{1,40}$`)

// normalizeSecurity keeps a mistyped value from silently switching protection off: a zero lock window or
// failure limit disables login lockout, and a cookie outside the swr_v4_ namespace collides with v3 on the
// same host. Such values fall back to the defaults instead of stopping an upgraded instance from starting.
func normalizeSecurity(c *Config) {
	for _, f := range []struct {
		name     string
		value    *int
		min, max int
		fallback int
	}{
		{"security.session_hours", &c.Security.SessionHours, 1, 720, 8},
		{"security.remember_hours", &c.Security.RememberHours, 1, 720, 168},
		{"security.initial_password_hours", &c.Security.InitialPasswordHours, 1, 720, 72},
		{"security.max_login_failures", &c.Security.MaxLoginFailures, 1, 100, 5},
		{"security.lock_minutes", &c.Security.LockMinutes, 1, 1440, 15},
	} {
		if *f.value < f.min || *f.value > f.max {
			slog.Warn("安全配置超出范围，已改用默认值", "key", f.name, "value", *f.value, "default", f.fallback)
			*f.value = f.fallback
		}
	}
	if !sessionCookieName.MatchString(c.Server.SessionCookie) {
		slog.Warn("session_cookie 须以 swr_v4_ 开头，已改用默认名称", "value", c.Server.SessionCookie)
		c.Server.SessionCookie = "swr_v4_session"
	}
}

// LoadSource 不应用目标库的 BUILDER_* 覆盖，避免把迁移源误指向目标库。
func LoadSource(path string) (Config, error) {
	var c Config
	if path == "" {
		return c, fmt.Errorf("请指定 --source-config")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return c, e
	}
	if e = yaml.Unmarshal(b, &c); e != nil {
		return c, e
	}
	if value := os.Getenv("SWR_SOURCE_DATABASE_URL"); value != "" {
		c.Database.URL = value
	}
	if c.Database.URL == "" {
		return c, fmt.Errorf("源配置缺少数据库 URL")
	}
	if c.Database.Driver == "" {
		c.Database.Driver = "postgres"
	}
	if c.DataDir == "" {
		c.DataDir = "data"
	}
	if !filepath.IsAbs(c.DataDir) {
		c.DataDir = filepath.Join(filepath.Dir(path), c.DataDir)
	}
	return c, nil
}

// TrustedProxyNets parses server.trusted_proxies; a bare address is a single-host network.
func (c Config) TrustedProxyNets() ([]*net.IPNet, error) {
	var nets []*net.IPNet
	for _, raw := range c.Server.TrustedProxies {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if !strings.Contains(value, "/") {
			ip := net.ParseIP(value)
			if ip == nil {
				return nil, fmt.Errorf("server.trusted_proxies 含无效地址: %s", value)
			}
			bits := 128
			if ip.To4() != nil {
				ip, bits = ip.To4(), 32
			}
			nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, n, err := net.ParseCIDR(value)
		if err != nil {
			return nil, fmt.Errorf("server.trusted_proxies 含无效网段: %s", value)
		}
		nets = append(nets, n)
	}
	return nets, nil
}
