package delivery

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"swr.local/swr-builder/internal/store"
)

var metricNames = []struct {
	key, name string
	pods      bool
}{
	{"cpu", "cpu", false},
	{"memory", "memory", false},
	{"jvmMemory", "jvm_memory", true},
	{"qps", "http_requests_per_second", true},
	{"businessCustomMax", "business_custom_metrics_max", true},
	{"businessCustomRate", "business_custom_metrics_rate", true},
}

var namedProbePort = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,13}[a-z0-9])?$`)

func hpaMetrics(h store.Row) ([]any, error) {
	fields := store.Object(h["metrics"])
	out := []any{}
	for _, m := range metricNames {
		v := store.Object(fields[m.key])
		on := store.Bool(v["enabled"])
		if m.key == "cpu" && v["enabled"] == nil {
			on = true
		}
		if !on {
			continue
		}
		target := v["target"]
		if target == nil && m.key == "cpu" {
			target = h["cpu_utilization"]
		}
		if m.pods {
			q := store.String(target)
			number := strings.TrimRight(q, "mKiMGTPE")
			if !quantity.MatchString(q) || strings.Trim(number, "0.") == "" {
				return nil, fmt.Errorf("%s 指标阈值无效", m.key)
			}
			out = append(out, store.Row{"type": "Pods", "pods": store.Row{"metric": store.Row{"name": m.name}, "target": store.Row{"type": "AverageValue", "averageValue": q}}})
		} else {
			n, err := strconv.ParseInt(store.String(target), 10, 32)
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("%s 利用率必须大于零", m.key)
			}
			out = append(out, store.Row{"type": "Resource", "resource": store.Row{"name": m.name, "target": store.Row{"type": "Utilization", "averageUtilization": n}}})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("请至少启用一项 HPA 指标")
	}
	return out, nil
}
func parseProbePort(kind string, raw any) (any, error) {
	portValue := store.String(raw)
	if n, err := strconv.Atoi(portValue); err == nil && n > 0 && n <= 65535 {
		return n, nil
	}
	if namedProbePort.MatchString(portValue) && strings.ContainsAny(portValue, "abcdefghijklmnopqrstuvwxyz") {
		return portValue, nil
	}
	return nil, fmt.Errorf("%s 端口无效", kind)
}

// renderProbes keeps the earlier timings for existing units. A standard-layout unit follows the standard deployment
// template:
// startup every 6 s (15 failures), readiness every 15 s and liveness every 30 s (3 failures), 5 s timeout, one
// success; an HTTP probe without an explicit scheme follows TLS_ENABLE.
func renderProbes(spec, container store.Row, tls, standard bool) error {
	base := store.Object(spec["probe"])
	overrides := store.Object(spec["probes"])
	for _, kind := range []string{"startupProbe", "readinessProbe", "livenessProbe"} {
		p := Merge(base, store.Object(overrides[kind]))
		if p["type"] == "none" {
			continue
		}
		out := store.Row{}
		switch p["type"] {
		case "http":
			port, err := parseProbePort(kind, p["port"])
			if err != nil {
				return err
			}
			if !strings.HasPrefix(store.String(p["path"]), "/") {
				return fmt.Errorf("探针 HTTP 路径无效")
			}
			scheme := store.String(p["scheme"])
			if scheme == "" {
				scheme = "HTTP"
				if standard && tls {
					scheme = "HTTPS"
				}
			}
			if scheme != "HTTP" && scheme != "HTTPS" {
				return fmt.Errorf("探针 HTTP 协议无效")
			}
			out["httpGet"] = store.Row{"path": p["path"], "scheme": scheme, "port": port}
		case "tcp":
			port, err := parseProbePort(kind, p["port"])
			if err != nil {
				return err
			}
			out["tcpSocket"] = store.Row{"port": port}
		case "exec":
			cmd := store.Strings(p["command"])
			if len(cmd) == 0 {
				return fmt.Errorf("%s exec 探针缺少命令", kind)
			}
			args := make([]any, 0, len(cmd))
			for _, part := range cmd {
				args = append(args, part)
			}
			out["exec"] = store.Row{"command": args}
		default:
			return fmt.Errorf("探针类型无效")
		}
		period, threshold := 15, 3
		if kind == "startupProbe" {
			period, threshold = 6, 30
			if standard {
				threshold = 15
			}
		}
		if standard && kind == "livenessProbe" {
			period = 30
		}
		out["periodSeconds"] = period
		out["timeoutSeconds"] = 5
		out["failureThreshold"] = threshold
		if standard {
			out["successThreshold"] = 1
		}
		for _, k := range []string{"periodSeconds", "timeoutSeconds", "failureThreshold", "initialDelaySeconds", "successThreshold"} {
			if p[k] != nil {
				n, err := strconv.ParseInt(store.String(p[k]), 10, 32)
				if err != nil || n < 0 || n == 0 && k != "initialDelaySeconds" || k == "successThreshold" && kind != "readinessProbe" && n != 1 {
					return fmt.Errorf("%s 的 %s 无效", kind, k)
				}
				out[k] = n
			}
		}
		container[kind] = out
	}
	return nil
}
func RolloutReady(live store.Row) bool {
	meta, status, spec := store.Object(live["metadata"]), store.Object(live["status"]), store.Object(live["spec"])
	if store.Int(status["observedGeneration"]) < store.Int(meta["generation"]) {
		return false
	}
	if live["kind"] == "DaemonSet" {
		want := store.Int(status["desiredNumberScheduled"])
		return want > 0 && store.Int(status["updatedNumberScheduled"]) == want &&
			store.Int(status["numberReady"]) == want &&
			store.Int(status["numberAvailable"]) == want &&
			store.Int(status["numberUnavailable"]) == 0 &&
			store.Int(status["numberMisscheduled"]) == 0
	}
	want := int64(1)
	if spec["replicas"] != nil {
		want = store.Int(spec["replicas"])
	}
	updated := store.Int(status["updatedReplicas"])
	if status["readyReplicas"] != nil && store.Int(status["readyReplicas"]) < want {
		return false
	}
	return updated >= want && store.Int(status["availableReplicas"]) >= want && store.Int(status["replicas"]) <= updated
}

// RolloutFailure 检测工作负载是否已进入终态失败条件（如 ProgressDeadlineExceeded / ReplicaFailure），避免空等 10 分钟超时。
func RolloutFailure(live store.Row) string {
	meta, status := store.Object(live["metadata"]), store.Object(live["status"])
	if store.Int(status["observedGeneration"]) < store.Int(meta["generation"]) {
		return ""
	}
	for _, raw := range store.Array(status["conditions"]) {
		c := store.Object(raw)
		typ := store.String(c["type"])
		st := store.String(c["status"])
		reason := store.String(c["reason"])
		msg := strings.TrimSpace(store.String(c["message"]))
		if typ == "Progressing" && st == "False" && reason == "ProgressDeadlineExceeded" {
			if msg != "" {
				return "工作负载滚动进度超时（ProgressDeadlineExceeded）：" + msg
			}
			return "工作负载滚动进度超时（ProgressDeadlineExceeded），请检查镜像拉取、事件和健康检查"
		}
		if typ == "ReplicaFailure" && st == "True" {
			if msg != "" {
				return "工作负载副本创建失败（ReplicaFailure）：" + msg
			}
			return "工作负载副本创建失败（ReplicaFailure），请检查配额、权限或 Pod 配置"
		}
	}
	// A DaemonSet that matches no node never becomes ready; say so instead of waiting for the timeout.
	if live["kind"] == "DaemonSet" && status["desiredNumberScheduled"] != nil && store.Int(status["desiredNumberScheduled"]) == 0 {
		return "DaemonSet 没有可调度的节点，请检查节点选择器、节点池与污点容忍"
	}
	return ""
}

// RolloutSummary describes a workload's rollout progress for logs and timeout messages.
func RolloutSummary(live store.Row) string {
	status, spec := store.Object(live["status"]), store.Object(live["spec"])
	if live["kind"] == "DaemonSet" {
		return fmt.Sprintf("期望 %d，已更新 %d，就绪 %d，可用 %d", store.Int(status["desiredNumberScheduled"]), store.Int(status["updatedNumberScheduled"]),
			store.Int(status["numberReady"]), store.Int(status["numberAvailable"]))
	}
	want := int64(1)
	if spec["replicas"] != nil {
		want = store.Int(spec["replicas"])
	}
	return fmt.Sprintf("期望 %d，已更新 %d，就绪 %d，可用 %d", want, store.Int(status["updatedReplicas"]), store.Int(status["readyReplicas"]), store.Int(status["availableReplicas"]))
}

// Check the advertised metric names. A new workload may have no Pod samples yet.
func (k *KubeClient) CheckMetrics(ctx context.Context, hpa store.Row) error {
	wanted := map[string][]string{}
	for _, raw := range store.Array(store.Object(hpa["spec"])["metrics"]) {
		r := store.Object(raw)
		switch r["type"] {
		case "Resource":
			wanted["metrics.k8s.io"] = []string{"pods"}
		case "Pods":
			name := store.String(store.Object(store.Object(r["pods"])["metric"])["name"])
			wanted["custom.metrics.k8s.io"] = append(wanted["custom.metrics.k8s.io"], "pods/"+name)
		}
	}
	for group, names := range wanted {
		g, err := k.Do(ctx, "GET", "/apis/"+group, nil)
		if err != nil {
			return fmt.Errorf("指标接口 %s 不可用: %w", group, err)
		}
		version := store.String(store.Object(g["preferredVersion"])["groupVersion"])
		if !strings.HasPrefix(version, group+"/") {
			return fmt.Errorf("指标接口 %s 未声明版本", group)
		}
		res, err := k.Do(ctx, "GET", "/apis/"+version, nil)
		if err != nil {
			return err
		}
		available := map[string]bool{}
		for _, raw := range store.Array(res["resources"]) {
			available[store.String(store.Object(raw)["name"])] = true
		}
		for _, n := range names {
			if !available[n] {
				return fmt.Errorf("集群没有提供指标 %s/%s", group, n)
			}
		}
	}
	return nil
}
