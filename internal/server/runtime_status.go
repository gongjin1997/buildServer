package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func runtimeReadError(label string, err error) error {
	var api *APIError
	var upstream *delivery.KubeError
	var network net.Error
	switch {
	case errors.As(err, &api):
		return api
	case errors.As(err, &upstream):
		if upstream.Status == 401 || upstream.Status == 403 {
			return fail(502, "RUNTIME_ACCESS_DENIED", "集群拒绝读取"+label+"，请核对集群连接凭据及该命名空间的读取权限")
		}
		return fail(502, "RUNTIME_UNAVAILABLE", fmt.Sprintf("读取%s时集群返回 HTTP %d", label, upstream.Status))
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout():
		return fail(504, "RUNTIME_TIMEOUT", "读取"+label+"超时，请检查集群连接后刷新")
	default:
		return fail(502, "RUNTIME_UNAVAILABLE", "无法读取"+label+"，请在基础设施中检查集群地址、证书和连接状态")
	}
}

func runtimeSelector(selector store.Row) string {
	var terms []string
	for key, value := range store.Object(selector["matchLabels"]) {
		terms = append(terms, key+"="+store.String(value))
	}
	for _, raw := range store.Array(selector["matchExpressions"]) {
		expr := store.Object(raw)
		key := store.String(expr["key"])
		if key == "" {
			return ""
		}
		switch op := store.String(expr["operator"]); op {
		case "In", "NotIn":
			values := store.Strings(expr["values"])
			if len(values) == 0 {
				return ""
			}
			terms = append(terms, key+" "+strings.ToLower(op)+" ("+strings.Join(values, ",")+")")
		case "Exists":
			terms = append(terms, key)
		case "DoesNotExist":
			terms = append(terms, "!"+key)
		default:
			return ""
		}
	}
	sort.Strings(terms)
	return strings.Join(terms, ",")
}
