package build

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"swr.local/swr-builder/internal/store"

	"golang.org/x/text/encoding/simplifiedchinese"
)

var placeholder = regexp.MustCompile(`\{\{\s*([A-Za-z_]+)\s*\}\}`)
var ownerPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+(?::[A-Za-z0-9_.-]+)?$`)

func safeArtifactPath(name string) bool {
	if name == "" || name == "." || path.IsAbs(name) || strings.ContainsAny(name, "\\:\x00\r\n") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." || part == "." || part == "" {
			return false
		}
	}
	return true
}

// PrepareContext 仅向 Docker 暴露制品和 Dockerfile，临时认证文件始终位于上下文之外。
func PrepareContext(dir string, app store.Row, files []any, maxBytes int64) (contextDir string, err error) {
	contextDir, err = os.MkdirTemp(dir, "context-")
	if err != nil {
		return "", err
	}
	createdDir := contextDir
	defer func() {
		if err != nil {
			os.RemoveAll(createdDir)
		}
	}()
	if app["build_profile"] == ERPProfile {
		if err = prepareERPContext(dir, contextDir, files, maxBytes); err != nil {
			return "", err
		}
		return contextDir, nil
	}
	destDir := filepath.Join(contextDir, "files")
	if err = os.Mkdir(destDir, 0755); err != nil {
		return "", err
	}
	remaining, count := maxBytes, 0
	write := func(name string, in io.Reader) error {
		if !safeArtifactPath(name) {
			return fmt.Errorf("制品包含不安全路径: %s", name)
		}
		count++
		if count > 10000 {
			return fmt.Errorf("展开后的文件数超过 10000")
		}
		target := filepath.Join(destDir, filepath.FromSlash(name))
		if e := os.MkdirAll(filepath.Dir(target), 0755); e != nil {
			return e
		}
		out, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if e != nil {
			return fmt.Errorf("制品路径重复或无法写入: %s", name)
		}
		n, e := io.Copy(out, io.LimitReader(in, remaining+1))
		closeErr := out.Close()
		remaining -= n
		if remaining < 0 {
			return fmt.Errorf("制品展开后体积超过限制")
		}
		if e != nil {
			return e
		}
		return closeErr
	}
	for _, item := range files {
		name := store.String(store.Object(item)["name"])
		if !safeArtifactPath(name) || strings.Contains(name, "/") {
			return "", fmt.Errorf("上传文件名无效")
		}
		source := filepath.Join(dir, "files", name)
		info, e := os.Lstat(source)
		if e != nil || !info.Mode().IsRegular() {
			return "", fmt.Errorf("构建制品不存在或不是普通文件")
		}
		if store.Bool(app["extract_zip"]) && strings.HasSuffix(strings.ToLower(name), ".zip") {
			archive, e := zip.OpenReader(source)
			if e != nil {
				return "", fmt.Errorf("%s 不是有效 ZIP 文件", name)
			}
			e = func() error {
				defer archive.Close()
				if len(archive.File) == 0 || len(archive.File) > 10000 {
					return fmt.Errorf("ZIP 为空或文件数量过多")
				}
				for _, member := range archive.File {
					entry := member.Name
					if member.NonUTF8 {
						if decoded, e := simplifiedchinese.GBK.NewDecoder().String(entry); e == nil {
							entry = decoded
						}
					}
					entry = strings.ReplaceAll(entry, "\\", "/")
					if !safeArtifactPath(strings.TrimSuffix(entry, "/")) {
						return fmt.Errorf("ZIP 包含不安全路径")
					}
					if member.Mode().IsDir() {
						dirPath := strings.TrimSuffix(entry, "/")
						if dirPath != "" {
							if err := os.MkdirAll(filepath.Join(destDir, filepath.FromSlash(dirPath)), 0755); err != nil {
								return err
							}
						}
						continue
					}
					if !member.Mode().IsRegular() || member.UncompressedSize64 > uint64(remaining) {
						return fmt.Errorf("ZIP 包含链接、特殊文件或体积超过限制")
					}
					in, e := member.Open()
					if e != nil {
						return e
					}
					e = write(entry, in)
					in.Close()
					if e != nil {
						return e
					}
				}
				return nil
			}()
			if e != nil {
				return "", e
			}
		} else {
			dest := name
			if len(files) == 1 && store.String(app["target_name"]) != "" {
				dest = store.String(app["target_name"])
			}
			in, e := os.Open(source)
			if e != nil {
				return "", e
			}
			e = write(dest, in)
			in.Close()
			if e != nil {
				return "", e
			}
		}
	}
	if count == 0 {
		return "", fmt.Errorf("构建制品为空")
	}
	return contextDir, nil
}

func prepareERPContext(dir, contextDir string, files []any, maxBytes int64) error {
	if len(files) != 1 {
		return fmt.Errorf("ERP 构建只接受一个 JAR 文件")
	}
	metadata := store.Object(files[0])
	name := store.String(metadata["name"])
	if !ValidERPArtifactName(name) {
		return fmt.Errorf("JAR 文件名无效")
	}
	source := filepath.Join(dir, "files", name)
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("构建制品不存在或不是普通文件")
	}
	if info.Size() > maxBytes || info.Size() != store.Int(metadata["size"]) {
		return fmt.Errorf("JAR 大小与任务记录不符或超过构建限制")
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(filepath.Join(contextDir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	digest, err := ArtifactDigest(io.TeeReader(io.LimitReader(in, maxBytes+1), out))
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if digest != store.String(metadata["digest"]) {
		return fmt.Errorf("JAR 摘要与任务记录不符")
	}
	return closeErr
}

func RenderDockerfile(app, job store.Row) (string, error) {
	if job["build_profile"] == ERPProfile {
		files := store.Array(job["files"])
		if len(files) != 1 {
			return "", fmt.Errorf("ERP 构建只接受一个 JAR 文件")
		}
		return ERPDockerfile(store.String(job["base_image"]), store.String(store.Object(files[0])["name"]))
	}
	target := store.String(app["target_dir"])
	if target == "" {
		target = "/app"
	}
	if !strings.HasPrefix(target, "/") || strings.ContainsAny(target, "\x00\r\n\"\\") {
		return "", fmt.Errorf("目标目录无效")
	}
	for _, part := range strings.Split(target, "/") {
		if part == ".." {
			return "", fmt.Errorf("目标目录不能包含上级路径")
		}
	}
	flag := ""
	if owner := store.String(app["chown"]); owner != "" {
		if !ownerPattern.MatchString(owner) {
			return "", fmt.Errorf("制品属主格式无效")
		}
		flag = "--chown=" + owner + " "
	}
	copyFiles := "COPY " + flag + store.JSON([]string{"files/", strings.TrimRight(target, "/") + "/"})
	values := map[string]string{"BASE_IMAGE": store.String(job["base_image"]), "COPY_FILES": copyFiles, "TARGET_DIR": target, "NEW_TAG": store.String(job["new_tag"]), "TAG": store.String(job["new_tag"]), "PREV_TAG": store.String(job["prev_tag"]), "IMAGE": store.String(job["image"]), "APP_NAME": store.String(job["app_name"])}
	template := store.String(app[store.String(job["mode"])+"_template"])
	if template == "" {
		template = "FROM {{BASE_IMAGE}}\n"
		if job["mode"] == "full" {
			template += "WORKDIR {{TARGET_DIR}}\n"
		}
		template += "{{COPY_FILES}}\n"
	}
	var err error
	text := placeholder.ReplaceAllStringFunc(strings.ReplaceAll(template, "\r\n", "\n"), func(match string) string {
		key := strings.ToUpper(placeholder.FindStringSubmatch(match)[1])
		value, ok := values[key]
		if !ok {
			err = fmt.Errorf("Dockerfile 模板包含未知变量: %s", key)
		}
		return value
	})
	if err != nil {
		return "", err
	}
	return strings.TrimRight(text, "\n") + "\n", nil
}
