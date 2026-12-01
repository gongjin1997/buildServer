package ccebaseline

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"time"
)

type candidate struct {
	field  Field
	base   bool
	family string
}
type effectiveField struct {
	Field
	family string
}
type unitState struct {
	unit                 Unit
	entries              map[string][]candidate
	incomplete           bool
	collectionIncomplete bool
	secretKeys           map[string]bool
}
type parsedFile struct {
	values     map[string]string
	incomplete bool
	invalid    bool
}
type analyzer struct {
	plan       *Plan
	warnings   map[string]bool
	files      map[string]parsedFile
	states     []*unitState
	fieldCount int
	err        error
}

// Analyze 是确定性的纯转换。displayNames 每行「应用名 显示名」，亦接受
// =、:、逗号分隔及 # 注释。项目缺失时以 namespace:<name> 标记待确认。
// 不解析引用表达式、不推断中间件，也不读取进程环境变量。
func Analyze(raw []byte, displayNames string, options Options) (*Plan, error) {
	s, err := decode(raw)
	if err != nil {
		return nil, err
	}
	n, err := names(displayNames, options)
	if err != nil {
		return nil, err
	}
	p := &Plan{SourceDigest: fmt.Sprintf("%x", sha256.Sum256(raw)), CollectedAt: s.CollectedAt, Tier: s.Cluster.Tiers[0], ClusterName: s.Cluster.Name,
		Namespaces: []string{}, Projects: []Project{}, Applications: []Application{}, Fields: []Field{}, Resources: []Resource{}, Units: []Unit{}, Warnings: []string{}, Counts: map[string]int{},
		HealthIssues: []HealthIssue{}, DiscoveredMiddleware: []MiddlewareCandidate{}, SuggestedRegistryOrgs: map[string][]string{}}
	a := &analyzer{plan: p, warnings: map[string]bool{}, files: map[string]parsedFile{}}
	if p.ClusterName == "" {
		a.warn("cluster.name 缺失")
	}
	if p.ClusterName != "" && !safeLabel(p.ClusterName) {
		return nil, fmt.Errorf("cluster.name 无效")
	}
	if p.CollectedAt == "" {
		a.warn("collected_at 缺失")
	} else if _, err := time.Parse(time.RFC3339Nano, p.CollectedAt); err != nil {
		return nil, fmt.Errorf("collected_at 必须为 RFC3339 时间")
	}
	if len(s.Warnings) > 0 {
		a.warn("源快照包含采集警告；不复制可能含敏感内容的警告正文")
	}
	projects := map[string]Project{}
	apps := map[string]Application{}
	repos := map[string]string{}
	appProjects := map[string]string{}
	sort.Slice(s.Namespaces, func(i, j int) bool { return s.Namespaces[i].Name < s.Namespaces[j].Name })
	for ni := range s.Namespaces {
		ns := &s.Namespaces[ni]
		p.Namespaces = append(p.Namespaces, ns.Name)
		if len(ns.Warnings) > 0 {
			a.warn(ns.Name + ": 存在采集警告，相关字段需确认")
		}
		cms := map[string]*configMap{}
		secs := map[string]*secret{}
		for i := range ns.ConfigMaps {
			cms[ns.ConfigMaps[i].Name] = &ns.ConfigMaps[i]
		}
		for i := range ns.Secrets {
			secs[ns.Secrets[i].Name] = &ns.Secrets[i]
		}
		for _, w := range ns.Workloads {
			if len(w.Containers) == 0 {
				a.warn(source(ns.Name, w.Kind, w.Name) + ": 未采集到容器")
			}
			for _, c := range w.Containers {
				project := a.project(ns, c, cms)
				projectName := n.projects[project]
				if projectName == "" {
					projectName = project
				}
				projects[project] = Project{Key: project, Name: projectName}
				app, repo, err := n.app(c, project)
				if err != nil {
					return nil, err
				}
				if previous, ok := appProjects[app.Name]; ok && previous != project {
					return nil, fmt.Errorf("应用名 %s 被识别到不同项目，请使用 repository_aliases 显式消歧", app.Name)
				}
				appProjects[app.Name] = project
				if old, ok := repos[app.Key]; ok && old != repo {
					return nil, fmt.Errorf("同一 AppKey 对应冲突仓库，请调整 repository_aliases")
				}
				repos[app.Key] = repo
				apps[app.Key] = app
				if app.Repository == "" {
					a.warn(source(ns.Name, w.Kind, w.Name) + ": 缺少仓库，暂用容器名作为应用名")
				}
				u := Unit{Key: source(ns.Name, w.Kind, w.Name) + "/" + c.Name, Name: w.Name, Namespace: ns.Name, AppKey: app.Key, ProjectKey: project, Kind: w.Kind, UID: w.UID, Image: c.Image, Container: c.Name, Observed: object{}, SecretRefs: []string{}, CertificateRefs: []string{}}
				if u.UID != "" && !identifier.MatchString(u.UID) {
					return nil, fmt.Errorf("工作负载 UID 无效")
				}
				state := &unitState{unit: u, entries: map[string][]candidate{}, secretKeys: map[string]bool{}, collectionIncomplete: len(s.Warnings) > 0 || len(ns.Warnings) > 0}
				a.runtime(state, ns, w, c, cms, secs)
				a.deployment(state, ns, w, c)
				a.observeReferences(state, ns, w, c, cms, secs)
				if a.err != nil {
					return nil, a.err
				}
				a.states = append(a.states, state)
			}
		}
	}
	for _, k := range keys(projects) {
		p.Projects = append(p.Projects, projects[k])
	}
	for _, k := range keys(apps) {
		p.Applications = append(p.Applications, apps[k])
	}
	a.ingressRelations(s.Namespaces)
	for _, state := range a.states {
		state.unit.SecretRefs = unique(state.unit.SecretRefs)
		state.unit.CertificateRefs = unique(state.unit.CertificateRefs)
		p.Units = append(p.Units, state.unit)
	}
	sort.Slice(p.Units, func(i, j int) bool { return p.Units[i].Key < p.Units[j].Key })
	a.promote()
	a.resources(s.Namespaces)
	a.diagnose(s)
	if a.err != nil {
		return nil, a.err
	}
	p.Warnings = keys(a.warnings)
	p.Counts = map[string]int{"namespaces": len(p.Namespaces), "projects": len(p.Projects), "applications": len(p.Applications), "fields": len(p.Fields), "resources": len(p.Resources), "units": len(p.Units), "warnings": len(p.Warnings), "pending": 0, "secrets": 0, "environment": 0, "application": 0, "unit": 0, "runtime": 0, "deployment": 0}
	for _, f := range p.Fields {
		p.Counts[f.Scope]++
		p.Counts[f.Category]++
		if f.Pending {
			p.Counts["pending"]++
		}
		if f.Secret {
			p.Counts["secrets"]++
		}
	}
	return p, nil
}

