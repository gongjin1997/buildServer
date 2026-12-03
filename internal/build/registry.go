// Package build 实现 Registry V2 读取、构建计划和安全制品处理。
package build

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"swr.local/swr-builder/internal/store"
	"time"
	"unicode"

	"golang.org/x/sync/errgroup"
)

func (r *Registry) Fetch(ctx context.Context, path string) (store.Row, http.Header, error) {
	resp, _, e := r.get(ctx, path)
	if e != nil {
		return nil, nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, resp.Header, nil
	}
	// v2 对首个带可选 n 的 400 先用默认分页重试，即使错误体同时写了 NAME_UNKNOWN。
	if resp.StatusCode == http.StatusBadRequest && strings.HasSuffix(path, "/tags/list?n=1000") {
		return nil, nil, registryHTTPError(resp, registryAPI)
	}
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 401 && resp.StatusCode != 403 &&
		strings.HasSuffix(strings.SplitN(path, "?", 2)[0], "/tags/list") && registryOriginEqual(resp.Request.URL, r.origin) {
		var report struct{ Errors []struct{ Code string } }
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, (64<<10)+1))
		if readErr == nil && len(raw) <= 64<<10 && json.Unmarshal(raw, &report) == nil {
			for _, item := range report.Errors {
				if item.Code == "NAME_UNKNOWN" {
					return nil, resp.Header, nil
				}
			}
		}
		return nil, nil, registryHTTPResponseError(resp, registryAPI, raw, readErr)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, registryHTTPError(resp, registryAPI)
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	if e != nil {
		problem := registryTransportError(registryAPI, e)
		problem.phase = registryReadBody
		return nil, nil, problem
	}
	var body store.Row
	parseErr := json.Unmarshal(raw, &body)
	if len(raw) > 8<<20 || parseErr != nil || body == nil {
		return nil, nil, registryJSONError(resp, registryAPI, parseErr)
	}
	if _, kind := registryPath(path); kind == "manifests" && resp.Header.Get("Docker-Content-Digest") == "" {
		resp.Header.Set("Docker-Content-Digest", fmt.Sprintf("sha256:%x", sha256.Sum256(raw)))
	}
	return body, resp.Header, nil
}
func (r *Registry) Tags(ctx context.Context, repo string) ([]string, error) {
	if !ValidRepository(repo) {
		return nil, fmt.Errorf("镜像仓库路径无效")
	}
	base := "/v2/" + repo + "/tags/list"
	next := base + "?n=1000"
	page := 1
	defaultPageSize := false
	tags := []string{}
	seen, pages := map[string]bool{}, map[string]bool{}
	for next != "" {
		if pages[next] || len(pages) >= 1000 {
			return nil, fmt.Errorf("镜像标签分页循环或超过限制")
		}
		pages[next] = true
		pageContext := WithRegistryLog(ctx, "repository", repo, "tag_page", page, "default_page_size", defaultPageSize)
		body, h, e := r.Fetch(pageContext, next)
		if e != nil {
			var problem *RegistryError
			if errors.As(e, &problem) {
				// 个别网关会在处理 n=1000 时返回 400/504 或一直不返回。
				// 仅首个标签请求可用默认分页重试，不重试认证、建连或已取消的请求。
				if page == 1 && !defaultPageSize && ctx.Err() == nil && problem.stage == registryAPI &&
					(problem.status == http.StatusBadRequest || problem.Code == "REGISTRY_TIMEOUT" &&
						(problem.status != 0 || problem.phase == registryWaitHeaders || problem.phase == registryReadBody)) {
					registryLogger(pageContext).WarnContext(ctx, "镜像仓库标签使用默认分页重试", "code", problem.Code, "reason", problem.Error())
					next, defaultPageSize = base, true
					continue
				}
				report := *problem
				report.tagPage, report.defaultPageSize = page, page == 1 && defaultPageSize
				return nil, &report
			}
			return nil, e
		}
		if body == nil {
			return tags, nil
		}
		raw, present := body["tags"]
		values, array := raw.([]any)
		if !present || (raw != nil && !array) {
			return nil, &RegistryError{Code: "REGISTRY_RESPONSE_INVALID", stage: registryAPI}
		}
		for _, value := range values {
			tag, ok := value.(string)
			if !ok || !ValidTag(tag) {
				return nil, &RegistryError{Code: "REGISTRY_RESPONSE_INVALID", stage: registryAPI}
			}
			if !seen[tag] {
				seen[tag] = true
				tags = append(tags, tag)
			}
		}
		next = ""
		for _, link := range h.Values("Link") {
			for _, part := range strings.Split(link, ",") {
				part = strings.TrimSpace(part)
				if !strings.Contains(part, `rel="next"`) && !strings.Contains(part, `rel=next`) {
					continue
				}
				end := strings.Index(part, ">")
				if !strings.HasPrefix(part, "<") || end < 2 {
					return nil, fmt.Errorf("标签分页地址格式错误")
				}
				current, _ := url.Parse(r.Host + base)
				u, e := url.Parse(part[1:end])
				if e != nil {
					return nil, fmt.Errorf("标签分页地址格式错误")
				}
				if u.Scheme == "" && u.Host == "" && strings.HasPrefix(u.Path, "v2/") {
					u.Path = "/" + u.Path
				}
				u = current.ResolveReference(u)
				if !registryOriginEqual(u, current) || u.User != nil || u.EscapedPath() != base || u.Fragment != "" {
					return nil, fmt.Errorf("拒绝仓库返回的跨源分页地址")
				}
				next = u.RequestURI()
			}
		}
		page++
	}
	return tags, nil
}

