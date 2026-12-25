package main

import (
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/node"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"testing"
)

func TestHealthAddressUsesConfiguredListener(t *testing.T) {
	for input, want := range map[string]string{":9000": "127.0.0.1:9000", "0.0.0.0:8010": "127.0.0.1:8010", "[::]:9001": "[::1]:9001", "127.0.0.2:8080": "127.0.0.2:8080"} {
		got, err := healthAddress(input)
		if err != nil || got != want {
			t.Fatalf("%s: %s %v", input, got, err)
		}
	}
	if _, err := healthAddress("not-an-address"); err == nil {
		t.Fatal("invalid listener accepted")
	}
}

func TestDurableNativeRolesCannotRestartWithDowngradedTransport(t *testing.T) {
	for _, role := range []string{"Master", "Follower"} {
		identity := &node.Identity{NodeIdentity: store.NodeIdentity{Role: role, Endpoint: "https://site.fleet.invalid"}}
		if err := runtimeIdentityTransport(config.Config{}, identity); err == nil || identity.Role != role {
			t.Fatal("fixed role admitted cleartext or was reset", role, err)
		}
		mode := config.DeploymentBusiness
		if role == "Follower" {
			mode = config.DeploymentStorage
		}
		if err := runtimeIdentityTransport(config.Config{TLSEnabled: true, DeploymentMode: mode}, identity); err != nil {
			t.Fatal(err)
		}
		for _, endpoint := range []string{"", "http://site.fleet.invalid", "https://site.fleet.invalid/path"} {
			identity.Endpoint = endpoint
			if err := runtimeIdentityTransport(config.Config{TLSEnabled: true}, identity); err == nil {
				t.Fatal("invalid durable endpoint admitted", role)
			}
		}
	}
	if err := runtimeIdentityTransport(config.Config{}, &node.Identity{NodeIdentity: store.NodeIdentity{Role: "Standalone"}}); err != nil {
		t.Fatal("HTTP Standalone blocked", err)
	}
}

func TestPersistedMasterCannotStartOnNonstandardPublicHTTPSPort(t *testing.T) {
	identity := &node.Identity{NodeIdentity: store.NodeIdentity{Role: "Master", Endpoint: "https://business.fixture.test:8443"}}
	if err := runtimeIdentityTransport(config.Config{TLSEnabled: true, DeploymentMode: config.DeploymentBusiness}, identity); err == nil {
		t.Fatal("persisted nonstandard public port bypassed startup validation")
	}
	if identity.Endpoint != "https://business.fixture.test:8443" || identity.Role != "Master" {
		t.Fatal("invalid startup silently rewrote identity")
	}
}