func (a *analyzer) warn(s string) { a.warnings[s] = true }

func (a *analyzer) add(state *unitState, key, category string, v *string, src string, secret, incomplete, base, custom bool) {
	if a.err != nil {
		return
	}
	if !validKey(key) {
		a.err = fmt.Errorf("配置或参数键无效")
		return
	}
	a.fieldCount++
	if a.fieldCount > MaxFields {
		a.err = fmt.Errorf("展开后的字段数量超过 %d", MaxFields)
		return
	}
	kind := KindEnv
	if category == CategoryDeployment {
		kind = KindParameter
	}
	f := sanitizeField(Field{Key: key, Category: category, Kind: kind, Scope: ScopeUnit, ProjectKey: state.unit.ProjectKey, AppKey: state.unit.AppKey, Namespace: state.unit.Namespace, Unit: state.unit.Key, Source: state.unit.Key + " <- " + src, Value: v}, secret, incomplete)
	if f.Secret {
		state.secretKeys[category+"\x00"+key] = true
	}
	family := "parameter"
	if category == CategoryRuntime {
		family = "env"
		if base || custom {
			family = "file"
		}
	}
	id := category + "\x00" + family + "\x00" + key
	old := state.entries[id]
	if custom {
		kept := make([]candidate, 0, len(old))
		for _, c := range old {
			if !c.base {
				kept = append(kept, c)
			}
		}
		if len(kept) != len(old) && f.Reason == "" {
			f.Reason = "custom 文件显式覆盖共享属性"
		}
		old = kept
	}
	state.entries[id] = append(old, candidate{field: f, base: base, family: family})
}

func same(a, b Field) bool {
	if a.Secret != b.Secret || a.Pending != b.Pending || (a.Value == nil) != (b.Value == nil) {
		return false
	}
	return a.Value == nil || *a.Value == *b.Value
}