var ErrManifestDigestMismatch = errors.New("镜像清单摘要不匹配")

// ManifestDigest 返回标签指向的顶层清单摘要，包括多架构索引；仓库缺少该引用时返回空串。
func (r *Registry) ManifestDigest(ctx context.Context, repo, ref string) (string, error) {
	if !ValidRepository(repo) || (!ValidTag(ref) && !sha256Digest.MatchString(ref)) {
		return "", fmt.Errorf("镜像仓库路径或版本无效")
	}
	manifest, h, err := r.Fetch(ctx, "/v2/"+repo+"/manifests/"+url.PathEscape(ref))
	if err != nil || manifest == nil {
		return "", err
	}
	digest := h.Get("Docker-Content-Digest")
	if !sha256Digest.MatchString(digest) || (sha256Digest.MatchString(ref) && ref != digest) {
		return "", ErrManifestDigestMismatch
	}
	return digest, nil
}

func NormalizeArch(arch string) string {
	switch arch = strings.ToLower(strings.TrimSpace(arch)); arch {
	case "aarch64":
		return "arm64"
	case "x86_64", "x86-64":
		return "amd64"
	default:
		return arch
	}
}

// PlatformMatches accepts registries that omit a variant, but rejects an explicitly different one.
func PlatformMatches(want, osName, arch, variant string) bool {
	parts := strings.Split(want, "/")
	return len(parts) >= 2 && len(parts) <= 3 && parts[0] == osName && NormalizeArch(parts[1]) == NormalizeArch(arch) &&
		(len(parts) == 2 || variant == "" || parts[2] == variant)
}

func platformDescriptors(entries []any, platform string) []string {
	var matches, indexes []string
	for _, entry := range entries {
		m := store.Object(entry)
		p := store.Object(m["platform"])
		arch, osName := store.String(p["architecture"]), store.String(p["os"])
		digest := store.String(m["digest"])
		if digest == "" || arch == "unknown" || osName == "unknown" {
			continue
		}
		if (platform == "" && arch != "") || PlatformMatches(platform, osName, arch, store.String(p["variant"])) {
			matches = append(matches, digest)
		} else if arch == "" && osName == "" && (m["mediaType"] == "application/vnd.oci.image.index.v1+json" || m["mediaType"] == "application/vnd.docker.distribution.manifest.list.v2+json") {
			indexes = append(indexes, digest)
		}
	}
	return append(matches, indexes...)
}

