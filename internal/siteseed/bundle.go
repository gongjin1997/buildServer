// Package siteseed reads the site seed bundle: the environments a site wants on a new database.
// It does not touch the database or the network; the server applies a loaded bundle.
package siteseed

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	Format   = "swr-site-seed-v1"
	Manifest = "site-seed.json"

	// GlobalFile and InfrastructureFile are the two property files of the shared configuration package.
	// A value without a file is an input of the standard templates that services created on the platform render with.
	GlobalFile         = "application-global.properties"
	InfrastructureFile = "application-iac.properties"

	maxManifestBytes = 8 << 20
	maxBaselineBytes = 5 << 20
	maxEnvironments  = 32
	maxValues        = 5000
)

var (
	nameRule    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	codeRule    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	keyRule     = regexp.MustCompile(`^[A-Za-z0-9_#{}][A-Za-z0-9_.#{}-]{0,127}$`)
	projectRule = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	slotRule    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	digestRule  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Bundle is the decoded manifest. Digest identifies the manifest bytes that were read.
type Bundle struct {
	Format       string        `json:"format"`
	Name         string        `json:"name"`
	Environments []Environment `json:"environments"`
	Digest       string        `json:"-"`
	dir          string
}

type Environment struct {
	Code        string            `json:"code"`
	Name        string            `json:"name"`
	Tier        string            `json:"tier"`
	Description string            `json:"description"`
	Arch        string            `json:"arch"`
	Slice       string            `json:"slice"`
	DockerEnv   string            `json:"docker_env"`
	Region      string            `json:"region"`
	Cluster     string            `json:"cluster"`
	Baseline    *File             `json:"baseline"`
	Shared      []Value           `json:"shared"`
	Projects    []Project         `json:"projects"`
	Slots       map[string]string `json:"slots"`
}

// File names a file beside the manifest and pins its content.
type File struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
}

// Value is one shared property or standard template render input. A nil Value with Secret set
// declares a key whose value the site must enter itself; a bundle never carries credentials.
type Value struct {
	Key         string  `json:"key"`
	File        string  `json:"file"`
	Value       *string `json:"value"`
	Secret      bool    `json:"secret"`
	Description string  `json:"description"`
	Group       string  `json:"group"`
	Flow        string  `json:"flow"`
}

// Project carries the values one project uses where they differ from the environment.
type Project struct {
	Project string  `json:"project"`
	Name    string  `json:"name"`
	Shared  []Value `json:"shared"`
}

// Load reads the bundle in dir. A directory without a manifest yields (nil, nil).
func Load(dir string) (*Bundle, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, nil
	}
	raw, err := readLimited(filepath.Join(dir, Manifest), maxManifestBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取铺底包失败：%w", err)
	}
	var b Bundle
	if err = json.Unmarshal(raw, &b); err != nil {
		return nil, fmt.Errorf("铺底包 %s 不是有效的 JSON", Manifest)
	}
	sum := sha256.Sum256(raw)
	b.Digest, b.dir = hex.EncodeToString(sum[:]), dir
	if err = b.validate(); err != nil {
		return nil, err
	}
	return &b, nil
}

func (b *Bundle) validate() error {
	if b.Format != Format {
		return fmt.Errorf("铺底包格式须为 %s", Format)
	}
	if !nameRule.MatchString(b.Name) {
		return fmt.Errorf("铺底包名称无效")
	}
	if len(b.Environments) == 0 || len(b.Environments) > maxEnvironments {
		return fmt.Errorf("铺底包须包含 1–%d 个环境", maxEnvironments)
	}
	codes := map[string]bool{}
	for i := range b.Environments {
		e := &b.Environments[i]
		code := strings.ToLower(e.Code)
		if !codeRule.MatchString(e.Code) || codes[code] {
			return fmt.Errorf("环境编码重复或无效：%s", e.Code)
		}
		codes[code] = true
		if strings.TrimSpace(e.Name) == "" || len(e.Name) > 100 {
			return fmt.Errorf("环境 %s 缺少名称", e.Code)
		}
		if e.Tier != "dev" && e.Tier != "test" && e.Tier != "prod" {
			return fmt.Errorf("环境 %s 的级别须为 dev、test 或 prod", e.Code)
		}
		if e.Baseline != nil {
			if filepath.Base(e.Baseline.File) != e.Baseline.File || !strings.HasSuffix(e.Baseline.File, ".json") || !digestRule.MatchString(e.Baseline.SHA256) {
				return fmt.Errorf("环境 %s 的集群快照引用无效", e.Code)
			}
		}
		if err := validValues(e.Code, e.Shared); err != nil {
			return err
		}
		projects := map[string]bool{}
		total := len(e.Shared)
		for _, p := range e.Projects {
			if !projectRule.MatchString(p.Project) || projects[p.Project] {
				return fmt.Errorf("环境 %s 的项目标识重复或无效：%s", e.Code, p.Project)
			}
			projects[p.Project] = true
			if err := validValues(e.Code+" / "+p.Project, p.Shared); err != nil {
				return err
			}
			total += len(p.Shared)
		}
		if total > maxValues {
			return fmt.Errorf("环境 %s 的配置项超过 %d 个", e.Code, maxValues)
		}
		for requirement, name := range e.Slots {
			if !slotRule.MatchString(requirement) || strings.TrimSpace(name) == "" || len(name) > 128 {
				return fmt.Errorf("环境 %s 的资源项无效：%s", e.Code, requirement)
			}
		}
	}
	return nil
}

func validValues(owner string, values []Value) error {
	seen := map[string]bool{}
	for _, v := range values {
		if !keyRule.MatchString(v.Key) || seen[v.Key] {
			return fmt.Errorf("%s 的配置键重复或无效：%s", owner, v.Key)
		}
		seen[v.Key] = true
		if v.File != "" && v.File != GlobalFile && v.File != InfrastructureFile {
			return fmt.Errorf("%s 的配置键 %s 须归属共享配置包的属性文件", owner, v.Key)
		}
		if v.Secret && v.Value != nil {
			return fmt.Errorf("%s 的敏感键 %s 不能携带值", owner, v.Key)
		}
		if !v.Secret && v.Value == nil {
			return fmt.Errorf("%s 的配置键 %s 缺少值", owner, v.Key)
		}
		if v.Value != nil && len(*v.Value) > 64<<10 || len(v.Description) > 512 || len(v.Group) > 64 {
			return fmt.Errorf("%s 的配置键 %s 内容过长", owner, v.Key)
		}
	}
	return nil
}

// BaselineInput returns the cluster snapshot input of an environment after checking its digest.
func (b *Bundle) BaselineInput(e Environment) ([]byte, error) {
	if e.Baseline == nil {
		return nil, nil
	}
	raw, err := readLimited(filepath.Join(b.dir, e.Baseline.File), maxBaselineBytes)
	if err != nil {
		return nil, fmt.Errorf("读取环境 %s 的集群快照失败：%w", e.Code, err)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != e.Baseline.SHA256 {
		return nil, fmt.Errorf("环境 %s 的集群快照与铺底包记录的摘要不一致", e.Code)
	}
	return raw, nil
}

func readLimited(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%s 不是普通文件或超过 %d MiB", filepath.Base(path), limit>>20)
	}
	return os.ReadFile(path)
}
