package ccebaseline

import (
	"net/url"
	"regexp"
	"strings"

	"swr.local/swr-builder/internal/delivery"
)

var sensitivePattern = regexp.MustCompile(`(?i)(password|passwd|pwd|secret|token|api[._-]?key|access[._-]?key|private[._-]?key|sign[._-]?key|credential|auth[._-]?key|keystore|truststore|master[._-]?key|encrypt[._-]?key|root[._-]?key|authorization|(^|[._-])(ak|sk)($|[._-]))`)
var credentialURL = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^/\s]*@`)
var credentialAssignment = regexp.MustCompile(`(?i)(password|passwd|pwd|secret|token|api[._-]?key|access[._-]?key|credential|authorization)\s*[=:]\s*[^\s&;]+`)
var bearer = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[a-z0-9+/_.=-]+`)

// 仅复制目录的 secret/key 元数据；不调用 delivery 的任何外部适配器。
var catalogSecrets = func() map[string]bool {
	out := map[string]bool{}
	add := func(key any, secret any) {
		if secret == true {
			if k, ok := key.(string); ok {
				out[strings.ToLower(k)] = true
			}
		}
	}
	for _, d := range delivery.EnvironmentCatalog {
		add(d["key"], d["secret"])
	}
	for _, d := range delivery.RetiredEnvironmentCatalog {
		add(d["key"], d["secret"])
	}
	for _, d := range delivery.RetiredAnalyticsCatalog {
		add(d["key"], d["secret"])
	}
	for _, d := range delivery.APSeedCatalog {
		add(d["key"], d["secret"])
	}
	return out
}()

func sensitiveKey(s string) bool {
	return catalogSecrets[strings.ToLower(s)] || sensitivePattern.MatchString(s)
}
func concealed(s string) bool {
	lower := strings.ToLower(s)
	for _, m := range []string{"隐藏", "已省略", "redacted", "<hidden>", "[hidden]", "***", "�"} {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}
func truncated(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, "截断") || strings.Contains(lower, "truncated")
}
func unsafeValue(s string) bool {
	if concealed(s) || credentialURL.MatchString(s) || credentialAssignment.MatchString(s) || bearer.MatchString(s) || strings.Contains(s, "-----BEGIN ") {
		return true
	}
	// 检查百分号编码的用户信息和查询凭据，避免 URL 转义绕过检查。
	if strings.Contains(s, "%") {
		if d, e := url.QueryUnescape(s); e == nil && d != s {
			return credentialURL.MatchString(d) || credentialAssignment.MatchString(d) || concealed(d)
		}
	}
	return false
}

func sanitizeField(f Field, forceSecret, incomplete bool) Field {
	f.Secret = forceSecret || (f.Category == CategoryRuntime && sensitiveKey(f.Key))
	if f.Value != nil && unsafeValue(*f.Value) {
		f.Secret = true
	}
	if f.Secret {
		f.Value = nil
		f.Pending = true
		if f.Category == CategoryRuntime {
			f.Kind = KindSecretEnv
		}
		f.Reason = "疑似敏感值或 Secret 引用；只保留键和来源"
	} else if incomplete || f.Value == nil || truncated(value(f)) {
		f.Value = nil
		f.Pending = true
		f.Reason = "来源缺失、被省略或截断"
	} else if strings.Contains(*f.Value, "${") || strings.Contains(*f.Value, "$(") {
		f.Pending = true
		f.Reason = "表达式的实际值无法由快照证明"
	}
	if strings.Contains(f.Key, "${") || strings.Contains(f.Key, "#{") {
		f.Pending = true
		if !f.Secret {
			f.Reason = "属性键含插值，不能直接写入配置目录；保留原键待确认"
		}
	}
	return f
}
func value(f Field) string {
	if f.Value == nil {
		return ""
	}
	return *f.Value
}

// Observed 必须用字段白名单重新构造，绝不递归复制输入对象。
func safeScalars(m object, allowed ...string) object {
	out := object{}
	for _, k := range allowed {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		s, ok := scalar(v)
		if ok && !unsafeValue(s) && !truncated(s) && !strings.Contains(s, "${") && !sensitiveKey(k) {
			out[k] = v
		}
	}
	return out
}
