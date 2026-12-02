// Package configartifact reads versioned application configuration separately from image build inputs.
package configartifact

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"golang.org/x/text/encoding/charmap"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/magiconair/properties"
)

const MaxArchive = 4 << 20
const MaxFile = 512 << 10

var versionName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+-]{0,99}$`)

// Key also accepts Spring list indexes such as sendTopicConfigs[0].topic, which ERP artifacts use.
var Key = regexp.MustCompile(`^[a-zA-Z0-9_](?:[a-zA-Z0-9_.-]|\[[0-9]{1,4}\]){0,199}$`)

type Package struct {
	PrivateGlobal                                 []string `json:",omitempty"`
	Version, GlobalVersion, SecretVersion, Digest string
	Global, Secret                                map[string]string
	FileDigests                                   map[string]string
	Sources                                       map[string][]byte `json:",omitempty"`
}

func Read(content []byte) (*Package, error) {
	if len(content) > MaxArchive {
		return nil, fmt.Errorf("配置压缩包超过 4 MiB")
	}
	z, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil || len(z.File) > 16 {
		return nil, fmt.Errorf("配置制品 ZIP 格式或文件数量无效")
	}
	files := map[string][]byte{}
	versions := map[string]string{}
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if path.Clean(name) != name || name == "." || name == ".." || strings.HasPrefix(name, "../") || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") {
			return nil, fmt.Errorf("配置包包含无效路径")
		}
		parts := strings.Split(name, "/")
		if f.FileInfo().IsDir() {
			continue
		}
		if !f.Mode().IsRegular() || len(parts) != 3 || !versionName.MatchString(parts[1]) {
			return nil, fmt.Errorf("文件须位于 config_global 或 config_secret 的版本目录")
		}
		group := parts[0]
		if (group != "config_global" || parts[2] != "application-global.properties") && (group != "config_secret" || parts[2] != "application-secret.properties") {
			return nil, fmt.Errorf("配置包包含无法识别的文件")
		}
		if _, ok := files[group]; ok {
			return nil, fmt.Errorf("每个配置包只能包含一个 %s 版本", group)
		}
		if f.UncompressedSize64 > MaxFile {
			return nil, fmt.Errorf("配置文件展开后超过 512 KiB")
		}
		r, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("配置文件无法读取")
		}
		b, err := io.ReadAll(io.LimitReader(r, MaxFile+1))
		r.Close()
		if err != nil || len(b) > MaxFile {
			return nil, fmt.Errorf("配置文件损坏或超限")
		}
		files[group] = b
		versions[group] = parts[1]
	}
	return readFiles(files, versions)
}

// SourceText decodes Java properties for editing without changing the stored source bytes.
func SourceText(b []byte) string {
	text := bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	if utf8.Valid(text) {
		return string(text)
	}
	decoded, _ := charmap.ISO8859_1.NewDecoder().Bytes(text)
	return string(decoded)
}

func FromFiles(files map[string][]byte, version string) (*Package, error) {
	return readFiles(files, map[string]string{"config_global": version, "config_secret": version})
}

func readFiles(files map[string][]byte, versions map[string]string) (*Package, error) {
	p := &Package{Global: map[string]string{}, Secret: map[string]string{}, FileDigests: map[string]string{}, Sources: files}
	for _, group := range slices.Sorted(maps.Keys(files)) {
		b := files[group]
		if group != "config_global" && group != "config_secret" {
			return nil, fmt.Errorf("无法识别的配置文件类型")
		}
		version := versions[group]
		if !versionName.MatchString(version) {
			return nil, fmt.Errorf("请填写有效的制品版本（1 至 100 位字母、数字及 ._+-）")
		}
		if len(b) > MaxFile {
			return nil, fmt.Errorf("配置文件超过 512 KiB")
		}
		name := "application-" + strings.TrimPrefix(group, "config_") + ".properties"
		loader := properties.Loader{Encoding: properties.UTF8, DisableExpansion: true}
		parsed, err := loader.LoadBytes(joinUnicodePairs([]byte(SourceText(b))))
		if err != nil {
			return nil, fmt.Errorf("%s 不是有效的 Java properties 文件", name)
		}
		values := parsed.Map()
		if len(values) > 6000 {
			return nil, fmt.Errorf("单个配置文件最多 6000 项")
		}
		for k, v := range values {
			if !Key.MatchString(k) {
				return nil, fmt.Errorf("%s 含有无效属性名", name)
			}
			if _, err = Walk(v, nil); err != nil {
				return nil, fmt.Errorf("%s 的属性 %s 含有无效表达式", name, k)
			}
		}
		if group == "config_global" {
			p.GlobalVersion, p.Global = version, values
		} else {
			p.SecretVersion, p.Secret = version, values
		}
		p.FileDigests[group] = fmt.Sprintf("%x", sha256.Sum256(b))
	}
	if len(p.FileDigests) == 0 {
		return nil, fmt.Errorf("未找到应用配置制品")
	}
	p.Version = p.GlobalVersion
	if p.Version == "" {
		p.Version = p.SecretVersion
	} else if p.SecretVersion != "" && p.SecretVersion != p.Version {
		p.Version += " / " + p.SecretVersion
	}
	h := sha256.New()
	for _, k := range slices.Sorted(maps.Keys(p.FileDigests)) {
		fmt.Fprintf(h, "%s\n%s\n", k, p.FileDigests[k])
	}
	fmt.Fprintf(h, "%s\n%s", p.GlobalVersion, p.SecretVersion)
	p.Digest = fmt.Sprintf("%x", h.Sum(nil))
	return p, nil
}

// EditableSources reconstructs properties only for versions stored before raw files were retained.
func (p *Package) EditableSources() map[string][]byte {
	if p.Sources != nil {
		return maps.Clone(p.Sources)
	}
	out := map[string][]byte{}
	if p.GlobalVersion != "" {
		out["config_global"] = []byte(Text(p.Global))
	}
	if p.SecretVersion != "" {
		out["config_secret"] = []byte(Text(p.Secret))
	}
	return out
}

// Java properties encode supplementary characters as two UTF-16 escapes.
func joinUnicodePairs(raw []byte) []byte {
	var out bytes.Buffer
	for i := 0; i < len(raw); {
		if raw[i] == '\\' && i+1 < len(raw) {
			if raw[i+1] == '\\' {
				out.Write(raw[i : i+2])
				i += 2
				continue
			}
			if i+12 <= len(raw) && raw[i+1] == 'u' && raw[i+6] == '\\' && raw[i+7] == 'u' {
				hi, a := strconv.ParseUint(string(raw[i+2:i+6]), 16, 16)
				lo, b := strconv.ParseUint(string(raw[i+8:i+12]), 16, 16)
				if a == nil && b == nil && hi >= 0xd800 && hi <= 0xdbff && lo >= 0xdc00 && lo <= 0xdfff {
					out.WriteRune(utf16.DecodeRune(rune(hi), rune(lo)))
					i += 12
					continue
				}
			}
		}
		out.WriteByte(raw[i])
		i++
	}
	return out.Bytes()
}

// Walk preserves Spring expressions unless the visitor supplies a replacement.
// Defaults may themselves contain expressions or colons (for example a URL).
type Reference struct {
	Key, Default string
	HasDefault   bool
}

func Walk(value string, visitor func(Reference) (string, bool, error)) (string, error) {
	var out strings.Builder
	for {
		i := strings.Index(value, "${")
		if i < 0 {
			out.WriteString(value)
			return out.String(), nil
		}
		out.WriteString(value[:i])
		start := i + 2
		end := start
		depth := 1
		colon := -1
		for ; end < len(value); end++ {
			switch value[end] {
			case '$':
				if end+1 < len(value) && value[end+1] == '{' {
					depth++
					end++
				}
			case '}':
				depth--
			case ':':
				if depth == 1 && colon < 0 {
					colon = end
				}
			}
			if depth > 48 {
				return "", fmt.Errorf("表达式嵌套过深")
			}
			if depth == 0 {
				break
			}
		}
		if depth != 0 {
			return "", fmt.Errorf("表达式未闭合")
		}
		stop := end
		if colon >= 0 {
			stop = colon
		}
		ref := Reference{Key: value[start:stop], HasDefault: colon >= 0}
		if !Key.MatchString(ref.Key) {
			return "", fmt.Errorf("表达式键无效")
		}
		if colon >= 0 {
			ref.Default = value[colon+1 : end]
		}
		original := value[i : end+1]
		if visitor != nil {
			replacement, yes, err := visitor(ref)
			if err != nil {
				return "", err
			}
			if yes {
				original = replacement
			}
		}
		if len(original) > 1<<20 || out.Len()+len(original) > 1<<20 {
			return "", fmt.Errorf("展开后的属性超过 1 MiB")
		}
		out.WriteString(original)
		value = value[end+1:]
	}
}

func References(values map[string]string) map[string]bool {
	refs := map[string]bool{}
	var scan func(string)
	scan = func(s string) {
		_, _ = Walk(s, func(r Reference) (string, bool, error) {
			refs[r.Key] = true
			if r.HasDefault {
				scan(r.Default)
			}
			return "", false, nil
		})
	}
	for _, v := range values {
		scan(v)
	}
	return refs
}

// Text emits deterministic Java properties, including leading spaces, multiline values and Unicode.
func Text(values map[string]string) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(values)) {
		b.WriteString(k)
		b.WriteByte('=')
		for i, r := range values[k] {
			switch r {
			case '\\':
				b.WriteString("\\\\")
			case '\t':
				b.WriteString("\\t")
			case '\r':
				b.WriteString("\\r")
			case '\n':
				b.WriteString("\\n")
			case '\f':
				b.WriteString("\\f")
			case ' ':
				if i == 0 {
					b.WriteByte('\\')
				}
				b.WriteRune(r)
			default:
				if r < 32 || r > 126 {
					for _, u := range utf16.Encode([]rune{r}) {
						fmt.Fprintf(&b, "\\u%04X", u)
					}
				} else {
					b.WriteRune(r)
				}
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
