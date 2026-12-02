package configartifact

import (
	"archive/zip"
	"bytes"
	"github.com/magiconair/properties"
	"maps"
	"strings"
	"testing"
)

func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for k, v := range files {
		f, err := w.Create(k)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func TestArtifactPackageAndJavaProperties(t *testing.T) {
	files := map[string]string{"config_global/B5/application-global.properties": "# 注释\nhost=${ADDR:http://localhost:8080}\nutf=\\u4e2d\\u6587\nlong=first\\\n  second\n", "config_secret/B4/application-secret.properties": "auth=${PASSWORD}\n"}
	p, err := Read(archive(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != "B5 / B4" || p.Global["long"] != "firstsecond" || p.Global["utf"] != "中文" || p.Secret["auth"] != "${PASSWORD}" {
		t.Fatal("制品解码或版本无效")
	}
	next, _ := Read(archive(t, files))
	if p.Digest != next.Digest {
		t.Fatal("摘要受 ZIP 封装顺序影响")
	}
	m := map[string]string{"alpha": " \n\t多语言🌱\\\nlast", "empty": "", "expr": "${ADDR:http://example.test}"}
	parser := properties.Loader{Encoding: properties.ISO_8859_1, DisableExpansion: true}
	// Validate the wire format with Java’s documented UTF-16 escapes, then read it through our package loader.
	payload := Text(m)
	if !strings.Contains(payload, "\\uD83C\\uDF31") {
		t.Fatal("Unicode 转义失败")
	}
	round, err := Read(archive(t, map[string]string{"config_global/B/application-global.properties": payload}))
	if err != nil || !maps.Equal(m, round.Global) {
		t.Fatal("Unicode 配置包往返失败", err)
	}
	delete(m, "alpha")
	decoded, err := parser.LoadBytes([]byte(Text(m)))
	if err != nil || !maps.Equal(m, decoded.Map()) {
		t.Fatal("属性文本往返失败")
	}
	for _, name := range []string{"../config_global/B5/application-global.properties", "config_global/B2/other", "/absolute", "config_secret/B4/application.txt"} {
		if _, err := Read(archive(t, map[string]string{name: "x=1"})); err == nil {
			t.Fatalf("未拒绝 %q", name)
		}
	}
	files["config_global/B7/application-global.properties"] = "second=1"
	if _, err := Read(archive(t, files)); err == nil {
		t.Fatal("多版本未提示歧义")
	}
}
func TestProjectionLayersAndSensitiveDependencies(t *testing.T) {
	p := &Package{Global: map[string]string{"a": "${INDIRECT}", "auth": "${j2c.old}", "shadow": "${auth}", "option": "${MISSING:${OTHER:value:8080}}", "outside": "${RUNTIME}", "empty": "${EMPTY:replacement}"}, Secret: map[string]string{"auth": "before-${PASSWORD}", "spring_start_class": "App"}}
	vals := map[string]Value{"PASSWORD": {Text: "fixture", Secret: true, Source: "环境锁定"}, "INDIRECT": {Text: "${DOMAIN}", Source: "部署单元"}, "DOMAIN": {Text: "domain.example", Source: "绑定资源"}, "EMPTY": {Text: "", Source: "环境基础值"}}
	lookup := func(k string) (Value, bool, error) { v, ok := vals[k]; return v, ok, nil }
	plan, err := Project(p, lookup, map[string]string{"RUNTIME": "image"}, func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Missing) > 0 || len(plan.Global) != 3 || plan.Global["DOMAIN"] != "domain.example" || plan.Custom["a"] != "${INDIRECT}" || has(plan.Custom, "auth") || has(plan.Custom, "shadow") || strings.Contains(Text(plan.Global), "fixture") {
		t.Fatal(plan)
	}
	private, err := ResolvePrivate(p, plan.Private, lookup)
	if err != nil || private["shadow"] != "before-fixture" || private["spring_start_class"] != "App" {
		t.Fatal("敏感属性没有正确解析", err)
	}
	delete(vals, "PASSWORD")
	plan, err = Project(p, lookup, nil, func(string) bool { return false })
	if err != nil || !plan.Missing["PASSWORD"] || !hasBool(plan.Missing, "RUNTIME") {
		t.Fatal("缺项分类错误", err)
	}
	vals["DOMAIN"] = Value{Text: "${INDIRECT}"}
	if _, err = Project(p, lookup, nil, func(string) bool { return false }); err == nil {
		t.Fatal("未发现间接循环")
	}
}
func hasBool(m map[string]bool, k string) bool { _, ok := m[k]; return ok }

func TestEditableSourcesOfHistoricalArtifact(t *testing.T) {
	old := &Package{GlobalVersion: "old", Global: map[string]string{"message": "中文\nnew line"}, FileDigests: map[string]string{"config_global": "old-digest"}}
	files := old.EditableSources()
	p, err := FromFiles(files, "new")
	if err != nil || !maps.Equal(p.Global, old.Global) || len(files) != 1 || old.FileDigests["config_global"] != "old-digest" {
		t.Fatalf("历史内容派生错误 %v", err)
	}
}

func TestResolvePrivateExpandsNestedSecretReferences(t *testing.T) {
	p := &Package{
		Global: map[string]string{"public_url": "https://${HOST}/api"},
		Secret: map[string]string{"dsn": "${SECRET_WRAPPER}"},
	}
	vals := map[string]Value{
		"HOST":           {Text: "app.example", Source: "环境值"},
		"SECRET_WRAPPER": {Text: "postgres://user:${INNER_PASS}@${HOST}:5432/db", Secret: true, Source: "敏感配置"},
		"INNER_PASS":     {Text: "top-secret", Secret: true, Source: "敏感配置"},
	}
	lookup := func(k string) (Value, bool, error) { v, ok := vals[k]; return v, ok, nil }
	plan, err := Project(p, lookup, nil, func(string) bool { return false })
	if err != nil || len(plan.Missing) != 0 {
		t.Fatalf("Project should resolve nested secret references: plan=%+v err=%v", plan, err)
	}
	priv, err := ResolvePrivate(p, plan.Private, lookup)
	if err != nil || priv["dsn"] != "postgres://user:top-secret@app.example:5432/db" {
		t.Fatalf("ResolvePrivate failed nested expansion: priv=%v err=%v", priv, err)
	}
	delete(vals, "INNER_PASS")
	plan, err = Project(p, lookup, nil, func(string) bool { return false })
	if err != nil || !plan.Missing["INNER_PASS"] {
		t.Fatalf("Project should detect missing nested secret key INNER_PASS: plan=%+v err=%v", plan, err)
	}
}

func TestKeyAcceptsSpringListIndexes(t *testing.T) {
	for _, key := range []string{"meta.comp.message.mqs.sendTopicConfigs[0].topic", "list[12]", "a.b-c_d"} {
		if !Key.MatchString(key) {
			t.Fatalf("%s must be accepted", key)
		}
	}
	for _, key := range []string{"[0]", "a[x]", "a[12345]", "a b", "a]", "a[0"} {
		if Key.MatchString(key) {
			t.Fatalf("%s must be rejected", key)
		}
	}
}
