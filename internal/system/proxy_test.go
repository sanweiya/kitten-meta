package system

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sanweiya/kitten-meta/internal/paths"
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

func TestEnvDisableFailureKeepsBackupAndRetrySucceeds(t *testing.T) {
	cfgHome := t.TempDir()
	stateDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)

	sysVars := map[string]string{"http_proxy": "http://127.0.0.1:8888"}
	failDBus := false
	sp := &SystemProxy{
		paths:    paths.Paths{State: stateDir},
		backend:  BackendEnv,
		lookPath: func(string) (string, error) { return "", os.ErrNotExist },
		runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "dbus-update-activation-environment" && failDBus {
				return []byte("dbus unavailable"), os.ErrPermission
			}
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
	// Simulate user manually overriding http_proxy while proxy is active.
	sysVars["http_proxy"] = "http://10.0.0.2:3128"
	failDBus = true

	// Fail on Disable so backup stays intact until retry succeeds.
	if _, err := sp.Disable(); err == nil {
		t.Fatal("expected Disable error when dbus-update fails")
	}
	if _, err := os.Stat(sp.envBackupPath()); err != nil {
		t.Fatalf("backup file must be preserved on failed Disable: %v", err)
	}
	if !sp.IsEnabled(7900) {
		t.Fatal("IsEnabled must stay true while env Disable failed")
	}

	// Retry once D-Bus recovers: backup restores unmodified vars and preserves manual override.
	failDBus = false
	if _, err := sp.Disable(); err != nil {
		t.Fatalf("retry Disable failed: %v", err)
	}
	if _, err := os.Stat(sp.envBackupPath()); !os.IsNotExist(err) {
		t.Fatalf("backup file should be removed after retry success, err=%v", err)
	}
	if sysVars["http_proxy"] != "http://10.0.0.2:3128" {
		t.Fatalf("user-modified http_proxy was overwritten: %q", sysVars["http_proxy"])
	}
	if _, exists := sysVars["HTTPS_PROXY"]; exists {
		t.Fatalf("HTTPS_PROXY should be unset on retry: %#v", sysVars)
	}
}

func TestApplyEnvPropagatesPublishFailureAndRollsBackEnvFile(t *testing.T) {
	cfgHome := t.TempDir()
	stateDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)

	sp := &SystemProxy{
		paths:    paths.Paths{State: stateDir},
		backend:  BackendEnv,
		lookPath: func(string) (string, error) { return "/usr/bin/systemctl", nil },
		runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "systemctl" && len(args) >= 2 && args[1] == "show-environment" {
				return nil, os.ErrNotExist
			}
			if name == "systemctl" && len(args) >= 2 && args[1] == "set-environment" {
				if strings.Contains(strings.Join(args[2:], " "), "127.0.0.1:7900") {
					return []byte("failed to talk to init daemon"), os.ErrPermission
				}
				return nil, nil
			}
			return nil, nil
		},
	}
	sp.detectOnce.Do(func() {})

	if _, err := sp.Apply(7900); err == nil || !strings.Contains(err.Error(), "systemctl") {
		t.Fatalf("expected Apply error from publishEnvChanges, got %v", err)
	}
	if sp.IsEnabled(7900) {
		t.Fatal("env file must be rolled back when session sync fails")
	}
	if _, err := os.Stat(sp.envBackupPath()); !os.IsNotExist(err) {
		t.Fatalf("newly created backup should be rolled back on failed Apply, err=%v", err)
	}
}

func TestEnvApplyAndDisableDistinguishSkippedSessionSync(t *testing.T) {
	cfgHome := t.TempDir()
	stateDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("http_proxy", "http://127.0.0.1:8888")

	sp := NewSystemProxy(paths.Paths{State: stateDir})
	sp.detectOnce.Do(func() {})

	msg, err := sp.Apply(7900)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "无可用会话同步工具") {
		t.Fatalf("expected skipped session sync notice on Apply, got %q", msg)
	}

	msg, err = sp.Disable()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "无可用会话同步工具") || strings.Contains(msg, "已恢复原有代理环境变量") {
		t.Fatalf("expected honest skipped session sync notice on Disable, got %q", msg)
	}
	if _, err := os.Stat(sp.envBackupPath()); err != nil {
		t.Fatalf("backup should be retained when session cleanup is unconfirmed: %v", err)
	}
	if !sp.NeedsCleanup() {
		t.Fatal("SystemProxy should report pending cleanup")
	}

	fakeBin := t.TempDir()
	for _, name := range []string{"systemctl", "dbus-update-activation-environment"} {
		script := filepath.Join(fakeBin, name)
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", fakeBin)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/tmp/fake-bus")
	msg, err = sp.Disable()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "已恢复原有代理环境变量") {
		t.Fatalf("expected cleanup retry to restore original proxy, got %q", msg)
	}
	if _, err := os.Stat(sp.envBackupPath()); !os.IsNotExist(err) {
		t.Fatalf("backup should be removed after successful retry, err=%v", err)
	}
}

