package ccebaseline

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/magiconair/properties"
)

var baseFiles = []string{"application.properties", "application-iac.properties", "iac.properties", "iac", "application-global.properties", "global.properties", "global"}
var customFiles = []string{"application-custom.properties", "custom.properties"}

func isPropertyFile(k string) bool {
	for _, f := range append(append([]string{}, baseFiles...), customFiles...) {
		if f == k {
			return true
		}
	}
	return false
}
func cmKeys(cm *configMap) []string {
	return unique(append(append([]string{}, cm.Keys...), keys(cm.Data)...))
}

func (a *analyzer) runtime(s *unitState, ns *namespace, w workload, c container, cms map[string]*configMap, secs map[string]*secret) {
	// 文件只按实际挂载关联；即便名字看起来像共享包，未引用的 CM 也不生效。
	selected := map[string]map[string]bool{}
	selectFiles := func(name string, only map[string]bool) {
		cm := cms[name]
		if cm == nil {
			s.incomplete = true
			a.warn(s.unit.Key + ": 缺少 " + source(ns.Name, "ConfigMap", name))
			return
		}
		if selected[name] == nil {
			selected[name] = map[string]bool{}
		}
		for _, f := range cmKeys(cm) {
			if isPropertyFile(f) && (only == nil || only[f]) {
				selected[name][f] = true
			}
		}
	}
	for _, r := range c.EnvFrom {
		if r.Kind == "ConfigMap" {
			if cm := cms[r.Name]; cm != nil {
				if subapp := cm.Data["pcloud_subapp_name"]; subapp != "" && subapp != w.Name {
					a.warn(s.unit.Key + ": " + source(ns.Name, "ConfigMap", cm.Name) + "#pcloud_subapp_name 与 workload.name 不一致；Unit 身份仅采用 workload 元数据")
				}
			} else {
				s.incomplete = true
				a.warn(s.unit.Key + ": 缺少 " + source(ns.Name, "ConfigMap", r.Name))
			}
		}
	}
	for _, mount := range c.VolumeMounts {
		for _, v := range w.Volumes {
			if str(v["name"]) != str(mount["name"]) {
				continue
			}
			name := str(v["source"])
			if str(v["type"]) == "ConfigMap" {
				if !identifier.MatchString(name) {
					a.err = fmt.Errorf("挂载 ConfigMap 名称无效")
					return
				}
				only, known := mountSelection(v, mount)
				if !known {
					s.incomplete = true
					a.warn(s.unit.Key + ": 动态 subPathExpr 无法确定 ConfigMap 文件")
				}
				selectFiles(name, only)
			} else if str(v["type"]) == "Secret" && identifier.MatchString(name) {
				s.unit.SecretRefs = append(s.unit.SecretRefs, source(ns.Name, "Secret", name))
				if sec := secs[name]; sec != nil && (sec.Type == "kubernetes.io/tls" || name == "certificate-secret") {
					s.unit.CertificateRefs = append(s.unit.CertificateRefs, source(ns.Name, "Secret", name))
				}
			}
		}
	}
	if secs["certificate-secret"] != nil {
		s.unit.CertificateRefs = append(s.unit.CertificateRefs, source(ns.Name, "Secret", "certificate-secret"))
	}
	for _, stage := range []struct {
		files  []string
		custom bool
	}{{baseFiles, false}, {customFiles, true}} {
		for _, file := range stage.files {
			for _, name := range keys(selected) {
				if !selected[name][file] {
					continue
				}
				cm := cms[name]
				src := source(ns.Name, "ConfigMap", name) + "#" + file
				pf := a.parseFile(cm, file, src)
				if pf.invalid || pf.incomplete {
					s.incomplete = true
				}
				for _, k := range keys(pf.values) {
					v := pf.values[k]
					a.add(s, k, CategoryRuntime, &v, src, false, pf.incomplete, !stage.custom, stage.custom)
				}
			}
		}
	}
	for _, r := range c.EnvFrom {
		if r.Kind == "Secret" {
			src := source(ns.Name, "Secret", r.Name)
			s.unit.SecretRefs = append(s.unit.SecretRefs, src)
			sec := secs[r.Name]
			if sec == nil {
				a.warn(s.unit.Key + ": Secret 元数据缺失：" + src)
				s.incomplete = true
				continue
			}
			if sec.KeyCount != nil && *sec.KeyCount != len(unique(sec.Keys)) {
				a.warn(src + ": Secret 键目录不完整")
				s.incomplete = true
			}
			for _, k := range unique(sec.Keys) {
				a.add(s, r.Prefix+k, CategoryRuntime, nil, src+"#"+k, true, false, false, false)
			}
			continue
		}
		cm := cms[r.Name]
		if cm == nil {
			continue
		}
		if cm.KeyCount != nil && *cm.KeyCount != len(cmKeys(cm)) {
			a.warn(source(ns.Name, "ConfigMap", cm.Name) + ": 键目录不完整")
			s.incomplete = true
		}
		for _, k := range cmKeys(cm) {
			if isPropertyFile(k) {
				continue
			}
			v, ok := cm.Data[k]
			var vp *string
			if ok {
				vp = &v
			}
			a.add(s, r.Prefix+k, CategoryRuntime, vp, source(ns.Name, "ConfigMap", cm.Name)+"#"+k, false, cm.Truncated, false, false)
			if k == "pcloud_subapp_name" && ok && v != "" && v != w.Name {
				id := CategoryRuntime + "\x00env\x00" + r.Prefix + k
				entries := s.entries[id]
				if len(entries) > 0 {
					entries[len(entries)-1].field.Pending = true
					entries[len(entries)-1].field.Reason = "pcloud_subapp_name 与 workload.name 不一致；不得用于 DU 身份"
				}
			}
		}
		if cm.Data == nil {
			s.incomplete = true
			a.warn(source(ns.Name, "ConfigMap", cm.Name) + ": 未提供配置值")
		}
	}
	for _, e := range c.Env {
		src := s.unit.Key + "#env/" + e.Name
		vf := e.ValueFrom
		if len(vf) == 0 {
			vf = e.KubeValueFrom
		}
		if len(vf) > 0 {
			if e.Value != nil {
				a.err = fmt.Errorf("env 同时提供 value 和 value_from")
				return
			}
			if ref := obj(vf["secretKeyRef"]); len(ref) > 0 {
				name, key := str(ref["name"]), str(ref["key"])
				if !identifier.MatchString(name) || !validKey(key) {
					a.err = fmt.Errorf("env Secret 引用无效")
					return
				}
				src = source(ns.Name, "Secret", name) + "#" + key
				s.unit.SecretRefs = append(s.unit.SecretRefs, source(ns.Name, "Secret", name))
				a.add(s, e.Name, CategoryRuntime, nil, src, true, false, false, false)
			} else if ref := obj(vf["configMapKeyRef"]); len(ref) > 0 {
				name, key := str(ref["name"]), str(ref["key"])
				if !identifier.MatchString(name) || !validKey(key) {
					a.err = fmt.Errorf("env ConfigMap 引用无效")
					return
				}
				var vp *string
				incomplete := false
				if cm := cms[name]; cm != nil {
					if v, ok := cm.Data[key]; ok {
						vp = &v
					}
					incomplete = cm.Truncated
				}
				a.add(s, e.Name, CategoryRuntime, vp, source(ns.Name, "ConfigMap", name)+"#"+key, sensitiveKey(key), incomplete, false, false)
			} else if ref := obj(vf["fieldRef"]); len(ref) > 0 {
				fp := str(ref["fieldPath"])
				if fp != "" && !unsafeValue(fp) {
					list, _ := s.unit.Observed["downward_api"].([]object)
					list = append(list, object{"env": e.Name, "kind": "fieldRef", "path": fp})
					s.unit.Observed["downward_api"] = list
				}
				a.add(s, e.Name, CategoryRuntime, nil, src+"#fieldRef/"+fp, e.Redacted, true, false, false)
				id := CategoryRuntime + "\x00env\x00" + e.Name
				if entries := s.entries[id]; len(entries) > 0 {
					entries[len(entries)-1].field.Reason = "Downward API 字段引用（fieldRef: " + fp + "），运行时由 Kubelet 注入"
				}
			} else if ref := obj(vf["resourceFieldRef"]); len(ref) > 0 {
				res := str(ref["resource"])
				if res != "" && !unsafeValue(res) {
					list, _ := s.unit.Observed["downward_api"].([]object)
					list = append(list, object{"env": e.Name, "kind": "resourceFieldRef", "path": res})
					s.unit.Observed["downward_api"] = list
				}
				a.add(s, e.Name, CategoryRuntime, nil, src+"#resourceFieldRef/"+res, e.Redacted, true, false, false)
				id := CategoryRuntime + "\x00env\x00" + e.Name
				if entries := s.entries[id]; len(entries) > 0 {
					entries[len(entries)-1].field.Reason = "Downward API 资源引用（resourceFieldRef: " + res + "），运行时由 Kubelet 注入"
				}
			} else {
				a.add(s, e.Name, CategoryRuntime, nil, src+"#value_from", e.Redacted, true, false, false)
			}
		} else {
			a.add(s, e.Name, CategoryRuntime, e.Value, src, e.Redacted, false, false, false)
		}
	}
}

