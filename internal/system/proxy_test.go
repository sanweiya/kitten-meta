package system

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cx/kitten-meta/internal/paths"
)

func TestGVariantString(t *testing.T) {
	cases := map[string]string{
		"'manual'":    "manual",
		"manual":      "manual",
		"'127.0.0.1'": "127.0.0.1",
	}
	for in, want := range cases {
		if got := gvariantString(in); got != want {
			t.Fatalf("gvariantString(%q)=%q", in, got)
		}
	}
}

func TestEnvProxyValues(t *testing.T) {
	v := envProxyValues(7900)
	if v["http_proxy"] != "http://127.0.0.1:7900" || v["HTTPS_PROXY"] != "http://127.0.0.1:7900" {
		t.Fatalf("values = %#v", v)
	}
	if v["all_proxy"] != "socks5://127.0.0.1:7900" {
		t.Fatalf("socks = %q", v["all_proxy"])
	}
}

func TestEnvBackendBackupAndRestorePreservesExistingVars(t *testing.T) {
	cfgHome := t.TempDir()
	stateDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)

	sysVars := map[string]string{
		"http_proxy": "http://127.0.0.1:8888",
		"no_proxy":   "corp.local",
	}
	sp := &SystemProxy{
		paths:   paths.Paths{State: stateDir},
		backend: BackendEnv,
		lookPath: func(string) (string, error) {
			return "", os.ErrNotExist
		},
		runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "systemctl" && len(args) >= 2 && args[0] == "--user" {
				switch args[1] {
				case "show-environment":
					var b strings.Builder
					for k, v := range sysVars {
						b.WriteString(k + "=" + v + "\n")
					}
					return []byte(b.String()), nil
				case "set-environment":
					for _, kv := range args[2:] {
						if k, v, ok := strings.Cut(kv, "="); ok {
							sysVars[k] = v
						}
					}
				case "unset-environment":
					for _, k := range args[2:] {
						delete(sysVars, k)
					}
				}
			}
			return nil, nil
		},
	}
	sp.detectOnce.Do(func() {})

	if _, err := sp.Apply(7900); err != nil {
		t.Fatal(err)
	}
	if sysVars["http_proxy"] != "http://127.0.0.1:7900" || sysVars["HTTPS_PROXY"] != "http://127.0.0.1:7900" {
		t.Fatalf("unexpected applied env: %#v", sysVars)
	}
	msg, err := sp.Disable()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "恢复") {
		t.Fatalf("expected restore message, got %q", msg)
	}
	if sysVars["http_proxy"] != "http://127.0.0.1:8888" || sysVars["no_proxy"] != "corp.local" {
		t.Fatalf("pre-existing user proxy vars were not restored: %#v", sysVars)
	}
	if _, exists := sysVars["HTTPS_PROXY"]; exists {
		t.Fatalf("newly added proxy var was not unset: %#v", sysVars)
	}
	if _, err := os.Stat(filepath.Join(cfgHome, "environment.d", "90-kitten-meta-proxy.conf")); !os.IsNotExist(err) {
		t.Fatalf("env file should be removed, err=%v", err)
	}
}
