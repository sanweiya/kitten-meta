package paths

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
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

func TestWithSocketScopesDaemonLock(t *testing.T) {
	base := t.TempDir()
	t.Setenv("KITTEN_META_RUNTIME", base)
	p := Resolve()
	p2 := p.WithSocket(filepath.Join(base, "custom.sock"))
	if p.DaemonLock == p2.DaemonLock {
		t.Fatalf("expected distinct daemon lock paths, both %q", p.DaemonLock)
	}
	if !strings.HasSuffix(p2.DaemonLock, "custom.sock.daemon.lock") {
		t.Fatalf("unexpected custom daemon lock %q", p2.DaemonLock)
	}
	if !IsLockContention(syscall.EWOULDBLOCK) || !IsLockContention(syscall.EAGAIN) {
		t.Fatal("expected EWOULDBLOCK/EAGAIN to be detected as lock contention")
	}
	if IsLockContention(syscall.ENOLCK) {
		t.Fatal("ENOLCK must not be treated as lock contention")
	}
}

func TestRotatingWriterKeepsSizeBounded(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "daemon.log")
	w, err := OpenRotatingWriter(logPath, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	chunk := strings.Repeat("a", 60) + "\n"
	for i := 0; i < 4; i++ {
		if _, err := w.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 100 {
		t.Fatalf("active log size = %d, want <= 100", info.Size())
	}
	backup, err := os.Stat(logPath + ".1")
	if err != nil || backup.Size() == 0 {
		t.Fatalf("expected non-empty rotated backup, stat=(%v, %v)", backup, err)
	}
}
