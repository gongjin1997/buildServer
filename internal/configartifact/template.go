package configartifact

import _ "embed"

//go:embed erp-global.properties
var erpGlobal []byte

//go:embed erp-secret.properties
var erpSecret []byte

func ERPTemplate() (*Package, error) {
	return FromFiles(map[string][]byte{"config_global": erpGlobal, "config_secret": erpSecret}, "template")
}
