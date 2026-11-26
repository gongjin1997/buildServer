package build

import (
	"strings"
	"testing"

	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/store"
)

func TestRegistryProtocolMatchesDisplayedEndpoint(t *testing.T) {
	for _, test := range []struct {
		address    string
		http, skip bool
		expected   string
	}{
		{"registry.example", false, false, "https://registry.example"},
		{"registry.example", false, true, "https://registry.example"},
		{"registry.example", true, false, "http://registry.example"},
		{"https://registry.example", true, true, "https://registry.example"},
		{"http://registry.example", false, false, "http://registry.example"},
	} {
		cfg := config.RegistryConfig{Server: test.address, Insecure: test.http, InsecureSkipTLSVerify: test.skip}
		endpoint, err := RegistryEndpoint(cfg)
		client := NewRegistry(cfg)
		if err != nil || endpoint != test.expected || client.Host != endpoint {
			t.Fatal(cfg.Server, endpoint, client.Host, err)
		}
	}
}

func TestAppRepositoryRejectsRepeatedRegistryHost(t *testing.T) {
	registry := NewRegistry(config.RegistryConfig{Server: "https://registry.example"})
	for _, input := range []string{"registry.example/team/orders", "registry.example/team/orders/api"} {
		if _, err := VersionCatalog(t.Context(), registry, store.Row{"repository": input}, "team", nil); err == nil || !strings.Contains(err.Error(), "组织内") {
			t.Fatal("full image address must fail before contacting the network", err)
		}
	}
	repo, err := registry.repository(store.Row{"repository": "orders.v2/api"}, "team")
	if err != nil || repo != "team/orders.v2/api" {
		t.Fatal("valid nested repository changed", repo, err)
	}
}
