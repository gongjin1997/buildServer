package configartifact

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Projection holds public file content and the names needed to materialize the private file.
type Projection struct {
	Custom, Global map[string]string
	Private        []string
	Sources        map[string]string
	Missing        map[string]bool // true for a confidential input
}
type Value struct {
	Text, Source string
	Secret       bool
}
type Lookup func(string) (Value, bool, error)

func Project(p *Package, lookup Lookup, runtime map[string]string, sensitive func(string) bool) (*Projection, error) {
	out := &Projection{Custom: map[string]string{}, Global: map[string]string{}, Sources: map[string]string{}, Missing: map[string]bool{}}
	properties := maps.Clone(p.Global)
	maps.Copy(properties, p.Secret)
	private := map[string]bool{}
	for _, key := range p.PrivateGlobal {
		private[key] = true
	}
	for k := range p.Secret {
		private[k] = true
	}
	// Propagate confidentiality through local property aliases, including forward references.
	reverse := map[string][]string{}
	// Configuration values can themselves reference environment keys. Discover those edges
	// before deciding which properties may be projected to a ConfigMap.
	expressions := maps.Clone(properties)
	work := slices.Sorted(maps.Keys(expressions))
	visited := map[string]bool{}
	for len(work) > 0 {
		k := work[0]
		work = work[1:]
		if visited[k] {
			continue
		}
		visited[k] = true
		for ref := range References(map[string]string{k: expressions[k]}) {
			v, found, err := lookup(ref)
			if err != nil {
				return nil, err
			}
			if found && strings.Contains(v.Text, "${") {
				if _, local := expressions[ref]; !local {
					expressions[ref] = v.Text
					work = append(work, ref)
				}
			}
		}
	}
	for k, v := range expressions {
		if sensitive(k) {
			private[k] = true
		}
		for ref := range References(map[string]string{k: v}) {
			reverse[ref] = append(reverse[ref], k)
			val, _, err := lookup(ref)
			if err != nil {
				return nil, err
			}
			if val.Secret || sensitive(ref) {
				private[k] = true
			}
		}
	}
	queue := slices.Sorted(maps.Keys(private))
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		for _, other := range reverse[k] {
			if !private[other] {
				private[other] = true
				queue = append(queue, other)
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(private)) {
		if has(properties, k) {
			out.Private = append(out.Private, k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(properties)) {
		secret := private[k]
		if !secret {
			out.Custom[k] = properties[k]
		}
		checking := map[string]bool{k: true}
		checked := map[string]bool{}
		var check func(string, int) error
		check = func(text string, depth int) error {
			if depth > 48 {
				return fmt.Errorf("属性 %s 嵌套过深", k)
			}
			_, err := Walk(text, func(r Reference) (string, bool, error) {
				v, found, err := lookup(r.Key)
				if err != nil {
					return "", false, err
				}
				switch {
				case found:
					out.Sources[r.Key] = v.Source
					if !secret && !v.Secret {
						out.Global[r.Key] = v.Text
					}
				case has(properties, r.Key):
					out.Sources[r.Key] = "应用制品属性"
				case r.HasDefault:
					out.Sources[r.Key] = "表达式默认值"
					err = check(r.Default, depth+1)
				case runtime[r.Key] != "":
					out.Sources[r.Key] = runtime[r.Key]
				default:
					out.Missing[r.Key] = out.Missing[r.Key] || secret
					out.Sources[r.Key] = "待补充"
				}
				if err == nil && !checked[r.Key] && ((found && strings.Contains(v.Text, "${")) || (!found && has(properties, r.Key))) {
					if checking[r.Key] {
						return "", false, fmt.Errorf("配置引用循环涉及 %s", r.Key)
					}
					checking[r.Key] = true
					text := v.Text
					if !found {
						text = properties[r.Key]
					}
					err = check(text, depth+1)
					delete(checking, r.Key)
					checked[r.Key] = true
				}
				return "", false, err
			})
			return err
		}
		if err := check(properties[k], 0); err != nil {
			return nil, err
		}
	}
	return out, nil
}
func has(m map[string]string, k string) bool { _, ok := m[k]; return ok }

// ResolvePrivate resolves only referenced values and rejects cycles before passing a value to a pod.
func ResolvePrivate(p *Package, keys []string, lookup Lookup) (map[string]string, error) {
	props := maps.Clone(p.Global)
	maps.Copy(props, p.Secret)
	resolved := map[string]string{}
	expanded := map[string]string{}
	totalBytes := 0
	visiting := map[string]bool{}
	var resolve func(string, int) (string, error)
	var render func(string, int) (string, error)
	render = func(text string, depth int) (string, error) {
		if depth > 48 {
			return "", fmt.Errorf("敏感属性引用嵌套过深")
		}
		return Walk(text, func(r Reference) (string, bool, error) {
			v, ok, err := lookup(r.Key)
			if err != nil {
				return "", false, err
			}
			if ok {
				if !strings.Contains(v.Text, "${") {
					return v.Text, true, nil
				}
				// Each looked-up value is expanded once: repeated references reuse the result, so values that
				// reference each other several times cannot blow up exponentially.
				if text, done := expanded[r.Key]; done {
					return text, true, nil
				}
				if visiting[r.Key] {
					return "", false, fmt.Errorf("配置引用循环涉及 %s", r.Key)
				}
				visiting[r.Key] = true
				text, err := render(v.Text, depth+1)
				delete(visiting, r.Key)
				if err == nil {
					expanded[r.Key] = text
				}
				return text, true, err
			}
			if has(props, r.Key) {
				value, err := resolve(r.Key, depth+1)
				return value, true, err
			}
			if r.HasDefault {
				value, err := render(r.Default, depth+1)
				return value, true, err
			}
			return "", false, fmt.Errorf("敏感属性引用 %s 待补充", r.Key)
		})
	}
	resolve = func(k string, depth int) (string, error) {
		if v, ok := resolved[k]; ok {
			return v, nil
		}
		if visiting[k] {
			return "", fmt.Errorf("属性引用循环涉及 %s", k)
		}
		visiting[k] = true
		v, err := render(props[k], depth)
		delete(visiting, k)
		if err == nil {
			totalBytes += len(k) + len(v) + 2
			if totalBytes > 1<<20 {
				return "", fmt.Errorf("敏感属性展开后超过 Kubernetes Secret 的 1 MiB 限制")
			}
			resolved[k] = v
		}
		return v, err
	}
	out := map[string]string{}
	for _, k := range keys {
		v, err := resolve(k, 0)
		if err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}
