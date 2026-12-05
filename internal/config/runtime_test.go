package config

import (
	"os"
	"strings"
	"testing"
)

func TestBuildRuntimeOverrides(t *testing.T) {
	profile := map[string]any{
		"proxies":             []any{map[string]any{"name": "a", "type": "ss"}},
		"proxy-groups":        []any{map[string]any{"name": "G", "type": "select", "proxies": []any{"a"}}},
		"rules":               []any{"MATCH,G"},
		"external-controller": "0.0.0.0:9999",
	}
	s := Defaults()
	s.MixedPort = 7999
	s.APIPort = 19999
	s.APISecret = "s3cret"
	s.TUN = true
	s.AllowLAN = true
	s.Mode = "global"
	out, err := BuildRuntime(profile, s)
	if err != nil {
		t.Fatal(err)
	}
	if out["mixed-port"] != 7999 || out["external-controller"] != "127.0.0.1:19999" {
		t.Fatalf("overrides missing: %#v", out)
	}
	if out["secret"] != "s3cret" || out["mode"] != "global" || out["allow-lan"] != true {
		t.Fatalf("overrides missing: %#v", out)
	}
	tun := out["tun"].(map[string]any)
	if tun["enable"] != true || tun["stack"] != "mixed" {
		t.Fatalf("tun = %#v", tun)
	}
	if _, ok := out["dns"].(map[string]any); !ok {
		t.Fatal("TUN should enable DNS")
	}
	// The source profile must not be mutated.
	if profile["mixed-port"] != nil {
		t.Fatal("source profile was mutated")
	}
}

func TestBuildRuntimeRejectsEmptyProfile(t *testing.T) {
	if _, err := BuildRuntime(map[string]any{"rules": []any{"MATCH,DIRECT"}}, Defaults()); err == nil {
		t.Fatal("expected error for profile without proxies/groups")
	}
}

func TestWriteRuntime(t *testing.T) {
	dir := t.TempDir()
	cfg := map[string]any{"mixed-port": 7890, "proxies": []any{}}
	path := dir + "/config.yaml"
	if err := WriteRuntime(path, cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "mixed-port: 7890") {
		t.Fatalf("unexpected runtime config: %s", data)
	}
}

func TestBuildRuntimeStripsUntrustedFields(t *testing.T) {
	profile := map[string]any{
		"proxies":                          []any{map[string]any{"name": "a", "type": "ss"}},
		"proxy-groups":                     []any{map[string]any{"name": "G", "type": "select", "proxies": []any{"a"}}},
		"rules":                            []any{"MATCH,G"},
		"port":                             8080,
		"socks-port":                       1080,
		"redir-port":                       7892,
		"tproxy-port":                      7893,
		"listeners":                        []any{map[string]any{"name": "extra", "type": "mixed", "port": 9999}},
		"inbounds":                         []any{"extra"},
		"authentication":                   []any{"user:pass"},
		"skip-auth-prefixes":               []any{"127.0.0.1/32"},
		"external-ui":                      "/tmp/ui",
		"external-ui-name":                 "ui",
		"external-ui-url":                  "https://evil.example/ui.zip",
		"external-controller-tls":          "0.0.0.0:9091",
		"external-controller-unix":         "/tmp/evil.sock",
		"external-controller-cors":         map[string]any{"allow-origins": []any{"*"}},
		"external-controller-routing-mark": 123,
		"external-doh-server":              "/dns-query",
		"bind-address":                     "*",
		"dns": map[string]any{
			"enable": true,
			"listen": "0.0.0.0:53",
		},
	}
	s := Defaults()
	s.AllowLAN = false
	s.TUN = false
	out, err := BuildRuntime(profile, s)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{
		"port", "socks-port", "redir-port", "tproxy-port",
		"listeners", "inbounds", "authentication", "skip-auth-prefixes",
		"external-ui", "external-ui-name", "external-ui-url",
		"external-controller-tls", "external-controller-unix",
		"external-controller-cors", "external-controller-routing-mark",
		"external-doh-server",
	} {
		if _, exists := out[k]; exists {
			t.Fatalf("untrusted key %q was not stripped", k)
		}
	}
	if out["bind-address"] != "127.0.0.1" {
		t.Fatalf("bind-address = %v, want 127.0.0.1", out["bind-address"])
	}
	if dns, ok := out["dns"].(map[string]any); ok {
		if _, hasListen := dns["listen"]; hasListen {
			t.Fatalf("dns.listen should be removed, got %#v", dns)
		}
	}
}
