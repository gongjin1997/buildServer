package build

import (
	"archive/zip"
	"crypto/sha256"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"swr.local/swr-builder/internal/store"
)

const ERPProfile = "erp"
const ERPArtifactPath = "/app/cnnc-erp-app.jar"

var repositoryPart = regexp.MustCompile(`^[a-z0-9]+(?:(?:[.]|_|__|[-]+)[a-z0-9]+)*$`)
var registryDomain = regexp.MustCompile(`^[a-z0-9]+(?:[.-][a-z0-9]+)*(?::[0-9]{1,5})?$`)
var sha256Digest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

var registryDomainTLDs = map[string]bool{
	"com": true, "cn": true, "net": true, "org": true, "io": true, "cloud": true,
	"local": true, "internal": true, "gov": true, "edu": true, "invalid": true, "example": true, "dev": true, "corp": true, "lan": true,
}

// RepositoryHasRegistryPrefix 检查路径是否误包含了协议、端口或仓库域名（例如 swr.xxx.cn/org/app）。
// 允许类似 orders.v2/api 的合法多段仓库路径。
func RepositoryHasRegistryPrefix(repo string) bool {
	trimmed := strings.TrimSpace(repo)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return true
	}
	first, rest, hasSlash := strings.Cut(trimmed, "/")
	if !hasSlash || rest == "" {
		return false
	}
	firstLower := strings.ToLower(first)
	if firstLower == "localhost" || strings.Contains(firstLower, ":") {
		return true
	}
	dots := strings.Count(firstLower, ".")
	if dots >= 2 {
		return true
	}
	if dots == 1 {
		if _, tld, ok := strings.Cut(firstLower, "."); ok && registryDomainTLDs[tld] {
			return true
		}
	}
	return false
}

// ValidateAppRepository 校验应用保存的仓库名称（不含仓库域名和协议）。
func ValidateAppRepository(repo string) error {
	trimmed := strings.TrimSpace(repo)
	if RepositoryHasRegistryPrefix(trimmed) {
		return fmt.Errorf("请在应用中仅填写组织内的镜像仓库路径，例如 orders/api；不要填写包含仓库域名的完整地址")
	}
	if !ValidRepository(trimmed) {
		return fmt.Errorf("镜像仓库名称须为小写字母、数字和有效的连接符")
	}
	return nil
}

// DefaultRepository lowercases only the ASCII letters accepted in registry paths.
func DefaultRepository(appName string) string {
	name := []byte(strings.TrimSpace(appName))
	for i, c := range name {
		if c >= 'A' && c <= 'Z' {
			name[i] = c + ('a' - 'A')
		}
	}
	return string(name)
}

func ValidRepository(repo string) bool {
	if repo == "" || len(repo) > 255 {
		return false
	}
	for _, part := range strings.Split(repo, "/") {
		if !repositoryPart.MatchString(part) {
			return false
		}
	}
	return true
}

func ValidTag(tag string) bool { return tagPattern.MatchString(tag) }

// ERPImageReference accepts an explicit registry and a tag or digest.
func ERPImageReference(image string) (host, repository, ref string, err error) {
	host, rest, ok := strings.Cut(image, "/")
	if !ok || !registryDomain.MatchString(host) || (!strings.ContainsAny(host, ".:") && host != "localhost") {
		return "", "", "", fmt.Errorf("基础镜像必须指定有效的仓库域名")
	}
	if u, e := url.Parse("https://" + host); e != nil || u.Host != host {
		return "", "", "", fmt.Errorf("基础镜像仓库域名格式无效")
	}
	repository, ref, pinned := strings.Cut(rest, "@")
	tagged := strings.LastIndex(repository, ":")
	if tagged > strings.LastIndex(repository, "/") {
		tag := repository[tagged+1:]
		repository = repository[:tagged]
		if !ValidTag(tag) {
			return "", "", "", fmt.Errorf("基础镜像版本格式无效")
		}
		if !pinned {
			ref = tag
		}
	}
	if !ValidRepository(repository) || (!pinned && ref == "") || (pinned && !sha256Digest.MatchString(ref)) {
		return "", "", "", fmt.Errorf("基础镜像必须包含有效的仓库路径和版本或 SHA-256 摘要")
	}
	return host, repository, ref, nil
}

func ValidERPArtifactName(name string) bool {
	return len(name) <= 255 && name == strings.TrimSpace(name) &&
		len(name) > len(".jar") && strings.HasSuffix(strings.ToLower(name), ".jar") &&
		safeArtifactPath(name) && !strings.ContainsAny(name, "/\"$*?[]")
}

// CheckERPArtifact reads the archive directory without expanding the package.
func CheckERPArtifact(file io.ReaderAt, size int64) (string, error) {
	if size <= 0 {
		return "", fmt.Errorf("JAR 文件为空")
	}
	archive, err := zip.NewReader(file, size)
	if err != nil || len(archive.File) == 0 {
		return "", fmt.Errorf("上传的文件不是有效的 JAR")
	}
	for _, entry := range archive.File {
		if entry.Name == "META-INF/MANIFEST.MF" && entry.Mode().IsRegular() {
			return ArtifactDigest(io.NewSectionReader(file, 0, size))
		}
	}
	return "", fmt.Errorf("JAR 缺少 META-INF/MANIFEST.MF")
}

func ArtifactDigest(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

// ERPDockerfile writes the fixed ERP Dockerfile. FROM names the base by its version (or by digest when the
// environment pins one); the worker checks that the version still resolves to the digest recorded in the preview.
func ERPDockerfile(base, filename string) (string, error) {
	if _, _, _, err := ERPImageReference(base); err != nil {
		return "", fmt.Errorf("ERP 构建基线必须指定镜像版本或摘要")
	}
	if !ValidERPArtifactName(filename) {
		return "", fmt.Errorf("请选择一个有效的 JAR 文件")
	}
	return "FROM " + base + "\n" +
		"MAINTAINER FAN\n" +
		"WORKDIR /app\n" +
		"COPY --chown=nonroot:nonroot " + store.JSON([]string{filename, "cnnc-erp-app.jar"}) + "\n" +
		"EXPOSE 8080\n" +
		"CMD [\"-jar\",\"/app/cnnc-erp-app.jar\"]\n", nil
}