func TestApplyEnvPartialSessionFailureUndoesWrittenValues(t *testing.T) {
	cfgHome := t.TempDir()
	stateDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)

	sysVars := map[string]string{"http_proxy": "http://original:1"}
	sp := &SystemProxy{
		paths:    paths.Paths{State: stateDir},
		backend:  BackendEnv,
		lookPath: func(string) (string, error) { return "/usr/bin/systemctl", nil },
		runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "systemctl" && len(args) >= 2 {
				switch args[1] {
				case "show-environment":
					var b strings.Builder
					for k, v := range sysVars {
						b.WriteString(k + "=" + v + "\n")
					}
					return []byte(b.String()), nil
				case "set-environment":
					for _, kv := range args[2:] {
						k, v, _ := strings.Cut(kv, "=")
						sysVars[k] = v
					}
					return nil, nil
				case "unset-environment":
					for _, k := range args[2:] {
						delete(sysVars, k)
					}
					return nil, nil
				}
			}
			if name == "dbus-update-activation-environment" {
				return []byte("dbus unavailable"), os.ErrPermission
			}
			return nil, nil
		},
	}
	sp.detectOnce.Do(func() {})

	if _, err := sp.Apply(7900); err == nil {
		t.Fatal("expected partial session sync failure")
	}
	if sp.IsEnabled(7900) {
		t.Fatal("env file must be removed after failed apply")
	}
	if sysVars["http_proxy"] != "http://original:1" {
		t.Fatalf("original http_proxy was not restored: %v", sysVars)
	}
	for _, k := range proxyEnvKeys {
		if k == "http_proxy" {
			continue
		}
		if _, ok := sysVars[k]; ok {
			t.Fatalf("%s leaked into the session environment: %v", k, sysVars)
		}
	}
	if _, err := os.Stat(sp.envBackupPath()); err != nil {
		t.Fatalf("backup should be retained when a channel could not be rolled back: %v", err)
	}
}

func TestReapplyEnvFailureRestoresPreviousProxyState(t *testing.T) {
	cfgHome := t.TempDir()
	stateDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)

	sysVars := map[string]string{"http_proxy": "http://original:1"}
	sp := &SystemProxy{
		paths:    paths.Paths{State: stateDir},
		backend:  BackendEnv,
		lookPath: func(string) (string, error) { return "/usr/bin/systemctl", nil },
		runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "systemctl" && len(args) >= 2 {
				switch args[1] {
				case "show-environment":
					var b strings.Builder
					for k, v := range sysVars {
						b.WriteString(k + "=" + v + "\n")
					}
					return []byte(b.String()), nil
				case "set-environment":
					if strings.Contains(strings.Join(args[2:], " "), "127.0.0.1:7901") {
						return []byte("failed to talk to init daemon"), os.ErrPermission
					}
					for _, kv := range args[2:] {
						k, v, _ := strings.Cut(kv, "=")
						sysVars[k] = v
					}
					return nil, nil
				case "unset-environment":
					for _, k := range args[2:] {
						delete(sysVars, k)
					}
					return nil, nil
				}
			}
			return nil, nil
		},
	}
	sp.detectOnce.Do(func() {})

	if _, err := sp.Apply(7900); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Apply(7901); err == nil {
		t.Fatal("expected re-apply failure")
	}
	if !sp.IsEnabled(7900) || sp.IsEnabled(7901) {
		t.Fatalf("previous env file should be restored, enabled7900=%v enabled7901=%v", sp.IsEnabled(7900), sp.IsEnabled(7901))
	}
	if sysVars["http_proxy"] != "http://127.0.0.1:7900" {
		t.Fatalf("session was not restored to the previous proxy: %v", sysVars)
	}

	msg, err := sp.Disable()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "已恢复原有代理环境变量") {
		t.Fatalf("expected restore notice, got %q", msg)
	}
	if sysVars["http_proxy"] != "http://original:1" {
		t.Fatalf("original http_proxy was not restored: %v", sysVars)
	}
	for _, k := range proxyEnvKeys {
		if k == "http_proxy" {
			continue
		}
		if _, ok := sysVars[k]; ok {
			t.Fatalf("%s leaked after disable: %v", k, sysVars)
		}
	}
}

