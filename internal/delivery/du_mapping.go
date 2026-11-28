package delivery

import "strings"

// StandardDuToRealDu maps XAC standard DU names to concrete runtime DU names when they diverge.
var StandardDuToRealDu = map[string]string{
	"core-apigateway":    "apigateway",
	"core-iam":           "iam",
	"core-iam-console":   "iam-console",
	"core-kms":           "kms",
	"core-configcenter":  "configcenter",
	"core-workflow":      "workflow",
	"core-scheduler":     "scheduler",
	"core-portal":        "portal",
	"core-message":       "message",
	"core-audit":         "audit",
	"core-attachment":    "attachment",
	"core-report":        "report",
	"core-search":        "search",
	"core-dict":          "dict",
	"core-org":           "org",
	"core-tenant":        "tenant",
	"fin-gl":             "gl",
	"fin-ap":             "ap",
	"fin-ar":             "ar",
	"fin-fa":             "fa",
	"fin-budget":         "budget",
	"fin-treasury":       "treasury",
	"fin-cost":           "cost",
	"fin-tax":            "tax",
	"fin-consolidation":  "consolidation",
	"fin-expense":        "expense",
	"fin-invoice":        "invoice",
	"hr-core":            "hr-core",
	"hr-payroll":         "hr-payroll",
	"hr-attendance":      "hr-attendance",
	"hr-performance":     "hr-performance",
	"hr-recruit":         "hr-recruit",
	"hr-training":        "hr-training",
	"scm-procurement":    "procurement",
	"scm-inventory":      "inventory",
	"scm-order":          "order",
	"scm-logistics":      "logistics",
	"scm-supplier":       "supplier",
	"scm-contract":       "contract",
	"mfg-mes":            "mes",
	"mfg-plm":            "plm",
	"mfg-qms":            "qms",
	"mfg-eam":            "eam",
	"prj-pm":             "pm",
	"prj-cost":           "prj-cost",
	"data-governance":    "data-governance",
	"data-integration":   "data-integration",
	"data-analytics":     "data-analytics",
	"lowcode-designer":   "lowcode-designer",
	"lowcode-runtime":    "lowcode-runtime",
	"ops-common-service": "ops-common-service",
}

// ConfigDeliveryProfiles lists the supported K8s config rendering profiles.
const (
	ConfigProfileSpringSecret = "swr-spring-secret"
	ConfigProfileCNNCShared   = "cce-cnnc-shared"
	ConfigProfileXACV2J2C     = "xac-v2-j2c"
)

func ValidConfigDeliveryProfile(profile string) bool {
	switch strings.TrimSpace(profile) {
	case "", ConfigProfileSpringSecret, ConfigProfileCNNCShared, ConfigProfileXACV2J2C:
		return true
	default:
		return false
	}
}

func EffectiveConfigDeliveryProfile(serviceProfile, envProfile string) string {
	if p := strings.TrimSpace(serviceProfile); p != "" {
		return p
	}
	if p := strings.TrimSpace(envProfile); p != "" {
		return p
	}
	return ConfigProfileSpringSecret
}

func ResolveOriginDU(duName, explicit string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	return strings.TrimSpace(duName)
}

func ResolveRealDU(duName, explicit string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	name := strings.TrimSpace(duName)
	if mapped, ok := StandardDuToRealDu[name]; ok {
		return mapped
	}
	return name
}
