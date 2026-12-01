package delivery

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"swr.local/swr-builder/internal/store"
)

//go:embed environment-catalog.json
var catalogData []byte

//go:embed retired-analytics-catalog.json
var retiredAnalyticsData []byte

//go:embed retired-environment-catalog.json
var retiredEnvironmentData []byte

//go:embed ap-seed-catalog.json
var apSeedData []byte

var RetiredAnalyticsCatalog, RetiredEnvironmentCatalog, APSeedCatalog []store.Row

const CatalogVersion = 5

var EnvironmentCatalog []store.Row

type StructuralField struct{ Path, Type, Default string }

var StructuralFields = map[string]StructuralField{
	"image.deploy.replicas":                       {"replicas", "integer", "1"},
	"image.deploy.requests.cpu":                   {"resources.cpu_request", "quantity", "500m"},
	"image.deploy.requests.memory":                {"resources.memory_request", "quantity", "4Gi"},
	"image.deploy.limits.cpu":                     {"resources.cpu_limit", "quantity", "2"},
	"image.deploy.limits.memory":                  {"resources.memory_limit", "quantity", "4Gi"},
	"image.deploy.lifecycle.sleep":                {"workload.pre_stop_seconds", "seconds", "0"},
	"image.deploy.startupProbe.failureThreshold":  {"probes.startupProbe.failureThreshold", "positive", "30"},
	"image.hpa.enable":                            {"hpa.enabled", "boolean", "false"},
	"image.hpa.minReplicas":                       {"hpa.min_replicas", "positive", "1"},
	"image.hpa.maxReplicas":                       {"hpa.max_replicas", "positive", "4"},
	"image.hpa.metrics.cpu.enable":                {"hpa.metrics.cpu.enabled", "boolean", "true"},
	"image.hpa.metrics.cpu.averageUtilization":    {"hpa.metrics.cpu.target", "positive", "70"},
	"image.hpa.metrics.memory.enable":             {"hpa.metrics.memory.enabled", "boolean", "false"},
	"image.hpa.metrics.memory.averageUtilization": {"hpa.metrics.memory.target", "positive", "75"},
	"image.hpa.metrics.jvmMemory.enable":          {"hpa.metrics.jvmMemory.enabled", "boolean", "false"},
	"image.hpa.metrics.jvmMemory.averageValue":    {"hpa.metrics.jvmMemory.target", "quantity", "650m"},
	"image.hpa.metrics.qps.enable":                {"hpa.metrics.qps.enabled", "boolean", "false"},
	"image.hpa.metrics.qps.averageValue":          {"hpa.metrics.qps.target", "quantity", "300"},
	"k8s.daemonSet.requests.cpu":                  {"resources.cpu_request", "quantity", "200m"},
	"k8s.daemonSet.requests.memory":               {"resources.memory_request", "quantity", "300Mi"},
	"k8s.daemonSet.limits.cpu":                    {"resources.cpu_limit", "quantity", ""},
	"k8s.daemonSet.limits.memory":                 {"resources.memory_limit", "quantity", "300Mi"},
}

func init() {
	if err := json.Unmarshal(retiredAnalyticsData, &RetiredAnalyticsCatalog); err != nil {
		panic(err)
	}
	if err := json.Unmarshal(retiredEnvironmentData, &RetiredEnvironmentCatalog); err != nil {
		panic(err)
	}
	if err := json.Unmarshal(apSeedData, &APSeedCatalog); err != nil {
		panic(err)
	}
	if err := json.Unmarshal(catalogData, &EnvironmentCatalog); err != nil {
		panic(err)
	}
	for _, d := range EnvironmentCatalog {
		if d["category"] == "structure" {
			if _, ok := StructuralFields[store.String(d["key"])]; !ok {
				panic("unmapped Kubernetes parameter")
			}
		}
	}
}
func CatalogInitial(d, env store.Row) any {
	switch d["category"] {
	case "request":
		switch d["key"] {
		case "ENVIRONMENT":
			return env["code"]
		case "ENVIRONMENT_UPPER":
			return strings.ToUpper(store.String(env["code"]))
		case "REGION":
			if store.String(env["region"]) != "" {
				return env["region"]
			}
		}
	case "structure":
		if v := StructuralFields[store.String(d["key"])].Default; v != "" {
			return v
		}
	}
	return nil
}
func (f StructuralField) Parse(value string) (any, error) {
	switch f.Type {
	case "boolean":
		if value == "true" || value == "false" {
			return value == "true", nil
		}
	case "quantity":
		if quantity.MatchString(value) {
			return value, nil
		}
	default:
		n, err := strconv.Atoi(value)
		if err == nil && n >= 0 && (f.Type != "positive" || n > 0) {
			return n, nil
		}
	}
	return nil, fmt.Errorf("参数 %s 的值无效", f.Path)
}
func WorkloadKind(spec store.Row) string {
	if spec["mode"] == "image_only" {
		kind := store.String(store.Object(spec["target"])["kind"])
		if kind == "" {
			return "Deployment"
		}
		return kind
	}
	if store.Object(spec["workload"])["kind"] == "DaemonSet" {
		return "DaemonSet"
	}
	return "Deployment"
}
func IsWorkload(kind any) bool { return kind == "Deployment" || kind == "DaemonSet" }
func (f StructuralField) Applies(key, kind string) bool {
	if strings.HasPrefix(key, "k8s.daemonSet.") {
		return kind == "DaemonSet"
	}
	return kind == "Deployment" || key == "image.deploy.lifecycle.sleep" || key == "image.deploy.startupProbe.failureThreshold"
}
