package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Regression tests for the old review's phase-0 items fixed in .14 (DESIGN §14.2 OLD-*).

func TestHostSuffixUsesLabelBoundaries(t *testing.T) {
	for host, want := range map[string]bool{
		"api.example.com":        true,
		"example.com":            true,
		"API.EXAMPLE.COM.":       true,
		"evilexample.com":        false,
		"x.attacker-example.com": false,
	} {
		if got := hostWithinSuffix(host, "example.com"); got != want {
			t.Fatalf("%s within example.com = %v", host, got)
		}
	}
	if !hostWithinSuffix("a.example.com", ".example.com") || hostWithinSuffix("a.example.com", "") {
		t.Fatal("a leading dot is optional and an empty suffix admits nothing")
	}
}

func TestReadLogKeepsDenseChineseIntact(t *testing.T) {
	for _, prefix := range []string{"", "a", "ab", "abc"} {
		for _, char := range []string{"中", "😀"} {
			path := filepath.Join(t.TempDir(), "build.log")
			content := prefix + strings.Repeat(char, (300<<10)/len(char))
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			text, offset := "", int64(0)
			for {
				chunk, err := readLog(path, offset)
				if err != nil {
					t.Fatal(err)
				}
				part := store.String(chunk["text"])
				if !utf8.ValidString(part) {
					t.Fatalf("prefix %q %s: chunk at %d splits a character", prefix, char, offset)
				}
				text += part
				offset = store.Int(chunk["offset"])
				if !store.Bool(chunk["has_more"]) {
					break
				}
			}
			if text != content {
				t.Fatalf("prefix %q %s: log text changed across chunks", prefix, char)
			}
		}
	}
}

func TestWholeDayDeployWindow(t *testing.T) {
	policy := store.Row{"deploy_windows": []any{store.Row{"tz": "Asia/Shanghai", "start": "09:00", "end": "09:00", "days": []any{1, 2, 3, 4, 5}}}}
	monday := time.Date(2026, 11, 30, 3, 0, 0, 0, time.FixedZone("CST", 8*3600))
	if err := delivery.PolicyBlock(policy, monday); err != nil {
		t.Fatalf("a window that starts and ends at the same minute covers the whole listed day: %v", err)
	}
	if err := delivery.PolicyBlock(policy, monday.AddDate(0, 0, 5)); err == nil {
		t.Fatal("days outside the window stay blocked")
	}
}

func TestEnvironmentPartialUpdateKeepsProfile(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "局部更新", "code": "partial-env", "tier": "test", "platform": "hcs", "region": "cn-north-1", "description": "说明"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	path := fmt.Sprintf("/api/environments/%d", store.Int(env["id"]))
	status, updated, _ := call(t, s, "PUT", path, store.Row{"name": "局部更新-改名", "tier": "test", "version": env["version"]}, cookie, true)
	if status != 200 || updated["platform"] != "hcs" || updated["region"] != "cn-north-1" || updated["description"] != "说明" {
		t.Fatalf("omitted fields keep their values: %d %v", status, updated)
	}
	if status, body, _ := call(t, s, "PUT", path, store.Row{"name": "x", "tier": "test", "version": updated["version"], "platform": "openshift"}, cookie, true); status != 400 {
		t.Fatalf("unknown platforms are rejected: %d %v", status, body)
	}
}

func TestPasswordFloorIsTheDeliveredBaseline(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	if status, body, _ := call(t, s, "PUT", "/api/system/settings", store.Row{"security": store.Row{"password_min_length": 8}}, cookie, true); status != 400 {
		t.Fatalf("the password floor cannot drop below 10: %d %v", status, body)
	}
	if status, body, _ := call(t, s, "PUT", "/api/system/settings", store.Row{"security": store.Row{"password_min_length": 10}}, cookie, true); status != 200 {
		t.Fatalf("10 is allowed: %d %v", status, body)
	}
}
