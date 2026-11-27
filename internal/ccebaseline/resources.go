package ccebaseline

import (
	"crypto/sha256"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var cloudID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
var elbClass = regexp.MustCompile(`^[a-z]{1,32}$`)
var ingressClass = regexp.MustCompile(`^[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?$`)
var listenerMaster = regexp.MustCompile(`^[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?/[a-z0-9](?:[-a-z0-9.]{0,251}[a-z0-9])?$`)

func (a *analyzer) resources(namespaces []namespace) {
	resources := map[string]Resource{}
	for _, ns := range namespaces {
		for _, ing := range ns.Ingresses {
			src := source(ns.Name, "Ingress", ing.Name)
			for _, cert := range strings.Split(str(ing.ELB["kubernetes.io/elb.tls-certificate-ids"]), ",") {
				cert = strings.TrimSpace(cert)
				if cert == "" {
					continue
				}
				if !cloudID.MatchString(cert) || unsafeValue(cert) {
					a.warn(src + ": ELB 证书 ID 无效，未采用")
					continue
				}
				key := "elb_certificate/" + cert
				resources[key] = Resource{Key: key, Name: "elb-certificate-" + cert, Type: "elb_certificate", Attributes: object{"instance_id": cert}}
			}
			id := str(ing.ELB["kubernetes.io/elb.id"])
			if id == "" {
				continue
			}
			class := str(ing.ELB["kubernetes.io/elb.class"])
			portText, _ := scalar(ing.ELB["kubernetes.io/elb.port"])
			port, err := strconv.Atoi(portText)
			if !cloudID.MatchString(id) || unsafeValue(id) || !elbClass.MatchString(class) || err != nil || port < 1 || port > 65535 {
				a.warn(src + ": ELB ID/class/port 不完整或无效，资源待确认，未生成可应用资源")
				continue
			}
			// Resource 没有 Pending 字段；省略不完整资源，防止父端默认 cce。
			if !ingressClass.MatchString(ing.IngressClassName) {
				a.warn(src + ": ingress_class 缺失或无效，ELB 资源待确认，禁止猜测默认值")
				continue
			}
			attrs := object{"instance_id": id, "elb_class": class, "ingress_class": ing.IngressClassName, "port": port}
			if master := str(ing.ELB["kubernetes.io/elb.listener-master-ingress"]); master != "" {
				if !listenerMaster.MatchString(master) {
					a.warn(src + ": listener_master_ingress 无效，ELB 资源待确认")
					continue
				}
				attrs["listener_master_ingress"] = master
			}
			// 同实例不同监听参数是不同语义；只去除完全相同的资源配置。
			b, _ := json.Marshal(attrs)
			sum := sha256.Sum256(b)
			key := "elb/" + id + "/" + strconv.Itoa(port) + "/" + fmtDigest(sum[:8])
			resources[key] = Resource{Key: key, Name: "elb-" + id + "-" + strconv.Itoa(port) + "-" + fmtDigest(sum[:4]), Type: "elb", Attributes: attrs}
		}
	}
	for _, k := range keys(resources) {
		a.plan.Resources = append(a.plan.Resources, resources[k])
	}
}

func fmtDigest(b []byte) string {
	const chars = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = chars[v>>4]
		out[i*2+1] = chars[v&15]
	}
	return string(out)
}
