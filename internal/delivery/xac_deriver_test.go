package delivery

import (
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestDeriveXACConfigMultiSchemaAndMiddleware(t *testing.T) {
	bindings := []BoundResourceInput{
		{
			ID: 1, Type: "gauss_user", Name: "db-primary", Order: 0,
			Attrs: store.Row{
				"servers":  store.Row{"value": "10.0.1.10:8000,10.0.1.11:8000", "secret": false},
				"database": store.Row{"value": "erp_db", "secret": false},
				"schema":   store.Row{"value": "erp_core", "secret": false},
				"user":     store.Row{"value": "core_user", "secret": false},
				"password": store.Row{"value": "cipher-p0", "secret": true},
			},
		},
		{
			ID: 2, Type: "gauss_user", Name: "db-secondary", Order: 1,
			Attrs: store.Row{
				"host":     store.Row{"value": "10.0.2.20", "secret": false},
				"port":     store.Row{"value": 8000, "secret": false},
				"database": store.Row{"value": "erp_rpt", "secret": false},
				"schema":   store.Row{"value": "rpt_schema", "secret": false},
				"user":     store.Row{"value": "rpt_user", "secret": false},
				"password": store.Row{"value": "cipher-p1", "secret": true},
			},
		},
		{
			ID: 3, Type: "redis", Name: "cache",
			Attrs: store.Row{"host": store.Row{"value": "10.0.3.30", "secret": false}, "port": store.Row{"value": 6379, "secret": false}},
		},
		{
			ID: 4, Type: "mqs", Name: "rmq",
			Attrs: store.Row{
				"nameserver":       store.Row{"value": "10.0.4.40:9876", "secret": false},
				"destination_dc":   store.Row{"value": "dc1", "secret": false},
				"destination_zone": store.Row{"value": "az1", "secret": false},
			},
		},
	}
	derived := DeriveXACConfig(bindings, store.Row{"appId": "c0000000000000000000000000000055", "serviceCode": "hzs"}, map[string]string{"SERVER_SSL_ENABLED": "true"})
	byKey := map[string]DerivedConfigEntry{}
	for _, d := range derived {
		byKey[d.Key] = d
	}
	if byKey["DATASOURCE_URL"].Value != "jdbc:opengauss://10.0.1.10:8000,10.0.1.11:8000/erp_db?currentSchema=erp_core" {
		t.Fatalf("primary DATASOURCE_URL mismatch: %#v", byKey["DATASOURCE_URL"])
	}
	if byKey["DATASOURCE_URL_1"].Value != "jdbc:opengauss://10.0.2.20:8000/erp_rpt?currentSchema=rpt_schema" {
		t.Fatalf("secondary DATASOURCE_URL_1 mismatch: %#v", byKey["DATASOURCE_URL_1"])
	}
	if !byKey["GAUSS_PASSWORD"].Secret || byKey["GAUSS_PASSWORD"].Ciphertext != "cipher-p0" {
		t.Fatalf("primary GAUSS_PASSWORD mismatch: %#v", byKey["GAUSS_PASSWORD"])
	}
	if !byKey["GAUSS_PASSWORD_1"].Secret || byKey["GAUSS_PASSWORD_1"].Ciphertext != "cipher-p1" {
		t.Fatalf("secondary GAUSS_PASSWORD_1 mismatch: %#v", byKey["GAUSS_PASSWORD_1"])
	}
	if byKey["REDIS_URL"].Value != "10.0.3.30:6379" || byKey["MQS_SERVER"].Value != "10.0.4.40:9876" || byKey["ERP_MQ_DESTINATIONDC"].Value != "dc1" {
		t.Fatalf("middleware derivations mismatch: %#v", byKey)
	}
	if byKey["SERVER_PORT"].Value != "8443" {
		t.Fatalf("SERVER_PORT TLS switch mismatch: %#v", byKey["SERVER_PORT"])
	}
	if byKey["serviceCode.to.appId"].Value != "hzs:c0000000000000000000000000000055" {
		t.Fatalf("serviceCode.to.appId mismatch: %#v", byKey["serviceCode.to.appId"])
	}
}

func TestExpandPlaceholdersRecursiveAndTaintGuard(t *testing.T) {
	got, err := ExpandPlaceholders(map[string]string{
		"HOST":     "api.erp.local",
		"PORT":     "8443",
		"BASE_URL": "https://${HOST}:${PORT}/${MISSING_KEY:v1}",
		"CALLBACK": "${BASE_URL}/cb?pod=${POD_IP}",
	}, map[string]bool{"DB_PASS": true})
	if err != nil {
		t.Fatal(err)
	}
	if got["CALLBACK"] != "https://api.erp.local:8443/v1/cb?pod=${POD_IP}" {
		t.Fatalf("unexpected expansion: %q", got["CALLBACK"])
	}
	// Taint guard: ordinary referencing secret MUST fail
	if _, err := ExpandPlaceholders(map[string]string{"LEAK": "pwd=${DB_PASS}"}, map[string]bool{"DB_PASS": true}); err == nil || !strings.Contains(err.Error(), "禁止引用敏感配置键") {
		t.Fatalf("expected taint error, got: %v", err)
	}
	// Cycle detection
	if _, err := ExpandPlaceholders(map[string]string{"A": "${B}", "B": "${A}"}, nil); err == nil || !strings.Contains(err.Error(), "循环引用") {
		t.Fatalf("expected cycle error, got: %v", err)
	}
}
