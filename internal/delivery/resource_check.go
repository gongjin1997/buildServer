package delivery

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"swr.local/swr-builder/internal/store"
)

var errBlockedEndpoint = errors.New("禁止探测本机回环、链路本地或元数据地址")

var _, huaweiMetadataCIDR, _ = net.ParseCIDR("100.125.0.0/16")

func checkEndpointIPAllowed(rawAddr string) error {
	host, _, err := net.SplitHostPort(rawAddr)
	if err != nil {
		return err
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return nil
	}
	allowLoopback := strings.EqualFold(strings.TrimSpace(os.Getenv("SWR_ALLOW_LOOPBACK_CHECK")), "true")
	if (!allowLoopback && ip.IsLoopback()) || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || (huaweiMetadataCIDR != nil && huaweiMetadataCIDR.Contains(ip)) {
		return errBlockedEndpoint
	}
	return nil
}

// Only registered resource attributes are used as check targets.
var endpointFields = map[string]struct {
	field, fallback, port string
}{
	"etcd":          {"endpoints", "urls", "2379"},
	"swr":           {"server", "", "443"},
	"gauss_cluster": {"servers", "", "5432"},
	"gauss_db":      {"host", "servers", "5432"},
	"redis":         {"host", "servers", "6379"},
	// MQS addresses carry their port (IP 或域名:端口); nameserver is the field of MQS resources saved before 2026-12-07.
	"mqs":           {"servers", "nameserver", ""},
	"obs":           {"endpoint", "", "443"},
	"config_center": {"url", "", "443"},
	"iam_endpoint":  {"endpoint", "", "443"},
	"endpoint":      {"url", "", "443"},
	"log_manager":   {"endpoint", "", "443"},
}

func HasEndpointCheck(kind string) bool { _, ok := endpointFields[kind]; return ok }
func CheckEndpoint(ctx context.Context, kind string, attributes store.Row) error {
	field, ok := endpointFields[kind]
	if !ok {
		return fmt.Errorf("资源类型没有服务端点")
	}
	rawVal := store.String(attributes[field.field])
	if strings.TrimSpace(rawVal) == "" && field.fallback != "" {
		rawVal = store.String(attributes[field.fallback])
	}
	values := strings.FieldsFunc(rawVal, func(c rune) bool { return c == ',' || c == ';' || c == ' ' || c == '\n' })
	if len(values) == 0 {
		return fmt.Errorf("登记的服务端点为空")
	}
	if len(values) > 8 {
		values = values[:8]
	}
	defaultPort := field.port
	if v := store.Int(attributes["port"]); v > 0 {
		defaultPort = strconv.FormatInt(v, 10)
	}
	dialer := net.Dialer{
		Timeout: 3 * time.Second,
		Control: func(_, addr string, _ syscall.RawConn) error {
			return checkEndpointIPAllowed(addr)
		},
	}
	// Every registered endpoint must answer. They are dialed four at a time within one overall 8-second limit.
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	addresses := make([]string, len(values))
	for index, rawTarget := range values {
		target := rawTarget
		port := defaultPort
		if strings.Contains(target, "://") {
			u, e := url.Parse(target)
			if e != nil || u.Hostname() == "" {
				return fmt.Errorf("服务端点格式无效")
			}
			target = u.Hostname()
			if u.Port() != "" {
				port = u.Port()
			} else if u.Scheme == "http" {
				port = "80"
			}
		} else if h, p, e := net.SplitHostPort(target); e == nil {
			target, port = h, p
		}
		if port == "" {
			return fmt.Errorf("第 %d 个服务端点缺少端口", index+1)
		}
		addresses[index] = net.JoinHostPort(strings.Trim(target, "[]"), port)
	}
	failures := make([]error, len(addresses))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for index, address := range addresses {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			conn, e := dialer.DialContext(ctx, "tcp", address)
			if e != nil {
				failures[index] = e
				return
			}
			_ = conn.Close()
		})
	}
	wg.Wait()
	for index, e := range failures {
		if e == nil {
			continue
		}
		if errors.Is(e, errBlockedEndpoint) {
			return errBlockedEndpoint
		}
		// Name the endpoint by position only: the message must not confirm which address answered.
		if len(values) > 1 {
			return fmt.Errorf("登记的第 %d 个 TCP 端点未连通", index+1)
		}
		return fmt.Errorf("登记的 TCP 端点未连通")
	}
	return nil
}

// EndpointDialControl applies the endpoint check's address rules (no loopback, link-local, multicast, unspecified
// or cloud-internal service addresses) to any dial.
func EndpointDialControl(_, address string, _ syscall.RawConn) error {
	return checkEndpointIPAllowed(address)
}
