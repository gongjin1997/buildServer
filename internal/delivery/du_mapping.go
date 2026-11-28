package delivery

import "strings"

// StandardDuToRealDu is XAC's standardDuToRealDuMap (xac-deploy-config SecretExportConstants):
// the baseline (standard) DU name mapped to the runtime DU name used for pcloud_subapp_name.
var StandardDuToRealDu = map[string]string{
	"hah-ae-entryagent":               "ae-entry-agent",
	"hah-ae-pre-processing":           "ae-pre-processing",
	"hah-ahia":                        "ahia-service",
	"hah-ae-accounting-management":    "ae-accounting-management",
	"hah-gl-journalengine-management": "gl-journal-engine-management",
	"hap-apinv-engine-executer":       "invoice_engine_executer",
	"hap-apinv-engine-router":         "invoice_engine_router",
	"hap-apinv-adapter":               "invoice_adapter",
	"hap-appay":                       "hap-appay",
	"hap-apinv-management":            "invoice_management",
	"haps-ipm-enginepanel":            "ipm-enginepanel",
	"haps-ipm-workbench":              "ipm-workbench",
	"har-arr":                         "har-receipt-service",
	"har-ari":                         "har-invoice-service",
	"hcst-cst-adapter":                "hcst-cst-service",
	"hcst-cst-item-costing":           "hcst-item-costing",
	"hcst-cst-txn-costing":            "hcst-txn-costing",
	"hfa-fa":                          "hfa-fa",
	"hfia-fia-query":                  "fia-query",
	"hfia-fia-report":                 "fia-report",
	"aes-metrics":                     "sia-service",
	"aes-etlpipeline":                 "aes-service",
	"aes-metrics-mgt":                 "sia-mgt-service",
	"auds-service":                    "auds-service",
	"hinv-inv-mid-command":            "hinv-inv-mid-command-starter",
	"hinv-inv-mid-query":              "hinv-inv-middle-query-starter",
	"hinv-inv-mid-order":              "hinv-inv-middle-order-starter",
	"hinv-inv-mid-period":             "hinv-inv-middle-period-starter",
	"user-service":                    "user-service",
	"saas-gateway":                    "saas-gateway",
	"ops-dashboard-data-process":      "ops-dashboard-data-process",
	"ops-common-service":              "ops-common-service",
	"cms-service":                     "cms_service",
	"hpjm-pf":                         "pf-service",
	"hpjm-pe":                         "pe-service",
	"hpo-po":                          "hpo-po",
	"hpo-pr":                          "hpo-pr",
	"hprod-wo":                        "s-wo",
	"hprod-item":                      "S_ITEM",
	"hprod-bom":                       "S_BOM",
	"hprod-qm":                        "s-qm",
	"hr-base":                         "hr-meta-platform",
	"hr-termination":                  "hr-termination",
	"hr-transfer":                     "hr-transfer",
	"hr-core":                         "hr-core",
	"hr-onboarding":                   "hr-onboarding",
	"hso-so":                          "hso-so",
	"hso-sn":                          "hso-sn",
	"spm-service":                     "spm-service",
	"hsrm-sc":                         "hsrm-sc-service",
	"hsrm-ss-sr":                      "hsrm-ss-sr-service",
	"hsrm-ss-sp":                      "hsrm-ss-sp-service",
	"hsrm-clm":                        "hsrm-clm-service",
	"hsrm-spe":                        "hsrm-spe-service",
	"htax-tax":                        "htax-tax-service",
	"schedule-fdn":                    "schedule_fdn",
	"attachment":                      "attachment",
	"batch-excel":                     "batch-excel",
	"executor-service":                "executor-service",
	"eprocess-bpm-paas-beta":          "eprocess-bpm-paas",
	"eprocess-bpm-saas-beta":          "eprocess-bpm-saas",
	"ref-data-single-m":               "ref-data-single-m",
	"reference-data-q":                "reference-data-q",
	"permission-m":                    "permission-m",
	"csp-data-m":                      "csp-data-m",
	"employee-data-m":                 "employee-data-m",
	"fin-data-m":                      "fin-data-m",
	"permission-q":                    "permission-q",
	"cache-data-m":                    "cache-data-m",
	"reference-data-m":                "reference-data-m",
	"config-m":                        "config-m",
	"contact-data-m":                  "contact-data-m",
	"renter-q":                        "renter-q",
	"renter-m":                        "xsc-rm-service",
}

// Config delivery profiles select how artifact configuration is rendered into Kubernetes objects.
// XAC's J2C envelope (xac-deploy-meta J2cVO via the Huawei codec) is not implemented, so there is no J2C profile.
const (
	ConfigProfileSpringSecret = "swr-spring-secret"
	ConfigProfileCNNCShared   = "cce-cnnc-shared"
)

func ValidConfigDeliveryProfile(profile string) bool {
	switch strings.TrimSpace(profile) {
	case "", ConfigProfileSpringSecret, ConfigProfileCNNCShared:
		return true
	default:
		return false
	}
}

// EffectiveConfigDeliveryProfile prefers the service profile, then the environment profile.
// Unknown stored values fall back to the default instead of selecting an unsupported renderer.
func EffectiveConfigDeliveryProfile(serviceProfile, envProfile string) string {
	for _, p := range []string{serviceProfile, envProfile} {
		if p = strings.TrimSpace(p); p != "" && ValidConfigDeliveryProfile(p) {
			return p
		}
	}
	return ConfigProfileSpringSecret
}

// ResolveOriginDU returns the explicit origin (baseline) DU, defaulting to the DU name.
func ResolveOriginDU(duName, explicit string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	return strings.TrimSpace(duName)
}

// ResolveRealDU returns the explicit runtime DU name, otherwise XAC's
// standardDuToRealDuMap.getOrDefault(originDu, originDu).
func ResolveRealDU(originDU, explicit string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	origin := strings.TrimSpace(originDU)
	if mapped, ok := StandardDuToRealDu[origin]; ok {
		return mapped
	}
	return origin
}
