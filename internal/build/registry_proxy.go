package build

import (
	"net/http"
	"net/url"
	"os"
	"strings"

	"golang.org/x/net/http/httpproxy"
)

// v2 httpx/urllib 优先小写变量，并使用 ALL_PROXY 作为协议代理的后备。
// 每个配置客户端保存自己的环境快照，避免 http.ProxyFromEnvironment 的进程级缓存。
func registryProxyFromEnvironment() func(*http.Request) (*url.URL, error) {
	env := func(key string) string {
		if value, ok := os.LookupEnv(strings.ToLower(key)); ok {
			return value
		}
		return os.Getenv(key)
	}
	httpProxy, httpsProxy, allProxy := env("HTTP_PROXY"), env("HTTPS_PROXY"), env("ALL_PROXY")
	if os.Getenv("REQUEST_METHOD") != "" {
		httpProxy = os.Getenv("http_proxy")
	}
	if httpProxy == "" {
		httpProxy = allProxy
	}
	if httpsProxy == "" {
		httpsProxy = allProxy
	}
	noProxy := env("NO_PROXY")
	proxy := (&httpproxy.Config{HTTPProxy: httpProxy, HTTPSProxy: httpsProxy, NoProxy: noProxy}).ProxyFunc()
	return func(req *http.Request) (*url.URL, error) {
		u, err := proxy(req.URL)
		if trace := requestRegistryTrace(req.Context()); trace != nil {
			mode, phase := "direct", ""
			if u != nil {
				mode = "proxy"
				if req.URL.Scheme == "https" {
					phase = "代理 CONNECT"
				}
			}
			trace.mu.Lock()
			trace.proxyConnect = u != nil && req.URL.Scheme == "https"
			trace.mu.Unlock()
			trace.event(phase, "proxy_selected", false, "connection_mode", mode,
				"proxy_url", trace.scrub(registryLogSafeURL(u)), "proxy_configured", httpProxy != "" || httpsProxy != "",
				"no_proxy_configured", noProxy != "", "error", trace.errorText(err))
		}
		return u, err
	}
}