func (a *analyzer) unitFields(s *unitState) []effectiveField {
	out := []effectiveField{}
	secretKeys := s.secretKeys
	for _, entries := range s.entries {
		for _, e := range entries {
			if e.field.Secret {
				secretKeys[e.field.Category+"\x00"+e.field.Key] = true
			}
		}
	}
	for _, id := range keys(s.entries) {
		entries := s.entries[id]
		secret := secretKeys[entries[0].field.Category+"\x00"+entries[0].field.Key]
		merged := []Field{}
		for _, e := range entries {
			f := e.field
			// 任何来源把同键标为秘密，都不能通过另一来源把值重新泄露。
			if secret {
				f = sanitizeField(f, true, false)
			}
			if (s.collectionIncomplete || (s.incomplete && f.Category == CategoryRuntime)) && !f.Secret {
				f.Pending = true
				f.Reason = "DU 的配置采集不完整，无法证明最终有效值"
			}
			matched := false
			for i := range merged {
				if same(merged[i], f) {
					merged[i].Source = joinSources(merged[i].Source, f.Source)
					matched = true
					break
				}
			}
			if !matched {
				merged = append(merged, f)
			}
		}
		if len(merged) > 1 {
			sources := []string{}
			for i := range merged {
				merged[i].Pending = true
				merged[i].Reason = "同一 DU 同键存在非 custom 来源冲突，需人工确认"
				sources = append(sources, merged[i].Source)
			}
			a.warn(s.unit.Key + ": 字段 " + merged[0].Key + " 来源冲突：" + joinSources(sources...))
		}
		for _, f := range merged {
			family := entries[0].family
			if family == "file" {
				family += ":" + fileNature(f.Source)
			}
			out = append(out, effectiveField{Field: f, family: family})
		}
	}
	return out
}

func joinSources(s ...string) string {
	a := []string{}
	for _, v := range s {
		a = append(a, strings.Split(v, "\n")...)
	}
	return strings.Join(unique(a), "\n")
}

func uniform(fs []Field, n int) bool {
	if n == 0 || len(fs) != n {
		return false
	}
	seen := map[string]bool{}
	for _, f := range fs {
		if f.Secret || f.Pending || f.Value == nil || seen[f.Unit] || !same(fs[0], f) {
			return false
		}
		seen[f.Unit] = true
	}
	return true
}

func promoteFields(fs []Field, scope string) Field {
	f := fs[0]
	f.Scope = scope
	f.Unit = ""
	f.Source = ""
	for _, x := range fs {
		f.Source = joinSources(f.Source, x.Source)
		if f.Namespace != x.Namespace {
			f.Namespace = ""
		}
	}
	if scope == ScopeEnvironment {
		f.AppKey = ""
		f.ProjectKey = ""
		f.Reason = "所有 DU 均有可证明的同值字段"
	} else {
		f.Reason = "同一应用的所有 DU 均有可证明的同值字段"
	}
	return f
}