// 索引可继续引用索引。没有平台描述的子索引须逐个展开，直到找到目标平台。
func (r *Registry) platformManifest(ctx context.Context, path, platform string, entries []any, seen map[string]bool, depth int) (store.Row, string, error) {
	if depth > 8 {
		return nil, "", fmt.Errorf("镜像索引嵌套过深")
	}
	for _, digest := range platformDescriptors(entries, platform) {
		if seen[digest] {
			continue
		}
		if len(seen) >= 256 {
			return nil, "", fmt.Errorf("镜像索引超过读取上限")
		}
		seen[digest] = true
		child, h, err := r.Fetch(ctx, path+url.PathEscape(digest))
		if err != nil {
			return nil, "", err
		}
		if child == nil {
			continue
		}
		actual := h.Get("Docker-Content-Digest")
		if sha256Digest.MatchString(digest) && digest != actual {
			return nil, "", ErrManifestDigestMismatch
		}
		if child["manifests"] == nil {
			return child, actual, nil
		}
		child, actual, err = r.platformManifest(ctx, path, platform, store.Array(child["manifests"]), seen, depth+1)
		if err != nil || child != nil {
			return child, actual, err
		}
	}
	return nil, "", nil
}

func (r *Registry) Info(ctx context.Context, repo, tag, platform string) (store.Row, error) {
	if !ValidRepository(repo) {
		return nil, fmt.Errorf("镜像仓库路径无效")
	}
	path := "/v2/" + repo + "/manifests/"
	manifest, headers, err := r.Fetch(ctx, path+url.PathEscape(tag))
	if err != nil {
		return nil, err
	}
	if manifest == nil {
		return nil, ErrImageNotFound
	}
	root := headers.Get("Docker-Content-Digest")
	info := store.Row{"tag": tag, "digest": root, "multi_arch": false}
	info["platform_digest"] = root
	if manifest["manifests"] != nil {
		var child string
		manifest, child, err = r.platformManifest(ctx, path, platform, store.Array(manifest["manifests"]), map[string]bool{root: true}, 1)
		if err != nil {
			return nil, err
		}
		if manifest == nil {
			return nil, ErrPlatformNotFound
		}
		info["multi_arch"], info["platform_digest"] = true, child
	}
	if store.Int(manifest["schemaVersion"]) == 1 {
		info["layers"] = len(store.Array(manifest["fsLayers"]))
		info["architecture"] = NormalizeArch(store.String(manifest["architecture"]))
		info["os"] = "linux"
		return info, nil
	}
	layers := store.Array(manifest["layers"])
	var size int64
	for _, value := range layers {
		size += store.Int(store.Object(value)["size"])
	}
	info["layers"], info["size"] = len(layers), size
	configDigest := store.String(store.Object(manifest["config"])["digest"])
	if configDigest == "" {
		return nil, fmt.Errorf("镜像清单缺少配置摘要")
	}
	var blob store.Row
	cacheKey := repo + "@" + configDigest
	cacheable := sha256Digest.MatchString(configDigest)
	if cacheable {
		blob, _ = r.cachedConfigBlob(cacheKey)
	}
	if blob == nil {
		blob, _, err = r.Fetch(ctx, "/v2/"+repo+"/blobs/"+url.PathEscape(configDigest))
		if err != nil {
			return nil, err
		}
		if blob == nil {
			return nil, fmt.Errorf("镜像配置对象不存在")
		}
		if cacheable {
			r.storeConfigBlob(cacheKey, blob)
		}
	}
	info["architecture"], info["os"] = NormalizeArch(store.String(blob["architecture"])), blob["os"]
	info["created"], info["variant"] = blob["created"], blob["variant"]
	labels := store.Row{}
	for k, v := range store.Object(store.Object(blob["config"])["Labels"]) {
		if strings.HasPrefix(k, "swr-builder.") {
			labels[k] = v
		}
	}
	info["labels"] = labels
	return info, nil
}

var tagPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
var numberPattern = regexp.MustCompile(`\d+`)
var ErrImageTagTaken = errors.New("镜像版本已存在或被构建任务占用")
var ErrImageNotFound = errors.New("镜像版本不存在")
var ErrPlatformNotFound = errors.New("镜像清单中没有匹配的目标平台")

// versionCore splits off a suffix that contains a letter (1.0.0-rc1, 1.0.0-arm64). Such a tag is a
// pre-release or variant of its core version; numeric suffixes such as build numbers stay in the version.
func versionCore(tag string) (string, bool) {
	if i := strings.IndexByte(tag, '-'); i > 0 && strings.IndexFunc(tag[i+1:], unicode.IsLetter) >= 0 {
		return tag[:i], true
	}
	return tag, false
}

