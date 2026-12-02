package ccebaseline

import (
	"regexp"
	"strings"
)

var sharedCatalogKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,127}$`)

func propertyChannel(origin string) string {
	if _, name, ok := strings.Cut(origin, "#"); ok && isPropertyFile(name) {
		return fileNature(origin)
	}
	return "env"
}

// A missing value cannot prove equality. An expression or a literal from a
// partially collected workload can establish a common definition, but not a
// default value. Never collapse conflicting sources, secrets or workload identity.
func sharedObservation(fields []Field, indexes []int, appOf map[string]string) (Field, []int) {
	observedApps, confirmedApps := map[string]bool{}, map[string]bool{}
	var first *Field
	var channel string
	var sources []string
	var participants []int
	for _, i := range indexes {
		f := &fields[i]
		if f.Secret || f.Scope == ScopeEnvironment {
			return Field{}, nil
		}
		if f.Value == nil {
			continue
		}
		if f.Pending && f.Reason != "DU 的配置采集不完整，无法证明最终有效值" && f.Reason != "表达式的实际值无法由快照证明" {
			return Field{}, nil
		}
		for _, line := range strings.Split(f.Source, "\n") {
			workload, origin, ok := strings.Cut(line, " <- ")
			app := appOf[workload]
			if !ok || app == "" {
				return Field{}, nil
			}
			src := propertyChannel(origin)
			// An application's custom file is its own configuration artifact. Only values delivered through
			// the shared files or the runtime variables can become environment configuration.
			if strings.Contains(src, "custom") {
				return Field{}, nil
			}
			if first != nil && (channel != src || *first.Value != *f.Value) {
				return Field{}, nil
			}
			first, channel = f, src
			observedApps[app] = true
			if !f.Pending {
				confirmedApps[app] = true
			}
			sources = append(sources, line)
		}
		participants = append(participants, i)
	}
	if len(observedApps) < 2 {
		return Field{}, nil
	}
	f := *first
	f.Scope, f.Unit, f.AppKey, f.ProjectKey, f.Namespace = ScopeEnvironment, "", "", "", ""
	f.Source = joinSources(sources...)
	f.Pending = len(confirmedApps) < 2
	f.Reason = "多个应用使用相同的配置定义"
	if f.Pending {
		f.Value = nil
		f.Reason = "多个应用使用相同的配置定义，有效值待确认"
		// If only one application has a confirmed local value, preserve it as well.
		kept := participants[:0]
		for _, i := range participants {
			if fields[i].Pending {
				kept = append(kept, i)
			}
		}
		participants = kept
	}
	return f, participants
}

// SharedRuntimeFields is used both at import and when interpreting historical
// receipts. Scope is assessed across distinct consuming applications in one environment.
func SharedRuntimeFields(fields []Field, units []Unit) []Field {
	appOf := map[string]string{}
	for _, u := range units {
		appOf[u.Key] = u.AppKey
	}
	groups := map[string][]int{}
	for i, f := range fields {
		if f.Category == CategoryRuntime && !WorkloadConfigKey(f.Key) && sharedCatalogKey.MatchString(f.Key) {
			groups[f.Key] = append(groups[f.Key], i)
		}
	}
	skip := map[int]bool{}
	shared := map[int]Field{}
	for _, idx := range groups {
		f, members := sharedObservation(fields, idx, appOf)
		if len(members) == 0 {
			continue
		}
		shared[members[0]] = f
		for _, i := range members[1:] {
			skip[i] = true
		}
	}
	if len(shared) == 0 {
		return fields
	}
	out := make([]Field, 0, len(fields)-len(skip))
	for i, f := range fields {
		if skip[i] {
			continue
		}
		if g, ok := shared[i]; ok {
			f = g
		}
		out = append(out, f)
	}
	return out
}