func (a *analyzer) parseFile(cm *configMap, file, src string) parsedFile {
	if cached, ok := a.files[src]; ok {
		return cached
	}
	pf := parsedFile{values: map[string]string{}}
	defer func() { a.files[src] = pf }()
	text, ok := cm.Data[file]
	if !ok || (concealed(text) && !strings.ContainsAny(text, "=:\n")) {
		pf.invalid = true
		pf.incomplete = true
		a.warn(src + ": 配置文件正文缺失或已隐藏")
		return pf
	}
	pf.incomplete = cm.Truncated || truncated(text)
	if pf.incomplete {
		a.warn(src + ": 配置文件被截断，已解析键的值全部丢弃")
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			if truncated(line) {
				text = strings.Join(lines[:i], "\n")
				break
			}
		}
	}
	normal, err := unicodePairs([]byte(strings.TrimPrefix(text, "\ufeff")))
	if err != nil {
		pf.invalid = true
		pf.incomplete = true
		a.warn(src + ": Unicode 转义无效，未采用正文")
		return pf
	}
	loader := properties.Loader{Encoding: properties.UTF8, DisableExpansion: true}
	parsed, err := loader.LoadBytes(normal)
	if err != nil {
		pf.invalid = true
		pf.incomplete = true
		a.warn(src + ": Java properties 无效，未采用正文")
		return pf
	}
	pf.values = parsed.Map()
	if len(pf.values) > 6000 {
		a.err = fmt.Errorf("单个 properties 文件超过 6000 项")
		pf.values = map[string]string{}
	}
	return pf
}

