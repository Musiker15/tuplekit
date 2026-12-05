// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDefaultIsValid(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	if !c.ListenIsLocal() {
		t.Fatal("default listen address must be local")
	}
}

func TestLoadFileAndEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := `
listen = "127.0.0.1:9000"
public_url = "https://example.com/db/"
data_dir = "/srv/tk"
trusted_proxies = ["10.0.0.0/8"]

[session]
idle_timeout = "10m"

[[oidc.role_mapping]]
group = "dba"
role = "admin"
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TUPLEKIT_DATA_DIR", "/env/dir")
	t.Setenv("TUPLEKIT_ALLOWED_HOSTS", "db.internal, 10.1.0.0/16")
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.DataDir != "/env/dir" {
		t.Errorf("env must override file, got %q", c.DataDir)
	}
	if c.BasePath() != "/db" || c.Origin() != "https://example.com" {
		t.Errorf("base path %q origin %q", c.BasePath(), c.Origin())
	}
	if c.Session.IdleTimeout.Duration != 10*time.Minute {
		t.Errorf("idle timeout %v", c.Session.IdleTimeout)
	}
	if len(c.Connections.AllowedHosts) != 2 {
		t.Errorf("allowed hosts %v", c.Connections.AllowedHosts)
	}
	if !c.IsTrustedProxy(netip.MustParseAddr("10.2.3.4"), false) {
		t.Error("10.2.3.4 must be trusted")
	}
	if c.IsTrustedProxy(netip.MustParseAddr("192.168.1.1"), false) {
		t.Error("192.168.1.1 must not be trusted")
	}
	if c.IsTrustedProxy(netip.Addr{}, true) {
		t.Error("unix peers are only trusted when listed")
	}
}

func TestUnknownKeyFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.toml")
	if err := os.WriteFile(path, []byte("lisen = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("typo in key must fail")
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]func(*Config){
		"http on public host": func(c *Config) { c.PublicURL = "http://db.example.com" },
		"bad listen":          func(c *Config) { c.Listen = "8080" },
		"bad proxy":           func(c *Config) { c.TrustedProxies = []string{"nope"} },
		"idle above absolute": func(c *Config) { c.Session.IdleTimeout = Duration{48 * time.Hour} },
		"oidc without secret": func(c *Config) { c.OIDC.Enabled, c.OIDC.Issuer, c.OIDC.ClientID = true, "https://id", "tk" },
		"oidc unknown role": func(c *Config) {
			c.OIDC = OIDCConfig{Enabled: true, Issuer: "https://id", ClientID: "a", ClientSecret: "b", RoleMappings: []RoleMapping{{Group: "g", Role: "root"}}}
		},
		"unknown audit forward": func(c *Config) { c.Audit.Forward = "kafka" },
		"query in public url":   func(c *Config) { c.PublicURL = "https://x.example/?a=1" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := Default()
			mutate(&c)
			if err := c.Validate(); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestRoleMappingEnv(t *testing.T) {
	c := Default()
	err := c.applyEnv(func(k string) string {
		if k == "TUPLEKIT_OIDC_ROLE_MAPPING" {
			return "dba=admin, devs=developer"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.OIDC.RoleMappings) != 2 || c.OIDC.RoleMappings[1].Role != "developer" {
		t.Fatalf("mappings %+v", c.OIDC.RoleMappings)
	}
}
