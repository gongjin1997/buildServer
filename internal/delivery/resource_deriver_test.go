package delivery

import (
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestDeriveResourceConfigMultiSchemaAndMiddleware(t *testing.T) {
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
			ID: 4, Type: "mqs", Name: "erp-mqs",
			Attrs: store.Row{
				"servers":          store.Row{"value": "10.0.4.40:9776;10.0.4.41:9776", "secret": false},
				"destination_dc":   store.Row{"value": "dc1", "secret": false},
				"destination_zone": store.Row{"value": "az1", "secret": false},
			},
		},
	}
	derived := DeriveResourceConfig(bindings, store.Row{"appId": "c0000000000000000000000000000055", "opAccount": "op_hzs"}, map[string]string{"TLS_ENABLE": "true"})
	byKey := map[string]DerivedConfigEntry{}
	for _, d := range derived {
		byKey[d.Key] = d
	}
	want := map[string]string{
		"GAUSS_IP_PORT":             "10.0.1.10:8000,10.0.1.11:8000",
		"GAUSS_URL":                 "jdbc:opengauss://10.0.1.10:8000,10.0.1.11:8000/erp_db",
		"DATASOURCE_URL":            "jdbc:opengauss://10.0.1.10:8000,10.0.1.11:8000/erp_db?currentSchema=erp_core",
		"DATASOURCE_URL_1":          "jdbc:opengauss://10.0.2.20:8000/erp_rpt?currentSchema=rpt_schema",
		"GAUSS_USERNAME":            "core_user",
		"DATASOURCE_USERNAME":       "core_user",
		"GAUSS_USERNAME_1":          "rpt_user",
		"REDIS_URL":                 "10.0.3.30:6379",
		"MQS_SERVER":                "10.0.4.40:9776;10.0.4.41:9776",
		"ERP_MQ_DESTINATIONDC":      "dc1",
		"ERPMQ_MQS_DESTINATIONZONE": "az1",
		"APP_ID":                    "c0000000000000000000000000000055",
		"PROJECT_ID":                "c0000000000000000000000000000055",
		"IAM_OP_ACCOUNT":            "op_hzs",
		"SERVER_PORT":               "8443",
	}
	for key, value := range want {
		if got := byKey[key]; got.Secret || got.Value != value {
			t.Fatalf("%s = %#v, want %q", key, got, value)
		}
	}
	for key, cipher := range map[string]string{"GAUSS_PASSWORD": "cipher-p0", "DATASOURCE_PASSWORD": "cipher-p0", "GAUSS_PASSWORD_1": "cipher-p1"} {
		if got := byKey[key]; !got.Secret || got.Ciphertext != cipher {
			t.Fatalf("%s = %#v, want secret ciphertext %q", key, got, cipher)
		}
	}
	for _, invented := range []string{"IAM_ACCOUNT", "ERP_MQ_DESTINATIONZONE", "serviceCode.to.appId", "KAFKA_INSTANCE_ID", "IAM_ENTERPRISE"} {
		if _, ok := byKey[invented]; ok {
			t.Fatalf("%s is not a derived configuration key", invented)
		}
	}
	if plain := DeriveResourceConfig(nil, nil, map[string]string{}); len(plain) != 1 || plain[0].Key != "SERVER_PORT" || plain[0].Value != "8003" {
		t.Fatalf("SERVER_PORT defaults to 8003 without TLS: %#v", plain)
	}
}

// A unit binding the reference platform's chain — Gauss 集群, database, user and schema — has one datasource: the
// schema's, with the cluster's servers, not one per binding.
func TestDeriveDatasourceFromNamedDatabaseChain(t *testing.T) {
	val := func(v string) store.Row { return store.Row{"value": v, "secret": false} }
	cluster := BoundResourceInput{ID: 1, Type: "gauss_cluster", Name: "gauss-cluster-sit15", Attrs: store.Row{"servers": val("10.0.0.5:8000,10.0.0.6:8000")}}
	db := BoundResourceInput{ID: 2, Type: "gauss_db", Name: "erp_db_sit15", Attrs: store.Row{"database": val("erp_db_sit15"), "port": val("5432")}, Ancestors: []int64{1}}
	user := BoundResourceInput{ID: 3, Type: "gauss_user", Name: "orders_sit", Attrs: store.Row{"user": val("orders_sit"), "database": val("erp_db_sit15"), "password": store.Row{"value": "enc:v2:fixture", "secret": true}}, Ancestors: []int64{2}}
	schema := BoundResourceInput{ID: 4, Type: "gauss_schema", Name: "orders", Attrs: store.Row{"schema": val("orders"), "database": val("erp_db_sit15"), "user": val("orders_sit"), "password": store.Row{"value": "enc:v2:fixture", "secret": true}}, Ancestors: []int64{2, 3}}
	got := map[string]DerivedConfigEntry{}
	for _, e := range DeriveResourceConfig([]BoundResourceInput{cluster, db, user, schema}, nil, map[string]string{"SERVER_PORT": "8003"}) {
		got[e.Key] = e
	}
	if got["DATASOURCE_URL"].Value != "jdbc:opengauss://10.0.0.5:8000,10.0.0.6:8000/erp_db_sit15?currentSchema=orders" || got["GAUSS_USERNAME"].Value != "orders_sit" ||
		got["GAUSS_PASSWORD"].Ciphertext != "enc:v2:fixture" || got["GAUSS_IP_PORT"].Value != "10.0.0.5:8000,10.0.0.6:8000" {
		t.Fatal(got)
	}
	for key := range got {
		if strings.HasSuffix(key, "_1") {
			t.Fatal("one schema is one datasource", key)
		}
	}
}