// properties 库逐个处理 UTF-16 转义；先合并代理对，禁止悄悄产生替代字符。
func unicodePairs(raw []byte) ([]byte, error) {
	var out bytes.Buffer
	for i := 0; i < len(raw); {
		if raw[i] == '\\' && i+1 < len(raw) {
			if raw[i+1] == '\\' {
				out.Write(raw[i : i+2])
				i += 2
				continue
			}
			if raw[i+1] == 'u' && i+6 <= len(raw) {
				hi, err := strconv.ParseUint(string(raw[i+2:i+6]), 16, 16)
				if err != nil {
					return nil, err
				}
				if hi >= 0xd800 && hi <= 0xdfff {
					if hi > 0xdbff || i+12 > len(raw) || string(raw[i+6:i+8]) != "\\u" {
						return nil, fmt.Errorf("无配对的 UTF-16 转义")
					}
					lo, err := strconv.ParseUint(string(raw[i+8:i+12]), 16, 16)
					if err != nil || lo < 0xdc00 || lo > 0xdfff {
						return nil, fmt.Errorf("无配对的 UTF-16 转义")
					}
					out.WriteRune(utf16.DecodeRune(rune(hi), rune(lo)))
					i += 12
					continue
				}
			}
		}
		out.WriteByte(raw[i])
		i++
	}
	return out.Bytes(), nil
}

func array(v any) []any { a, _ := v.([]any); return a }
