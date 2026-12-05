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

func TestWithSocketScopesTUIPathsAndPreservesRuntimeDaemonLock(t *testing.T) {
	base := t.TempDir()
	t.Setenv("KITTEN_META_HOME", filepath.Join(base, "home"))
	t.Setenv("KITTEN_META_RUNTIME", filepath.Join(base, "rt"))
	t.Setenv("KITTEN_META_SOCKET", "")
	p := Resolve()
	p2 := p.WithSocket(filepath.Join(base, "rt", "custom.sock"))
	if p.DaemonLock != p2.DaemonLock {
		t.Fatalf("daemon lock should remain runtime-scoped: %q vs %q", p.DaemonLock, p2.DaemonLock)
	}
	if p.TUILock == p2.TUILock {
		t.Fatalf("expected distinct TUI lock paths, both %q", p.TUILock)
	}
	if !strings.HasSuffix(p2.TUILock, "custom.sock.tui.lock") {
		t.Fatalf("unexpected custom TUI lock %q", p2.TUILock)
	}
	if p.TUILog == p2.TUILog {
		t.Fatalf("expected distinct TUI log paths, both %q", p.TUILog)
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

func TestRotatingWriterRecoversAfterRotationOpenFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod read-only test skipped as root")
	}
	dir := filepath.Join(t.TempDir(), "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "daemon.log")
	w, err := OpenRotatingWriter(logPath, 50)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if _, err := w.Write([]byte(strings.Repeat("x", 40))); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(logPath, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Chmod(dir, 0o755)
		_ = os.Chmod(logPath, 0o600)
	}()
	if _, err := w.Write([]byte(strings.Repeat("y", 20))); err == nil {
		t.Fatal("expected rotation write error under read-only log file and directory")
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(logPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("recovered\n")); err != nil {
		t.Fatalf("expected RotatingWriter to recover on subsequent write, got %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil || !strings.Contains(string(data), "recovered") {
		t.Fatalf("expected recovered line in active log, data=%q err=%v", string(data), err)
	}
}

func TestRotatingWriterContinuesWhenRenameFails(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	if err := os.MkdirAll(filepath.Join(dir, "daemon.log.1", "keep"), 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "daemon.log")
	w, err := OpenRotatingWriter(logPath, 50)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if _, err := w.Write([]byte(strings.Repeat("a", 40))); err != nil {
		t.Fatal(err)
	}
	// Rename to daemon.log.1 fails because it is a non-empty directory;
	// RotatingWriter should still reopen logPath, refresh size, and succeed.
	if _, err := w.Write([]byte(strings.Repeat("b", 20))); err != nil {
		t.Fatalf("expected write to succeed despite rename failure, got %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 60 || !strings.Contains(string(data), strings.Repeat("b", 20)) {
		t.Fatalf("unexpected log contents len=%d: %q", len(data), string(data))
	}
}