func sameNumbers(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.TrimLeft(a[i], "0") != strings.TrimLeft(b[i], "0") {
			return false
		}
	}
	return true
}

// VersionLess orders tags by their numeric segments. When two tags share the same core version, the one
// with a letter suffix sorts first, as a semver pre-release does: 1.0.0-rc1 < 1.0.0.
func VersionLess(a, b string) bool {
	ca, sa := versionCore(a)
	cb, sb := versionCore(b)
	if sa != sb && sameNumbers(numberPattern.FindAllString(ca, -1), numberPattern.FindAllString(cb, -1)) {
		return sa
	}
	aa, bb := numberPattern.FindAllString(a, -1), numberPattern.FindAllString(b, -1)
	for i := 0; i < len(aa) && i < len(bb); i++ {
		x, y := strings.TrimLeft(aa[i], "0"), strings.TrimLeft(bb[i], "0")
		if len(x) != len(y) {
			return len(x) < len(y)
		}
		if x != y {
			return x < y
		}
	}
	if len(aa) != len(bb) {
		return len(aa) < len(bb)
	}
	return a < b
}

// templateZone is the platform's display time zone: a build just after midnight in Beijing must not
// take the previous day's {date} because the container runs in UTC.
var templateZone = func() *time.Location {
	if zone, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return zone
	}
	return time.FixedZone("CST", 8*3600)
}()

// TemplateDate renders {date} for version templates in Asia/Shanghai.
func TemplateDate(at time.Time) string { return at.In(templateZone).Format("20060102") }