func TestDisableEnvRetainsBackupWhenTrackedChannelBecomesUnavailable(t *testing.T) {
	cfgHome := t.TempDir()
	stateDir := t.TempDir()
	binDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/tmp/fake-bus")
	t.Setenv("PATH", binDir)

	dbusState := filepath.Join(t.TempDir(), "dbus.env")
	sysState := filepath.Join(t.TempDir(), "sys.env")
	if err := os.WriteFile(sysState, []byte("http_proxy=http://original:1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dbusScript := filepath.Join(binDir, "dbus-update-activation-environment")
	dbusBody := `#!/bin/sh
for kv in "$@"; do
  echo "$kv" >> ` + dbusState + `
done
`
	if err := os.WriteFile(dbusScript, []byte(dbusBody), 0o755); err != nil {
		t.Fatal(err)
	}
	sysScript := filepath.Join(binDir, "systemctl")
	sysBody := `#!/bin/sh
cmd="$2"
shift 2
rewrite() {
  mode="$1"
  shift
  buf=""
  if [ -f "` + sysState + `" ]; then
    while IFS= read -r line; do
      [ -n "$line" ] || continue
      k="${line%%=*}"
      skip=0
      for arg in "$@"; do
        ak="${arg%%=*}"
        if [ "$k" = "$ak" ]; then
          skip=1
          break
        fi
      done
      if [ "$skip" -eq 0 ]; then
        buf="${buf}${line}
"
      fi
    done < "` + sysState + `"
  fi
  if [ "$mode" = "set" ]; then
    for kv in "$@"; do
      buf="${buf}${kv}
"
    done
  fi
  printf '%s' "$buf" > "` + sysState + `"
}
case "$cmd" in
  show-environment)
    while IFS= read -r line; do
      printf '%s\n' "$line"
    done < "` + sysState + `"
    ;;
  set-environment)
    rewrite set "$@"
    ;;
  unset-environment)
    rewrite unset "$@"
    ;;
esac
`
	if err := os.WriteFile(sysScript, []byte(sysBody), 0o755); err != nil {
		t.Fatal(err)
	}

	sp := &SystemProxy{paths: paths.Paths{State: stateDir}, backend: BackendEnv}
	sp.detectOnce.Do(func() {})

	if _, err := sp.Apply(7900); err != nil {
		t.Fatal(err)
	}

	// Simulate dbus becoming unavailable on Disable while systemd still runs.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	msg, err := sp.Disable()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(msg, SessionSyncWarningPrefix) || !strings.Contains(msg, "部分会话环境未确认清理") {
		t.Fatalf("expected partial cleanup warning, got %q", msg)
	}
	if _, err := os.Stat(sp.envBackupPath()); err != nil {
		t.Fatalf("backup must be retained until dbus channel is also cleaned: %v", err)
	}
	if !sp.NeedsCleanup() {
		t.Fatal("expected NeedsCleanup()=true when dbus cleanup was skipped")
	}

	// Once dbus recovers, retry Disable: even though systemd already restored original:1
	// (which differs from Written=7900), retry must still clean dbus and remove backup.
	if err := os.WriteFile(dbusState, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/tmp/fake-bus")
	msg, err = sp.Disable()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "已恢复原有代理环境变量") {
		t.Fatalf("expected full restore confirmation on retry, got %q", msg)
	}
	if _, err := os.Stat(sp.envBackupPath()); !os.IsNotExist(err) {
		t.Fatalf("backup should be removed once all channels cleaned, err=%v", err)
	}
	dbusLog, err := os.ReadFile(dbusState)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dbusLog), "http_proxy=http://original:1") || !strings.Contains(string(dbusLog), "HTTPS_PROXY=") {
		t.Fatalf("retry did not clean dbus channel: %q", string(dbusLog))
	}
}

