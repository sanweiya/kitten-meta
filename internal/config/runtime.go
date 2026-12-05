package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/cx/kitten-meta/internal/atomicfile"
	"gopkg.in/yaml.v3"
)

// BuildRuntime overlays Kitten Meta's runtime settings onto a profile.
// It returns a deep copy; the stored profile is never mutated.
func BuildRuntime(profile map[string]any, s Settings) (map[string]any, error) {
	if profile == nil {
		return nil, fmt.Errorf("配置文件格式无效")
	}
	cfg := deepCopyMap(profile)
	// Strip untrusted inbound, controller, and auth fields that remote
	// subscriptions could otherwise use to expose extra listening ports.
	for _, key := range []string{
		"port",
		"socks-port",
		"redir-port",
		"tproxy-port",
		"listeners",
		"inbounds",
		"authentication",
		"skip-auth-prefixes",
		"external-ui",
		"external-ui-name",
		"external-ui-url",
		"external-controller-tls",
		"external-controller-unix",
		"external-controller-pipe",
		"external-doh-server",
	} {
		delete(cfg, key)
	}
	cfg["mixed-port"] = s.MixedPort
	cfg["allow-lan"] = s.AllowLAN
	cfg["mode"] = s.Mode
	cfg["log-level"] = s.LogLevel
	cfg["ipv6"] = s.IPv6
	cfg["external-controller"] = fmt.Sprintf("127.0.0.1:%d", s.APIPort)
	cfg["secret"] = s.APISecret
	if s.AllowLAN {
		cfg["bind-address"] = "*"
	} else {
		cfg["bind-address"] = "127.0.0.1"
	}
	if _, ok := cfg["unified-delay"]; !ok {
		cfg["unified-delay"] = true
	}
	if _, ok := cfg["tcp-concurrent"]; !ok {
		cfg["tcp-concurrent"] = true
	}
	if _, ok := cfg["find-process-mode"]; !ok {
		cfg["find-process-mode"] = "off"
	}

	profileSection, _ := cfg["profile"].(map[string]any)
	if profileSection == nil {
		profileSection = map[string]any{}
	}
	profileSection["store-selected"] = true
	if _, ok := profileSection["store-fake-ip"]; !ok {
		profileSection["store-fake-ip"] = true
	}
	cfg["profile"] = profileSection

	tun, _ := cfg["tun"].(map[string]any)
	if tun == nil {
		tun = map[string]any{}
	}
	tun["enable"] = s.TUN
	if s.TUN {
		tun["stack"] = s.TUNStack
		tun["auto-route"] = true
		tun["auto-detect-interface"] = true
		if _, ok := tun["strict-route"]; !ok {
			tun["strict-route"] = false
		}
		tun["dns-hijack"] = []any{"any:53", "tcp://any:53"}
		dns, _ := cfg["dns"].(map[string]any)
		if dns == nil {
			dns = map[string]any{}
		}
		dns["enable"] = true
		delete(dns, "listen")
		if _, ok := dns["enhanced-mode"]; !ok {
			dns["enhanced-mode"] = "fake-ip"
		}
		if _, ok := dns["fake-ip-range"]; !ok {
			dns["fake-ip-range"] = "198.18.0.1/16"
		}
		if _, ok := dns["default-nameserver"]; !ok {
			dns["default-nameserver"] = []any{"223.5.5.5", "119.29.29.29"}
		}
		if _, ok := dns["nameserver"]; !ok {
			dns["nameserver"] = []any{"https://doh.pub/dns-query", "https://dns.alidns.com/dns-query"}
		}
		cfg["dns"] = dns
	} else if dns, ok := cfg["dns"].(map[string]any); ok && dns != nil {
		// Prevent untrusted subscriptions from opening DNS listen ports when TUN is off.
		delete(dns, "listen")
		cfg["dns"] = dns
	}
	cfg["tun"] = tun

	proxies := asSlice(cfg["proxies"])
	groups := asSlice(cfg["proxy-groups"])
	providers := asMap(cfg["proxy-providers"])
	if len(proxies) == 0 && len(groups) == 0 && len(providers) == 0 {
		return nil, fmt.Errorf("配置中没有任何代理组或节点，请先导入有效订阅")
	}
	if len(asSlice(cfg["rules"])) == 0 {
		cfg["rules"] = []any{"MATCH,DIRECT"}
	}
	return cfg, nil
}

// WriteRuntime writes the generated config atomically and returns its path.
func WriteRuntime(path string, cfg map[string]any) error {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("生成运行时配置：%w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return atomicfile.WriteFile(path, data, 0o600)
}

// BuildAndWriteRuntime combines BuildRuntime and WriteRuntime.
func BuildAndWriteRuntime(profile map[string]any, s Settings, path string) (string, error) {
	cfg, err := BuildRuntime(profile, s)
	if err != nil {
		return "", err
	}
	if err := WriteRuntime(path, cfg); err != nil {
		return "", err
	}
	return path, nil
}