func NextTag(tag string, carry bool) string {
	spans := numberPattern.FindAllStringIndex(tag, -1)
	if len(spans) == 0 {
		return tag + ".1"
	}
	chosen := spans[len(spans)-1]
	for i := len(spans) - 1; i >= 0; i-- {
		span := spans[i]
		before, after := byte(0), byte(0)
		if span[0] > 0 {
			before = tag[span[0]-1]
		}
		if span[1] < len(tag) {
			after = tag[span[1]]
		}
		letter := func(c byte) bool { return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' }
		if (!letter(before) || (span[0] == 1 && (before == 'v' || before == 'V'))) && !letter(after) {
			chosen = span
			break
		}
	}
	group := [][]int{chosen}
	if carry {
		pos := chosen[0]
		for pos >= 2 && tag[pos-1] == '.' && tag[pos-2] >= '0' && tag[pos-2] <= '9' {
			end := pos - 1
			start := end
			for start > 0 && tag[start-1] >= '0' && tag[start-1] <= '9' {
				start--
			}
			if start > 0 && ((tag[start-1] >= 'A' && tag[start-1] <= 'Z') || (tag[start-1] >= 'a' && tag[start-1] <= 'z')) && !(start == 1 && (tag[0] == 'v' || tag[0] == 'V')) {
				break
			}
			group = append([][]int{{start, end}}, group...)
			pos = start
		}
	}
	numbers := make([]big.Int, len(group))
	for i, span := range group {
		numbers[i].SetString(tag[span[0]:span[1]], 10)
	}
	one := big.NewInt(1)
	numbers[len(numbers)-1].Add(&numbers[len(numbers)-1], one)
	if carry {
		for i := len(numbers) - 1; i > 0 && numbers[i].Cmp(big.NewInt(9)) > 0; i-- {
			numbers[i].SetInt64(0)
			numbers[i-1].Add(&numbers[i-1], one)
		}
	}
	out := tag
	for i := len(group) - 1; i >= 0; i-- {
		span := group[i]
		value := numbers[i].String()
		width := 1
		if !carry || (span[1]-span[0] > 1 && tag[span[0]] == '0') {
			width = span[1] - span[0]
		}
		if len(value) < width {
			value = strings.Repeat("0", width-len(value)) + value
		}
		out = out[:span[0]] + value + out[span[1]:]
	}
	return out
}
func TemplateTag(template string, tags []string, day string) (string, error) {
	if strings.Count(template, "{seq}") != 1 {
		return "", fmt.Errorf("版本模板必须包含且只包含一个 {seq}")
	}
	rest := strings.ReplaceAll(strings.ReplaceAll(template, "{seq}", ""), "{date}", "")
	if strings.ContainsAny(rest, "{}") {
		return "", fmt.Errorf("版本模板只支持 {seq} 和 {date}")
	}
	pattern := regexp.QuoteMeta(strings.ReplaceAll(template, "{date}", day))
	pattern = strings.ReplaceAll(pattern, regexp.QuoteMeta("{seq}"), "([0-9]+)")
	re, e := regexp.Compile("^" + pattern + "$")
	if e != nil {
		return "", e
	}
	var maxSeq big.Int
	for _, tag := range tags {
		if m := re.FindStringSubmatch(tag); m != nil {
			var seq big.Int
			seq.SetString(m[1], 10)
			if seq.Cmp(&maxSeq) > 0 {
				maxSeq.Set(&seq)
			}
		}
	}
	maxSeq.Add(&maxSeq, big.NewInt(1))
	candidate := strings.ReplaceAll(strings.ReplaceAll(template, "{date}", day), "{seq}", maxSeq.String())
	if !tagPattern.MatchString(candidate) {
		return "", fmt.Errorf("版本模板生成了无效标签")
	}
	return candidate, nil
}

func (r *Registry) repository(app store.Row, org string) (string, error) {
	if store.String(app["organization"]) != "" {
		org = store.String(app["organization"])
	}
	name := strings.TrimSpace(store.String(app["repository"]))
	if RepositoryHasRegistryPrefix(name) || (r.origin != nil && strings.HasPrefix(strings.ToLower(name), strings.ToLower(r.origin.Host)+"/")) {
		return "", fmt.Errorf("请在应用中仅填写组织内的镜像仓库路径，例如 orders/api；不要填写包含仓库域名的完整地址")
	}
	repo := org + "/" + name
	if !ValidRepository(repo) || strings.Contains(org, "/") {
		return "", fmt.Errorf("请配置正确的镜像组织和仓库")
	}
	return repo, nil
}

// RepositoryTags lists the app's tags in one organization, newest version first (tags outside the version rule follow).
// An absent repository lists nothing; it is not an error.
func RepositoryTags(ctx context.Context, r *Registry, app store.Row, org string) ([]string, error) {
	probe := store.Clone(app)
	probe["organization"] = org
	repo, err := r.repository(probe, org)
	if err != nil {
		return nil, err
	}
	tags, err := r.Tags(ctx, repo)
	if err != nil {
		return nil, err
	}
	return OrderedTags(app, tags)
}

// VersionCatalog reads the tag list once. The creation-time rule needs image
// metadata and is resolved by the explicit build preview.
func VersionCatalog(ctx context.Context, r *Registry, app store.Row, org string, reserved []string) (store.Row, error) {
	repo, err := r.repository(app, org)
	if err != nil {
		return nil, err
	}
	tags, err := r.Tags(ctx, repo)
	if err != nil {
		return nil, err
	}
	ordered, err := OrderedTags(app, tags)
	if err != nil {
		return nil, err
	}
	catalog := store.Row{"image_repo": strings.TrimPrefix(strings.TrimPrefix(r.Host, "https://"), "http://") + "/" + repo, "tags": ordered}
	if app["latest_strategy"] == "time" && len(tags) > 0 {
		catalog["preview_required"] = true
		return catalog, nil
	}
	plan, err := planTags(ctx, r, app, repo, "", "", tags, reserved, false)
	if errors.Is(err, ErrImageTagTaken) {
		catalog["suggestion_error"] = "自动生成的版本已被占用，请填写新的目标版本"
		return catalog, nil
	}
	if err != nil {
		return nil, err
	}
	catalog["latest"], catalog["new_tag"] = plan["latest"], plan["new_tag"]
	return catalog, nil
}

// VersionDetails 为应用版本详情读取最新镜像的元数据。已列出的标签可在详情读取失败时独立展示。
func VersionDetails(ctx context.Context, r *Registry, app store.Row, org string, reserved []string) (store.Row, error) {
	repo, err := r.repository(app, org)
	if err != nil {
		return nil, err
	}
	tags, err := r.Tags(ctx, repo)
	if err != nil {
		return nil, err
	}
	plan, infoByTag, err := planTagsWithInfo(ctx, r, app, repo, "", "", tags, reserved, true)
	if err != nil {
		return nil, err
	}
	ordered, err := OrderedTags(app, tags)
	if err != nil {
		return nil, err
	}
	result := store.Row{"tags": ordered, "latest": plan["latest"], "next_tag": plan["new_tag"], "image_repo": plan["image_repo"], "max_layers": app["max_layers"]}
	if latest := store.String(plan["latest"]); latest != "" {
		var info store.Row
		if cached := infoByTag[latest]; cached != nil {
			info = cached
		} else {
			info, err = r.Info(ctx, repo, latest, store.String(app["platform"]))
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			result["warning"] = "读取上一版本详情失败：" + err.Error()
		} else {
			result["latest_info"] = info
		}
	}
	return result, nil
}

func PlanVersion(ctx context.Context, r *Registry, app store.Row, org, mode, tag string, reserved []string) (store.Row, error) {
	state, err := ReadVersionSnapshot(ctx, r, app, org, mode, tag, reserved)
	return state.Plan, err
}

// VersionSnapshot 让版本建议和增量基线使用同一次标签读取及相同的版本/创建时间排序。
type VersionSnapshot struct {
	Plan       store.Row
	Tags       []string
	Candidates []string
	InfoByTag  map[string]store.Row
}

func ReadVersionSnapshot(ctx context.Context, r *Registry, app store.Row, org, mode, tag string, reserved []string) (VersionSnapshot, error) {
	repo, e := r.repository(app, org)
	if e != nil {
		return VersionSnapshot{}, e
	}
	tags, e := r.Tags(ctx, repo)
	if e != nil {
		return VersionSnapshot{}, e
	}
	candidates, infoByTag, err := rankedVersionTags(ctx, r, app, repo, tags, true)
	if err != nil {
		return VersionSnapshot{}, err
	}
	plan, err := planRankedTags(r, app, repo, mode, tag, tags, reserved, candidates)
	return VersionSnapshot{Plan: plan, Tags: tags, Candidates: candidates, InfoByTag: infoByTag}, err
}

func historicalTags(app store.Row, tags []string) ([]string, error) {
	filtered := []string{}
	var filter *regexp.Regexp
	if raw := store.String(app["tag_regex"]); raw != "" {
		var e error
		filter, e = regexp.Compile(raw)
		if e != nil {
			return nil, fmt.Errorf("标签过滤正则无效")
		}
	} else if template := store.String(app["tag_template"]); template != "" {
		pattern := strings.ReplaceAll(regexp.QuoteMeta(template), regexp.QuoteMeta("{date}"), `[0-9]{8}`)
		filter = regexp.MustCompile("^" + strings.ReplaceAll(pattern, regexp.QuoteMeta("{seq}"), `[0-9]+`) + "$")
	}
	for _, v := range tags {
		if v != "latest" && numberPattern.MatchString(v) && (filter == nil || filter.MatchString(v)) {
			filtered = append(filtered, v)
		}
	}
	sort.Slice(filtered, func(i, j int) bool { return VersionLess(filtered[i], filtered[j]) })
	return filtered, nil
}

func OrderedTags(app store.Row, tags []string) ([]string, error) {
	history, err := historicalTags(app, tags)
	if err != nil {
		return nil, err
	}
	slices.Reverse(history)
	matched := make(map[string]bool, len(history))
	for _, tag := range history {
		matched[tag] = true
	}
	var others []string
	for _, tag := range tags {
		if !matched[tag] {
			others = append(others, tag)
		}
	}
	slices.Sort(others)
	return append(history, others...), nil
}

func planTags(ctx context.Context, r *Registry, app store.Row, repo, mode, tag string, tags, reserved []string, readCreationTimes bool) (store.Row, error) {
	plan, _, err := planTagsWithInfo(ctx, r, app, repo, mode, tag, tags, reserved, readCreationTimes)
	return plan, err
}

func planTagsWithInfo(ctx context.Context, r *Registry, app store.Row, repo, mode, tag string, tags, reserved []string, readCreationTimes bool) (store.Row, map[string]store.Row, error) {
	candidates, infoByTag, err := rankedVersionTags(ctx, r, app, repo, tags, readCreationTimes)
	if err != nil {
		return nil, nil, err
	}
	plan, err := planRankedTags(r, app, repo, mode, tag, tags, reserved, candidates)
	return plan, infoByTag, err
}

// maxCreationTimeReads bounds the tags whose creation time is read for latest_strategy=time.
const maxCreationTimeReads = 200

func rankedVersionTags(ctx context.Context, r *Registry, app store.Row, repo string, tags []string, readCreationTimes bool) ([]string, map[string]store.Row, error) {
	filtered, err := historicalTags(app, tags)
	if err != nil {
		return nil, nil, err
	}
	if readCreationTimes && app["latest_strategy"] == "time" {
		// Reading creation times costs a manifest and a config request per tag; only the newest versions can
		// be the latest build, so a long history is not read on every preview and enqueue.
		if len(filtered) > maxCreationTimeReads {
			filtered = filtered[len(filtered)-maxCreationTimeReads:]
		}
		group, reads := errgroup.WithContext(ctx)
		group.SetLimit(6)
		stamps := make([]time.Time, len(filtered))
		infos := make([]store.Row, len(filtered))
		for i, candidate := range filtered {
			if reads.Err() != nil {
				break
			}
			group.Go(func() error {
				info, err := r.Info(reads, repo, candidate, store.String(app["platform"]))
				if err == nil {
					infos[i] = info
					stamps[i] = imageCreated(store.String(info["created"]))
				}
				var problem *RegistryError
				if errors.As(err, &problem) && problem.Code != "REGISTRY_RESPONSE_INVALID" {
					return err
				}
				return reads.Err()
			})
		}
		if err := group.Wait(); err != nil {
			return nil, nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		order := []int{}
		infoByTag := make(map[string]store.Row, len(filtered))
		for i, stamp := range stamps {
			if infos[i] != nil {
				infoByTag[filtered[i]] = infos[i]
			}
			if !stamp.IsZero() {
				order = append(order, i)
			}
		}
		sort.SliceStable(order, func(i, j int) bool { return stamps[order[i]].After(stamps[order[j]]) })
		ranked := make([]string, 0, len(order))
		for _, i := range order {
			ranked = append(ranked, filtered[i])
		}
		return ranked, infoByTag, nil
	}
	slices.Reverse(filtered)
	return filtered, nil, nil
}

func planRankedTags(r *Registry, app store.Row, repo, mode, tag string, tags, reserved, candidates []string) (store.Row, error) {
	var e error
	latest := ""
	if len(candidates) > 0 {
		latest = candidates[0]
	}
	if mode == "" {
		mode = store.String(app["default_mode"])
	}
	if mode == "" {
		mode = "incremental"
	}
	if mode != "full" && mode != "incremental" {
		return nil, fmt.Errorf("构建方式只能为 full 或 incremental")
	}
	used := make(map[string]bool, len(tags)+len(reserved))
	for _, available := range tags {
		used[available] = true
	}
	for _, pending := range reserved {
		used[pending] = true
	}
	if tag == "" {
		if template := store.String(app["tag_template"]); template != "" {
			allTags := make([]string, 0, len(tags)+len(reserved))
			allTags = append(allTags, tags...)
			allTags = append(allTags, reserved...)
			tag, e = TemplateTag(template, allTags, TemplateDate(time.Now()))
			if e != nil {
				return nil, e
			}
		}
		if tag == "" && latest == "" {
			tag = store.String(app["initial_tag"])
			if tag == "" {
				tag = "1.0.0"
			}
		} else if tag == "" {
			tag = NextTag(latest, app["version_increment"] != "last")
		}
		for attempts := 0; used[tag] && attempts < len(used); attempts++ {
			tag = NextTag(tag, app["version_increment"] != "last")
		}
	}
	if !ValidTag(tag) {
		return nil, fmt.Errorf("新版本号格式无效")
	}
	if used[tag] {
		return nil, ErrImageTagTaken
	}
	host := strings.TrimPrefix(strings.TrimPrefix(r.Host, "https://"), "http://")
	return store.Row{"repo_path": repo, "image_repo": host + "/" + repo, "image": host + "/" + repo + ":" + tag, "latest": latest, "new_tag": tag, "mode": mode, "requested_mode": mode, "platform": app["platform"]}, nil
}

func imageCreated(value string) time.Time {
	value = strings.Replace(strings.TrimSpace(value), " ", "T", 1)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05"} {
		if stamp, err := time.Parse(layout, value); err == nil {
			return stamp
		}
	}
	return time.Time{}
}

func Plan(ctx context.Context, r *Registry, app store.Row, org, mode, tag, base string) (store.Row, error) {
	return PlanWithReserved(ctx, r, app, org, mode, tag, base, nil)
}

func PlanWithReserved(ctx context.Context, r *Registry, app store.Row, org, mode, tag, base string, reserved []string) (store.Row, error) {
	repo, e := r.repository(app, org)
	if e != nil {
		return nil, e
	}
	tags, e := r.Tags(ctx, repo)
	if e != nil {
		return nil, e
	}
	if base != "" && !slices.Contains(tags, base) {
		return nil, fmt.Errorf("基础版本在仓库中不存在")
	}
	plan, infoByTag, e := planTagsWithInfo(ctx, r, app, repo, mode, tag, tags, reserved, true)
	if e != nil {
		return nil, e
	}
	mode = store.String(plan["mode"])
	if base == "" {
		base = store.String(plan["latest"])
	}
	notes := []string{}
	baseImage := strings.TrimSpace(store.String(app["base_image"]))
	var baseInfo store.Row
	if mode == "incremental" && base != "" {
		var info store.Row
		if cached := infoByTag[base]; cached != nil {
			info = cached
		} else {
			info, e = r.Info(ctx, repo, base, store.String(app["platform"]))
		}
		if e != nil && ctx.Err() != nil {
			return nil, e
		}
		if e != nil {
			notes = append(notes, "无法读取基础版本详情（已跳过层数核对）："+e.Error())
		}
		baseInfo = info
		max := store.Int(app["max_layers"])
		if e == nil && max > 0 && store.Int(info["layers"]) >= max {
			mode = "full"
			notes = append(notes, "达到层数限制，切换为全量构建")
		} else if digest := store.String(info["digest"]); e == nil && strings.HasPrefix(digest, "sha256:") {
			// Pin the base to what was read now: a tag rewritten before the worker runs must not change the layers.
			baseImage = store.String(plan["image_repo"]) + "@" + digest
			notes = append(notes, "增量基线已固定为 "+base+" 当前的摘要")
		} else {
			baseImage = store.String(plan["image_repo"]) + ":" + base
		}
	} else {
		mode = "full"
	}
	if mode == "full" {
		base = ""
		baseInfo = nil
		refCandidate := baseImage
		if refCandidate != "" && !strings.Contains(refCandidate, "@") {
			if lastSlash := strings.LastIndex(refCandidate, "/"); lastSlash > 0 && !strings.Contains(refCandidate[lastSlash:], ":") {
				refCandidate += ":latest"
			}
		}
		if host, repo, ref, parseErr := ERPImageReference(refCandidate); parseErr == nil && strings.EqualFold(host, strings.TrimPrefix(strings.TrimPrefix(r.Host, "https://"), "http://")) {
			info, err := r.Info(ctx, repo, ref, store.String(app["platform"]))
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				notes = append(notes, "无法读取全量基础镜像详情："+err.Error())
			} else {
				baseInfo = info
			}
		}
	}
	if baseImage == "" && (store.String(app["full_template"]) == "" || strings.Contains(store.String(app["full_template"]), "{{BASE_IMAGE}}")) {
		return nil, fmt.Errorf("全量构建需要基础镜像")
	}
	if baseInfo != nil {
		plan["base_info"] = baseInfo
		if app["platform"] == nil || app["platform"] == "" {
			if !store.Bool(baseInfo["multi_arch"]) {
				plan["expected_arch"] = baseInfo["architecture"]
			}
		}
	}
	plan["mode"], plan["base_tag"], plan["base_image"], plan["notes"] = mode, base, baseImage, notes
	return plan, nil
}