func TestReapplyPartialRollbackRetainsPrevWrittenForDisable(t *testing.T) {
	cfgHome := t.TempDir()
	stateDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)

	sysVars := map[string]string{"http_proxy": "http://original:1"}
	dbusVars := map[string]string{"http_proxy": "http://original:1"}
	failDBus := false
	failSystemdOn7901 := false
	sp := &SystemProxy{
		paths:    paths.Paths{State: stateDir},
		backend:  BackendEnv,
		lookPath: func(string) (string, error) { return "/usr/bin/systemctl", nil },
		runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "dbus-update-activation-environment" {
				if failDBus {
					return []byte("dbus unavailable"), os.ErrPermission
				}
				for _, kv := range args {
					k, v, _ := strings.Cut(kv, "=")
					if v == "" {
						delete(dbusVars, k)
					} else {
						dbusVars[k] = v
					}
				}
				return nil, nil
			}
			if name == "systemctl" && len(args) >= 2 {
				switch args[1] {
				case "show-environment":
					var b strings.Builder
					for k, v := range sysVars {
						b.WriteString(k + "=" + v + "\n")
					}
					return []byte(b.String()), nil
				case "set-environment":
					joined := strings.Join(args[2:], " ")
					if failSystemdOn7901 && strings.Contains(joined, "127.0.0.1:7901") {
						return []byte("systemd busy"), os.ErrPermission
					}
					for _, kv := range args[2:] {
						k, v, _ := strings.Cut(kv, "=")
						sysVars[k] = v
					}
					return nil, nil
				case "unset-environment":
					for _, k := range args[2:] {
						delete(sysVars, k)
					}
					return nil, nil
				}
			}
			return nil, nil
		},
	}
	sp.detectOnce.Do(func() {})

	if _, err := sp.Apply(7900); err != nil {
		t.Fatal(err)
	}
	// On Apply(7901): dbus succeeds writing 7901, systemd fails (remains at 7900),
	// and then dbus undo fails so cleanupErr != nil.
	failSystemdOn7901 = true
	_, err := sp.Apply(7901)
	if err == nil {
		t.Fatal("expected Apply(7901) failure")
	}
	// Trigger cleanupErr during undo by making dbus fail right after Apply? Re-run with dbus failing on undo:
	// First verify cleanly with a failing undo run:
	sysVars["http_proxy"] = "http://original:1"
	dbusVars = map[string]string{"http_proxy": "http://original:1"}
	failSystemdOn7901 = false
	_ = os.Remove(sp.envFile())
	_ = os.Remove(sp.envBackupPath())

	if _, err := sp.Apply(7900); err != nil {
		t.Fatal(err)
	}
	calls := 0
	origCmd := sp.runCmd
	sp.runCmd = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "dbus-update-activation-environment" {
			calls++
			if calls == 2 {
				failDBus = true // Fail during undo step.
			}
		}
		if name == "systemctl" && len(args) >= 2 && args[1] == "set-environment" && strings.Contains(strings.Join(args[2:], " "), "7901") {
			return []byte("systemd busy"), os.ErrPermission
		}
		return origCmd(ctx, name, args...)
	}
	if _, err := sp.Apply(7901); err == nil {
		t.Fatal("expected reapply failure when systemd fails and undo fails")
	}
	if !sp.NeedsCleanup() {
		t.Fatal("expected backup retained after failed reapply rollback")
	}
	// Recover dbus and Disable: sysVars["http_proxy"] is still 7900 (previous Kitten Meta value)
	// while b.Written is 7901. Disable must recognize 7900 via PrevWritten and restore original:1!
	failDBus = false
	sp.runCmd = origCmd
	if _, err := sp.Disable(); err != nil {
		t.Fatalf("Disable failed: %v", err)
	}
	if sysVars["http_proxy"] != "http://original:1" || dbusVars["http_proxy"] != "http://original:1" {
		t.Fatalf("expected original http_proxy restored after failed reapply rollback, sys=%v dbus=%v", sysVars, dbusVars)
	}
}

func TestGSettingsApplyFailureRollsBackPartialChanges(t *testing.T) {
	stateDir := t.TempDir()
	vals := map[string]string{
		"org.gnome.system.proxy mode":           "'none'",
		"org.gnome.system.proxy autoconfig-url": "''",
		"org.gnome.system.proxy ignore-hosts":   "['localhost']",
		"org.gnome.system.proxy.http host":      "'old.proxy'",
		"org.gnome.system.proxy.http port":      "8080",
		"org.gnome.system.proxy.https host":     "''",
		"org.gnome.system.proxy.https port":     "0",
		"org.gnome.system.proxy.socks host":     "''",
		"org.gnome.system.proxy.socks port":     "0",
	}
	sp := &SystemProxy{
		paths:    paths.Paths{State: stateDir},
		backend:  BackendGSettings,
		lookPath: func(string) (string, error) { return "/usr/bin/gsettings", nil },
		runCmd: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name != "gsettings" || len(args) < 3 {
				return nil, nil
			}
			key := args[1] + " " + args[2]
			switch args[0] {
			case "get":
				return []byte(vals[key]), nil
			case "set":
				if key == "org.gnome.system.proxy.socks port" {
					return []byte("schema error"), os.ErrPermission
				}
				v := args[3]
				if strings.HasSuffix(args[2], "host") || args[2] == "mode" || args[2] == "autoconfig-url" {
					if !strings.HasPrefix(v, "'") {
						v = "'" + v + "'"
					}
				}
				vals[key] = v
			}
			return nil, nil
		},
	}
	sp.detectOnce.Do(func() {})

	if _, err := sp.Apply(7900); err == nil {
		t.Fatal("expected gsettings Apply failure")
	}
	if vals["org.gnome.system.proxy.http host"] != "'old.proxy'" || vals["org.gnome.system.proxy.http port"] != "8080" {
		t.Fatalf("partial gsettings writes were not rolled back: %#v", vals)
	}
	if _, err := os.Stat(sp.backupPath()); !os.IsNotExist(err) {
		t.Fatalf("backup should be removed after clean gsettings rollback, err=%v", err)
	}
}
