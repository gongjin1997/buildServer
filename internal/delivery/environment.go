package delivery

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"swr.local/swr-builder/internal/store"
)

const DockerSecretType = "kubernetes.io/dockerconfigjson"
const LegacyDockerSecretType = "kubernetes.io/dockercfg"

func PullSecretValid(live store.Row) bool {
	switch live["type"] {
	case DockerSecretType:
		contents, err := base64.StdEncoding.DecodeString(store.String(store.Object(live["data"])[".dockerconfigjson"]))
		var config struct {
			Auths map[string]json.RawMessage `json:"auths"`
		}
		return err == nil && json.Unmarshal(contents, &config) == nil && len(config.Auths) > 0
	case LegacyDockerSecretType:
		contents, err := base64.StdEncoding.DecodeString(store.String(store.Object(live["data"])[".dockercfg"]))
		var auths map[string]json.RawMessage
		return err == nil && json.Unmarshal(contents, &auths) == nil && len(auths) > 0
	default:
		return false
	}
}
func kubeMissing(e error) bool { k, ok := e.(*KubeError); return ok && k.Status == 404 }
func (k *KubeClient) EnsureNamespace(ctx context.Context, name string) (string, error) {
	path := "/api/v1/namespaces"
	obj, e := k.Do(ctx, "GET", path+"/"+url.PathEscape(name), nil)
	if e == nil {
		if store.Object(obj["metadata"])["deletionTimestamp"] != nil {
			return "", fmt.Errorf("命名空间正在删除")
		}
		return "已复用", nil
	}
	if !kubeMissing(e) {
		return "", e
	}
	_, e = k.Do(ctx, "POST", path, store.Row{"apiVersion": "v1", "kind": "Namespace", "metadata": store.Row{"name": name}})
	return "已创建", e
}
func (k *KubeClient) EnsurePullSecret(ctx context.Context, namespace, name, owner string, credentials store.Row) (string, error) {
	path := "/api/v1/namespaces/" + url.PathEscape(namespace) + "/secrets"
	target := path + "/" + url.PathEscape(name)
	live, e := k.Do(ctx, "GET", target, nil)
	if e != nil && !kubeMissing(e) {
		return "", e
	}
	if credentials == nil {
		if e != nil {
			return "", fmt.Errorf("指定的拉取 Secret 不存在")
		}
		if !PullSecretValid(live) {
			return "", fmt.Errorf("指定对象不是有效的镜像拉取 Secret")
		}
		return "已引用", nil
	}
	labels := store.Row{"app.kubernetes.io/managed-by": "swr-builder", "swr-builder/environment": owner}
	host := store.String(credentials["server"])
	auth := base64.StdEncoding.EncodeToString([]byte(store.String(credentials["username"]) + ":" + store.String(credentials["password"])))
	encoded := base64.StdEncoding.EncodeToString([]byte(store.JSON(store.Row{"auths": store.Row{host: store.Row{"auth": auth}}})))
	meta := store.Row{"name": name, "namespace": namespace, "labels": labels}
	body := store.Row{"kind": "Secret", "apiVersion": "v1", "metadata": meta, "type": DockerSecretType, "data": store.Row{".dockerconfigjson": encoded}}
	if kubeMissing(e) {
		_, e = k.Do(ctx, "POST", path, body)
		return "已创建", e
	}
	existing := store.Object(live["metadata"])
	actual := store.Object(existing["labels"])
	if actual["app.kubernetes.io/managed-by"] != "swr-builder" || actual["swr-builder/environment"] != owner || live["type"] != DockerSecretType {
		return "", fmt.Errorf("同名 Secret 已存在且不属于此环境，可改用引用模式")
	}
	if store.Object(live["data"])[".dockerconfigjson"] == encoded {
		return "已核对", nil
	}
	if store.String(existing["resourceVersion"]) == "" {
		return "", fmt.Errorf("集群未提供 Secret 版本")
	}
	data := store.Object(live["data"])
	data[".dockerconfigjson"] = encoded
	live["data"] = data
	_, e = k.Do(ctx, "PUT", target, live)
	return "已更新", e
}