func (a *analyzer) promote() {
	groups := map[string][]Field{}
	appCounts := map[string]int{}
	families := map[string]map[string]bool{}
	appFamilies := map[string]map[string]bool{}
	for _, s := range a.states {
		appCounts[s.unit.AppKey]++
		for _, f := range a.unitFields(s) {
			k := f.Category + "\x00" + f.Key
			if families[k] == nil {
				families[k] = map[string]bool{}
			}
			families[k][f.family] = true
			ak := f.AppKey + "\x00" + k
			if appFamilies[ak] == nil {
				appFamilies[ak] = map[string]bool{}
			}
			appFamilies[ak][f.family] = true
			groups[k+"\x00"+f.family] = append(groups[k+"\x00"+f.family], f.Field)
		}
	}
	for _, id := range keys(groups) {
		fs := groups[id]
		semanticKey := fs[0].Category + "\x00" + fs[0].Key
		family := id[strings.LastIndex(id, "\x00")+1:]
		if fs[0].Category == CategoryRuntime {
			for i := range fs {
				if len(appFamilies[fs[i].AppKey+"\x00"+semanticKey]) > 1 {
					fs[i].Pending = true
					fs[i].Reason = "同键来源不同，待确认"
				}
			}
			if strings.Contains(family, "custom") || WorkloadConfigKey(fs[0].Key) {
				a.plan.Fields = append(a.plan.Fields, fs...)
				continue
			}
		}
		if len(families[semanticKey]) == 1 && (fs[0].Category != CategoryRuntime || len(a.states) > 1 || sharedFileFamily(family)) && uniform(fs, len(a.states)) {
			a.plan.Fields = append(a.plan.Fields, promoteFields(fs, ScopeEnvironment))
			continue
		}
		// 共享配置文件（global/iac）的属性：挂载该文件且采集完整的 DU 全部同值时按环境级登记一次（XAC 全局配置），
		// 不在每个应用下重复登记。采集不完整的 DU 可能被 custom 覆盖，仍按 DU 保留待确认。
		if len(families[semanticKey]) == 1 && sharedFileFamily(family) {
			confirmed, pending := []Field{}, []Field{}
			for _, f := range fs {
				if f.Pending && !f.Secret && f.Scope == ScopeUnit {
					pending = append(pending, f)
				} else {
					confirmed = append(confirmed, f)
				}
			}
			if uniform(confirmed, len(confirmed)) && distinctApps(confirmed) > 1 {
				f := promoteFields(confirmed, ScopeEnvironment)
				f.Reason = "挂载共享配置文件的 DU 均为同值"
				a.plan.Fields = append(append(a.plan.Fields, f), pending...)
				continue
			}
		}
		if fs[0].Category == CategoryRuntime {
			a.plan.Fields = append(a.plan.Fields, fs...)
			continue
		}
		byApp := map[string][]Field{}
		for _, f := range fs {
			byApp[f.AppKey] = append(byApp[f.AppKey], f)
		}
		for _, app := range keys(byApp) {
			fields := byApp[app]
			if len(appFamilies[app+"\x00"+semanticKey]) == 1 && uniform(fields, appCounts[app]) {
				a.plan.Fields = append(a.plan.Fields, promoteFields(fields, ScopeApplication))
			} else {
				if len(appFamilies[app+"\x00"+semanticKey]) > 1 {
					for i := range fields {
						fields[i].Pending = true
						fields[i].Reason = "同名字段的文件或 env 语义不同，保留 DU 来源待确认"
					}
					a.warn(app + ": 字段 " + fields[0].Key + " 的来源性质不同，不提升作用域")
				}
				a.plan.Fields = append(a.plan.Fields, fields...)
			}
		}
	}
	a.plan.Fields = SharedRuntimeFields(a.plan.Fields, a.plan.Units)
	sort.Slice(a.plan.Fields, func(i, j int) bool {
		a, b := a.plan.Fields[i], a.plan.Fields[j]
		ak := []string{a.Category, a.Key, a.Scope, a.ProjectKey, a.AppKey, a.Namespace, a.Unit, a.Source, a.Kind, value(a)}
		bk := []string{b.Category, b.Key, b.Scope, b.ProjectKey, b.AppKey, b.Namespace, b.Unit, b.Source, b.Kind, value(b)}
		return strings.Join(ak, "\x00") < strings.Join(bk, "\x00")
	})
}

// WorkloadConfigKey identifies envFrom keys that describe an application or workload even when a small snapshot has one consumer.
func WorkloadConfigKey(key string) bool {
	switch key {
	case "his_app_id", "pcloud_app_name", "pcloud_subapp_name", "project", "JAVA_OPTS", "SW_CONFIG", "IAM_ACCOUNT":
		return true
	}
	return false
}

func sharedFileFamily(family string) bool {
	nature, ok := strings.CutPrefix(family, "file:")
	return ok && nature != "" && !strings.Contains(nature, "custom")
}

func distinctApps(fs []Field) int {
	apps := map[string]bool{}
	for _, f := range fs {
		apps[f.AppKey] = true
	}
	return len(apps)
}

func fileNature(src string) string {
	natures := []string{}
	for _, line := range strings.Split(src, "\n") {
		if i := strings.LastIndex(line, "#"); i >= 0 {
			name := line[i+1:]
			switch name {
			case "application-custom.properties", "custom.properties":
				name = "custom"
			case "application-global.properties", "global.properties", "global":
				name = "global"
			case "application-iac.properties", "iac.properties", "iac":
				name = "iac"
			}
			natures = append(natures, name)
		}
	}
	return strings.Join(unique(natures), ",")
}
