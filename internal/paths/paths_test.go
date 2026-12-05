package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveOverridesAndEnsurePrivateRuntime(t *testing.T) {
	base := t.TempDir()
	homeDir := filepath.Join(base, "home")
	cfgDir := filepath.Join(base, "cfg")
	rtDir := filepath.Join(base, "rt")
	sock := filepath.Join(rtDir, "custom.sock")

	t.Setenv("KITTEN_META_HOME", homeDir)
	t.Setenv("KITTEN_META_CONFIG", cfgDir)
	t.Setenv("KITTEN_META_RUNTIME", rtDir)
	t.Setenv("KITTEN_META_SOCKET", sock)

	p := Resolve()
	if p.Data != homeDir || p.Config != cfgDir || p.Runtime != rtDir || p.Socket != sock {
		t.Fatalf("unexpected paths: %+v", p)
	}
	if err := p.Ensure(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p.Runtime)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("runtime dir perm = %o, want 0700", perm)
	}
}

func TestEnsureRejectsSymlinkRuntimeDir(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "real")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "rt-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KITTEN_META_HOME", filepath.Join(base, "home"))
	t.Setenv("KITTEN_META_CONFIG", filepath.Join(base, "cfg"))
	t.Setenv("KITTEN_META_RUNTIME", link)
	t.Setenv("KITTEN_META_SOCKET", filepath.Join(link, "control.sock"))

	p := Resolve()
	if err := p.Ensure(); err == nil {
		t.Fatal("expected symlink runtime dir to be rejected")
	}
}

func TestRotateLog(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "daemon.log")
	data := make([]byte, 2048)
	if err := os.WriteFile(logPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	RotateLog(logPath, 1024)
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("expected original log to be rotated away, err=%v", err)
	}
	if info, err := os.Stat(logPath + ".1"); err != nil || info.Size() != 2048 {
		t.Fatalf("rotated log stat = (%v, %v)", info, err)
	}
}
