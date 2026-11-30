package offline

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// Probe checks the published port directly (bypassing HTTP proxy env vars),
// including database readiness and the requested frontend.
// When release is set the process must also report it, which tells a backend-only update from the old process.
func Probe(origin, indexPath, release string) error {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{Timeout: 4 * time.Second, Transport: transport}
	defer transport.CloseIdleConnections()
	get := func(path string) ([]byte, error) {
		resp, err := client.Get(origin + path)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s 返回 HTTP %d", path, resp.StatusCode)
		}
		return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	}
	health, err := get("/healthz")
	if err != nil {
		return err
	}
	var state struct{ Status, Release string }
	if json.Unmarshal(health, &state) != nil || state.Status != "ok" {
		return fmt.Errorf("数据库健康检查失败")
	}
	if release != "" && state.Release != release {
		return fmt.Errorf("运行中的发布号为 %q，预期 %q", state.Release, release)
	}
	index, err := os.ReadFile(indexPath)
	if err != nil {
		return err
	}
	got, err := get("/login")
	if err != nil {
		return err
	}
	if len(index) == 0 || !bytes.Equal(got, index) {
		return fmt.Errorf("登录页与目标版本不一致")
	}
	return nil
}
