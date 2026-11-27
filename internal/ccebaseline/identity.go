package ccebaseline

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"swr.local/swr-builder/internal/appnames"
)

var imageTag = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
var imageDigest = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+.-]*:[a-fA-F0-9]{32,128}$`)

type naming struct {
	aliases, projects, displays map[string]string
	// canonical 把名称对照中的括号别名映射回应用名，例如“sip (sip-itax) 财务模块集成服务”中的 sip-itax → sip。
	canonical map[string]string
	suffixes  []string
}

func names(text string, options Options) (*naming, error) {
	if len(text) > 64<<10 || len(options.RepositoryAliases) > 10000 || len(options.ProjectNames) > 10000 {
		return nil, fmt.Errorf("名称映射超过限制")
	}
	n := &naming{aliases: map[string]string{}, projects: map[string]string{}, displays: map[string]string{}, canonical: map[string]string{}}
	for _, k := range keys(options.RepositoryAliases) {
		v := strings.TrimSpace(options.RepositoryAliases[k])
		normal := strings.TrimSuffix(strings.TrimSpace(k), "-pro")
		if !validRepository(normal) || !identifier.MatchString(v) {
			return nil, fmt.Errorf("repository_aliases 含无效仓库或应用名")
		}
		if old, ok := n.aliases[normal]; ok && old != v {
			return nil, fmt.Errorf("repository_aliases 规范化后映射冲突")
		}
		n.aliases[normal] = v
	}
	for _, k := range keys(options.ProjectNames) {
		v := strings.TrimSpace(options.ProjectNames[k])
		if (!identifier.MatchString(k) && !(strings.HasPrefix(k, "namespace:") && identifier.MatchString(strings.TrimPrefix(k, "namespace:")))) || !safeLabel(v) {
			return nil, fmt.Errorf("project_names 含无效名称")
		}
		n.projects[k] = v
	}
	// 与应用编辑、批量导入共用 appnames 的解析规则，括号别名不会混进显示名。
	for _, entry := range appnames.Parse(text) {
		if entry.Err != "" || strings.Contains(entry.Name, "/") || !safeLabel(entry.DisplayName) {
			return nil, fmt.Errorf("displayNames 第 %d 行格式无效，应为应用名和显示名", entry.Line)
		}
		for _, key := range append([]string{entry.Name}, entry.Aliases...) {
			if old, ok := n.displays[key]; ok && (old != entry.DisplayName || n.canonical[key] != entry.Name) {
				return nil, fmt.Errorf("displayNames 第 %d 行映射冲突", entry.Line)
			}
			n.displays[key] = entry.DisplayName
			n.canonical[key] = entry.Name
		}
	}
	n.suffixes = keys(n.displays)
	sort.Slice(n.suffixes, func(i, j int) bool {
		if len(n.suffixes[i]) != len(n.suffixes[j]) {
			return len(n.suffixes[i]) > len(n.suffixes[j])
		}
		return n.suffixes[i] < n.suffixes[j]
	})
	return n, nil
}

func safeLabel(s string) bool {
	return s != "" && len(s) <= 512 && !strings.ContainsAny(s, "\r\n\x00") && !unsafeValue(s)
}
func validRepository(s string) bool {
	if s == "" || len(s) > 1024 || strings.ContainsAny(s, "@?#\\ \r\n\t") || strings.Contains(s, "://") {
		return false
	}
	for i, p := range strings.Split(s, "/") {
		if i == 0 && strings.Contains(p, ":") {
			p = strings.ReplaceAll(p, ":", "-")
		}
		if !identifier.MatchString(p) || p == "." || p == ".." {
			return false
		}
	}
	return true
}

// 只根据镜像路径确定仓库组织，去除 tag/digest；不把 registry URL 写入资源。
func imageIdentity(c container) (host, org, repo string, err error) {
	image := c.Image
	if image == "" {
		org, repo = c.Organization, c.Repository
		if org != "" && !validRepository(org) || repo != "" && !validRepository(repo) {
			return "", "", "", fmt.Errorf("容器仓库元数据无效")
		}
		return "", org, repo, nil
	}
	if unsafeValue(image) || strings.Contains(image, "://") || strings.ContainsAny(image, " \t\r\n") {
		return "", "", "", fmt.Errorf("容器镜像包含无效或敏感内容")
	}
	base, digest, hasDigest := strings.Cut(image, "@")
	if hasDigest && !imageDigest.MatchString(digest) {
		return "", "", "", fmt.Errorf("容器镜像摘要无效")
	}
	if i := strings.LastIndex(base, ":"); i > strings.LastIndex(base, "/") {
		if !imageTag.MatchString(base[i+1:]) {
			return "", "", "", fmt.Errorf("容器镜像标签无效")
		}
		base = base[:i]
	}
	if !validRepository(base) {
		return "", "", "", fmt.Errorf("容器镜像路径无效")
	}
	parts := strings.Split(base, "/")
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		host, parts = parts[0], parts[1:]
	}
	repo = parts[0]
	if len(parts) > 1 {
		org, repo = parts[0], strings.Join(parts[1:], "/")
	}
	if c.Repository != "" && c.Repository != repo || c.Organization != "" && c.Organization != org {
		return "", "", "", fmt.Errorf("容器镜像与仓库元数据冲突")
	}
	return host, org, repo, nil
}

func (n *naming) app(c container, project string) (Application, string, error) {
	host, org, repo, err := imageIdentity(c)
	if err != nil {
		return Application{}, "", err
	}
	base := strings.TrimSuffix(repo[strings.LastIndex(repo, "/")+1:], "-pro")
	chosen := ""
	for _, s := range unique([]string{repo, repositoryPath(org, repo), repositoryPath(host, org, repo)}) {
		if v, ok := n.aliases[strings.TrimSuffix(s, "-pro")]; ok {
			if chosen != "" && chosen != v {
				return Application{}, "", fmt.Errorf("容器匹配到冲突的 repository_aliases")
			}
			chosen = v
		}
	}
	if chosen == "" {
		for _, candidate := range n.suffixes {
			if base == candidate || strings.HasSuffix(base, "-"+candidate) || strings.HasSuffix(base, "_"+candidate) || strings.HasSuffix(base, "."+candidate) {
				chosen = candidate
				break
			}
		}
	}
	if chosen == "" {
		chosen = base
	}
	if chosen == "" {
		chosen = c.Name
	}
	if name := n.canonical[chosen]; name != "" {
		chosen = name
	}
	display := n.displays[chosen]
	if display == "" {
		display = chosen
	}
	return Application{Key: project + "/" + chosen, ProjectKey: project, Name: chosen, DisplayName: display, Organization: org, Repository: repo}, repositoryPath(host, org, repo), nil
}

func repositoryPath(parts ...string) string {
	out := []string{}
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "/")
}

func (a *analyzer) project(ns *namespace, c container, cms map[string]*configMap) string {
	for _, key := range []string{"project", "pcloud_app_name"} {
		values := map[string]bool{}
		for _, r := range c.EnvFrom {
			if r.Kind != "ConfigMap" {
				continue
			}
			cm := cms[r.Name]
			if cm == nil {
				continue
			}
			v, ok := cm.Data[key]
			if ok && identifier.MatchString(v) && !unsafeValue(v) && !cm.Truncated {
				values[v] = true
			}
		}
		if len(values) == 1 {
			return keys(values)[0]
		}
		if len(values) > 1 {
			a.warn(ns.Name + ": envFrom 项目标识冲突，使用待确认命名空间标记")
			break
		}
	}
	a.warn(ns.Name + ": 缺少可证明的 envFrom 项目标识，namespace: 标记不是已确认项目")
	return "namespace:" + ns.Name
}
