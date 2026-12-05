package core

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/paths"
)

func TestParseVersion(t *testing.T) {
	cases := map[string]string{
		"Mihomo Meta v1.19.34 linux amd64": "v1.19.34",
		"no version":                       "",
	}
	for in, want := range cases {
		if got := ParseVersion(in); got != want {
			t.Fatalf("ParseVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsNewer(t *testing.T) {
	cases := []struct {
		current, latest string
		want            bool
	}{
		{"", "v1.0.0", true},
		{"v1.0.0", "v1.0.0", false},
		{"v1.0.0", "v1.0.1", true},
		{"v1.2.0", "v1.10.0", true},
		{"v2.0.0", "v1.9.9", false},
	}
	for _, c := range cases {
		if got := IsNewer(c.current, c.latest); got != c.want {
			t.Fatalf("IsNewer(%q,%q)=%v want %v", c.current, c.latest, got, c.want)
		}
	}
}

func TestSelectAsset(t *testing.T) {
	assets := []any{
		map[string]any{"name": "mihomo-linux-amd64-go1.22-v1.19.0.gz", "browser_download_url": "bad", "size": float64(1)},
		map[string]any{"name": "mihomo-linux-amd64-compatible-v1.19.34.gz", "browser_download_url": "good", "size": float64(2)},
	}
	name, url, size := selectAsset(assets, "amd64", "v1.19.34")
	if name != "mihomo-linux-amd64-compatible-v1.19.34.gz" || url != "good" || size != 2 {
		t.Fatalf("selectAsset = %q %q %d", name, url, size)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// TestStartWithRealMihomo is an opt-in integration test:
//
//	KITTEN_META_TEST_MIHOMO=/path/to/mihomo go test ./internal/core -run RealMihomo -v
func TestStartWithRealMihomo(t *testing.T) {
	binary := os.Getenv("KITTEN_META_TEST_MIHOMO")
	if binary == "" {
		t.Skip("set KITTEN_META_TEST_MIHOMO to run the integration test")
	}
	root := t.TempDir()
	p := paths.Paths{
		Data:      filepath.Join(root, "data"),
		Config:    filepath.Join(root, "config"),
		Runtime:   filepath.Join(root, "run"),
		Cache:     filepath.Join(root, "cache"),
		Logs:      filepath.Join(root, "data", "logs"),
		Bin:       filepath.Join(root, "data", "bin"),
		Profiles:  filepath.Join(root, "data", "profiles"),
		Geo:       filepath.Join(root, "data", "geo"),
		State:     filepath.Join(root, "data", "state"),
		RunConfig: filepath.Join(root, "run", "config.yaml"),
		CoreLog:   filepath.Join(root, "data", "logs", "core.log"),
		CorePID:   filepath.Join(root, "run", "core.pid"),
	}
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	st, err := config.LoadSettings(filepath.Join(root, "config", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	mixed, apiPort := freePort(t), freePort(t)
	if err := st.Update(func(s *config.Settings) {
		s.CorePath = binary
		s.MixedPort = mixed
		s.APIPort = apiPort
		s.Mode = "rule"
	}); err != nil {
		t.Fatal(err)
	}
	data, err := config.ValidateConfigText(config.SampleProfile)
	if err != nil {
		t.Fatal(err)
	}
	m := New(p, st)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	var last string
	err = m.Start(ctx, data, func(_ int, msg string) { last = msg })
	if err != nil {
		t.Fatalf("start: %v (last progress %q, log: %s)", err, last, m.LogTail(8))
	}
	defer m.Stop()
	if !m.Running() {
		t.Fatal("core is not running")
	}
	ver, err := m.API().Version(ctx)
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if fmt.Sprint(ver["version"]) == "" {
		t.Fatalf("empty version: %#v", ver)
	}
	if _, err := os.Stat(p.RunConfig); err != nil {
		t.Fatal(err)
	}
}

func TestLogTailLargeFileAndEnvGOGC(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "core.log")
	var b strings.Builder
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&b, "line-%04d %s\n", i, strings.Repeat("x", 64))
	}
	if err := os.WriteFile(logPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := config.LoadSettings(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := New(paths.Paths{Data: dir, CoreLog: logPath}, st)
	tail := m.LogTail(3)
	lines := strings.Split(tail, "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "line-1997 ") || !strings.HasPrefix(lines[2], "line-1999 ") {
		t.Fatalf("unexpected tail: %q", tail)
	}

	t.Setenv("GOGC", "")
	os.Unsetenv("GOGC")
	found := false
	for _, kv := range m.env() {
		if kv == "GOGC=50" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected GOGC=50 in m.env() when unset")
	}
}
