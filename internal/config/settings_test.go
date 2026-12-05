package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadSettingsDefaultsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	st, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Snapshot()
	if s.MixedPort != 7900 || s.APIPort != 19098 || s.Mode != "rule" {
		t.Fatalf("unexpected defaults: %+v", s)
	}
	if s.APISecret == "" {
		t.Fatal("API secret must be generated")
	}
	if s.SilentStart {
		t.Fatal("silent start must default to off")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("settings mode = %o", info.Mode().Perm())
	}

	if err := st.Update(func(s *Settings) { s.MixedPort = 7999; s.Mode = "global"; s.SilentStart = true }); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Snapshot().MixedPort; got != 7999 {
		t.Fatalf("MixedPort = %d", got)
	}
	if got := reloaded.Snapshot().Mode; got != "global" {
		t.Fatalf("Mode = %q", got)
	}
	if !reloaded.Snapshot().SilentStart {
		t.Fatal("SilentStart was not persisted")
	}
}

func TestSettingsValidationDoesNotPersist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	st, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Update(func(s *Settings) { s.MixedPort = 80 }); err == nil {
		t.Fatal("expected port validation error")
	}
	if got := st.Snapshot().MixedPort; got != 7900 {
		t.Fatalf("invalid update mutated state: %d", got)
	}
	reloaded, _ := LoadSettings(path)
	if got := reloaded.Snapshot().MixedPort; got != 7900 {
		t.Fatalf("invalid update persisted: %d", got)
	}
}

func TestRestartRequired(t *testing.T) {
	base := Defaults()
	if RestartRequired(base, base) {
		t.Fatal("identical settings must not require restart")
	}
	next := base
	next.MixedPort = 7999
	if !RestartRequired(base, next) {
		t.Fatal("port change must require restart")
	}
	next = base
	next.AutoStartCore = true
	if RestartRequired(base, next) {
		t.Fatal("auto-start must not require restart")
	}
}

func TestExpandPath(t *testing.T) {
	home, _ := os.UserHomeDir()
	got := ExpandPath("~/x")
	if got != filepath.Join(home, "x") {
		t.Fatalf("ExpandPath = %q", got)
	}
}

func TestLoadSettingsRecoversCorruptJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("expected recovery, got %v", err)
	}
	if st.Snapshot().MixedPort != 7900 {
		t.Fatalf("expected default port, got %d", st.Snapshot().MixedPort)
	}
	backups, err := filepath.Glob(path + ".corrupt-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected corrupt backup file, got %v %v", backups, err)
	}
}

func TestLoadSettingsRecoversInvalidValues(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"mixed_port": 80, "api_port": 80}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("expected recovery for invalid settings, got %v", err)
	}
	if st.Snapshot().MixedPort != 7900 || st.Snapshot().APIPort != 19098 {
		t.Fatalf("expected default ports, got %+v", st.Snapshot())
	}
	if backups, err := filepath.Glob(path + ".corrupt-*"); err != nil || len(backups) != 1 {
		t.Fatalf("expected backup for invalid settings, got %v %v", backups, err)
	}
	if notice := st.TakeRecoveryNotice(); !strings.Contains(notice, "恢复默认") {
		t.Fatalf("expected recovery notice, got %q", notice)
	}
	if again := st.TakeRecoveryNotice(); again != "" {
		t.Fatalf("expected notice to be cleared after read, got %q", again)
	}
}
