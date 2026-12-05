// Package daemon is the long-lived process that owns the mihomo core, the
// controller, the tray companion and the local RPC/event socket.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/controller"
	"github.com/sanweiya/kitten-meta/internal/core"
	"github.com/sanweiya/kitten-meta/internal/ipc"
	"github.com/sanweiya/kitten-meta/internal/paths"
	"github.com/sanweiya/kitten-meta/internal/system"
	"github.com/sanweiya/kitten-meta/internal/version"
)

// Options configures the daemon.
type Options struct {
	Socket string
	NoTray bool
	Debug  bool
}

type Daemon struct {
	paths    paths.Paths
	settings *config.SettingsStore
	profiles *config.ProfileStore
	ctrl     *controller.Controller
	server   *ipc.Server
	tray     *trayManager
	page     atomic.Value

	refreshCh chan struct{}
	once      sync.Once
	done      chan struct{}
}

// Run starts the daemon and blocks until it shuts down.
func Run(opts Options) error {
	p := paths.Resolve()
	if opts.Socket != "" {
		p = p.WithSocket(opts.Socket)
	}
	if err := p.Ensure(); err != nil {
		return err
	}
	_ = os.Setenv("KITTEN_META_SOCKET", p.Socket)

	locks, err := acquireDaemonLocks(p, p.Socket)
	if err != nil {
		if errors.Is(err, errDaemonLocked) {
			return nil
		}
		return err
	}
	defer releaseDaemonLocks(locks)

	if ipc.WaitForServer(p.Socket) {
		// Autostart entries and desktop "open" actions may race with an
		// already-running daemon; that is a successful no-op, not an error.
		return nil
	}
	logWriter, err := setupLogging(p, opts.Debug)
	if err != nil {
		return fmt.Errorf("初始化后台日志失败：%w", err)
	}
	defer func() {
		log.SetOutput(os.Stderr)
		_ = logWriter.Close()
	}()
	settings, err := config.LoadSettings(p.Settings)
	if err != nil {
		return err
	}
	if settings.Snapshot().AutoStart {
		// Migrate older entries that launched the terminal TUI and keep the
		// Exec path correct after an upgrade.
		if exe, err := os.Executable(); err == nil {
			if err := system.SetAutostart(true, exe); err != nil {
				log.Printf("刷新开机启动项失败：%v", err)
			}
		}
	}
	profiles, err := config.LoadProfiles(p.ProfileIdx, p.Profiles)
	if err != nil {
		return err
	}
	coreMgr := core.New(p, settings)
	sysProxy := system.NewSystemProxy(p)
	ctrl := controller.New(p, settings, profiles, coreMgr, sysProxy)
	for _, notice := range []string{settings.TakeRecoveryNotice(), profiles.TakeRecoveryNotice()} {
		if notice != "" {
			ctrl.AddWarning(notice)
			// Notifications can block on a slow desktop bus; they must not
			// delay opening the control socket.
			go system.Notify("Kitten Meta 配置已恢复默认", notice)
		}
	}

	d := &Daemon{
		paths:     p,
		settings:  settings,
		profiles:  profiles,
		ctrl:      ctrl,
		refreshCh: make(chan struct{}, 1),
		done:      make(chan struct{}),
	}
	d.page.Store("overview")
	server, err := ipc.NewServer(p.Socket, d.handle)
	if err != nil {
		// Another daemon won the race. Do not touch system proxy/core here.
		return err
	}
	d.server = server
	server.SetOnClientsChanged(func() {
		ctrl.SetTUIConnected(server.HasRole("tui"))
	})
	// A TUI may have completed its handshake between NewServer and the
	// callback registration above.
	ctrl.SetTUIConnected(server.HasRole("tui"))
	defer d.Shutdown()

	_ = os.WriteFile(p.DaemonPID, []byte(strconv.Itoa(os.Getpid())), 0o600)
	defer os.Remove(p.DaemonPID)

	go d.forwardEvents()
	go d.stateLoop()

	if !opts.NoTray && settings.Snapshot().ShowTray {
		if err := d.startTray(); err != nil {
			log.Printf("启动托盘失败：%v", err)
			_ = settings.Set(func(st *config.Settings) { st.ShowTray = false })
		}
	}

	s := settings.Snapshot()
	if s.AutoStartCore || s.SystemProxyPreference || s.TUN {
		go func() {
			time.Sleep(700 * time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
			defer cancel()
			if err := ctrl.Start(ctx); err != nil {
				log.Printf("自动启动内核失败：%v", err)
			}
		}()
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		select {
		case <-ctx.Done():
			d.Shutdown()
		case <-d.done:
		}
	}()

	log.Printf("%s daemon %s 启动，socket=%s", version.AppName, version.Version, p.Socket)
	<-d.done
	log.Printf("后台服务已退出")
	return nil
}

var errDaemonLocked = errors.New("daemon already locked")

// daemonLockPaths returns one lock per shared mutable root. Any overlap in
// data, config, or runtime roots must make two daemons conflict.
func daemonLockPaths(p paths.Paths) []string {
	seen := map[string]bool{}
	add := func(root string) {
		if root == "" {
			return
		}
		seen[paths.DaemonLockForRoot(root)] = true
	}
	add(p.Data)
	add(p.Config)
	add(p.Runtime)
	if p.DaemonLock != "" {
		seen[p.DaemonLock] = true
	}
	out := make([]string, 0, len(seen))
	for path := range seen {
		out = append(out, path)
	}
	sort.Strings(out)
	return out
}

func acquireDaemonLocks(p paths.Paths, socket string) ([]*os.File, error) {
	if err := checkLegacyDaemonLocks(p); err != nil {
		return nil, err
	}
	var locks []*os.File
	for _, path := range daemonLockPaths(p) {
		f, err := acquireDaemonLock(path, socket)
		if err != nil {
			releaseDaemonLocks(locks)
			return nil, err
		}
		locks = append(locks, f)
	}
	return locks, nil
}

// checkLegacyDaemonLocks probes pre-existing lock files created by older daemon
// builds without creating new files, preventing mixed-version instances from
// sharing runtime/data/config directories during upgrades.
func checkLegacyDaemonLocks(p paths.Paths) error {
	seen := map[string]bool{}
	var candidates []string
	for _, path := range []string{
		filepath.Join(p.Runtime, "daemon.lock"),
		filepath.Join(p.Runtime, "control.sock.daemon.lock"),
		p.Socket + ".daemon.lock",
	} {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		candidates = append(candidates, path)
	}
	for _, path := range candidates {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		}
		_ = f.Close()
		if paths.IsLockContention(err) {
			return fmt.Errorf("检测到旧版本后台实例仍在运行（%s）；请先停止旧进程后再启动", path)
		}
	}
	return nil
}

func acquireDaemonLock(path, socket string) (*os.File, error) {
	if err := paths.EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		var ownerSocket string
		if paths.IsLockContention(err) {
			ownerSocket = readLockOwnerSocket(path)
		}
		_ = f.Close()
		if paths.IsLockContention(err) {
			if ownerSocket == "" {
				return nil, fmt.Errorf("后台服务锁已被占用但无法读取占有者信息；请确认没有残留的 daemon 进程")
			}
			if socket != "" && filepath.Clean(ownerSocket) != filepath.Clean(socket) {
				return nil, fmt.Errorf("当前运行目录或数据/配置目录已被另一个后台实例占用（socket=%s）；如需独立多实例请设置独立的 KITTEN_META_HOME、KITTEN_META_CONFIG 与 KITTEN_META_RUNTIME", ownerSocket)
			}
			return nil, fmt.Errorf("%w: %v", errDaemonLocked, err)
		}
		return nil, fmt.Errorf("获取后台服务锁失败：%w", err)
	}
	_ = f.Truncate(0)
	_, _ = fmt.Fprintf(f, "%d\n%s\n", os.Getpid(), socket)
	return f, nil
}

func readLockOwnerSocket(path string) string {
	for i := 0; i < 10; i++ {
		if data, err := os.ReadFile(path); err == nil {
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(lines) >= 2 && strings.TrimSpace(lines[1]) != "" {
				return strings.TrimSpace(lines[1])
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	return ""
}

func releaseDaemonLock(f *os.File) {
	if f == nil {
		return
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}

func releaseDaemonLocks(locks []*os.File) {
	for i := len(locks) - 1; i >= 0; i-- {
		releaseDaemonLock(locks[i])
	}
}

func setupLogging(p paths.Paths, debug bool) (*paths.RotatingWriter, error) {
	rw, err := paths.OpenRotatingWriter(p.DaemonLog, 2<<20)
	if err != nil {
		return nil, err
	}
	if debug {
		log.SetOutput(io.MultiWriter(os.Stderr, rw))
	} else {
		log.SetOutput(rw)
	}
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)
	return rw, nil
}

// Shutdown stops the core (per setting), the tray and the server.
func (d *Daemon) Shutdown() {
	d.once.Do(func() {
		// Let attached TUIs know before their socket disappears.
		d.server.BroadcastEvent(ipc.Event{Type: "daemon-shutdown"})
		if d.tray != nil {
			d.tray.Stop()
		}
		d.ctrl.Shutdown(context.Background())
		d.server.Close()
		_ = os.Remove(d.paths.DaemonPID)
		close(d.done)
	})
}

func (d *Daemon) forwardEvents() {
	for {
		select {
		case <-d.done:
			return
		case ev := <-d.ctrl.Events():
			if !d.server.HasRole("tui") {
				continue
			}
			data, err := json.Marshal(ev.Data)
			if err != nil {
				continue
			}
			d.server.BroadcastEvent(ipc.Event{Type: string(ev.Type), Data: data})
		}
	}
}

func (d *Daemon) triggerStateRefresh() {
	if d.refreshCh == nil {
		return
	}
	select {
	case d.refreshCh <- struct{}{}:
	default:
	}
}

func (d *Daemon) stateLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var cachedProfiles []ipc.ProfileLite
	lastProfiles := time.Time{}
	cachedAutostart := system.AutostartEnabled()
	lastAutostart := time.Now()
	var lastState ipc.State
	haveState := false
	push := func(forceRefresh bool) {
		if !d.server.HasNonTUIClients() {
			return
		}
		if forceRefresh || time.Since(lastProfiles) > 15*time.Second {
			cachedProfiles = d.ctrl.ProfileLites()
			lastProfiles = time.Now()
		}
		if forceRefresh || time.Since(lastAutostart) > 10*time.Second {
			cachedAutostart = system.AutostartEnabled()
			lastAutostart = time.Now()
		}
		snap := d.ctrl.Snapshot()
		metrics := d.ctrl.Metrics()
		proxyGroup, proxyNode, proxyNodes := d.ctrl.PrimarySelector()
		curGroup, curNode := snap.CurrentGroup, snap.CurrentNode
		if proxyGroup != "" && proxyNode != "" {
			curGroup, curNode = proxyGroup, proxyNode
		}
		page, _ := d.page.Load().(string)
		state := ipc.State{
			AppRunning:      true,
			CoreState:       string(snap.State),
			Error:           snap.Error,
			Mode:            snap.Mode,
			SystemProxy:     snap.SystemProxy,
			SystemProxyPref: snap.SystemProxyPref,
			TUN:             snap.TUN,
			AllowLAN:        snap.AllowLAN,
			Autostart:       cachedAutostart,
			IPv6:            snap.IPv6,
			ProfileID:       snap.ProfileID,
			ProfileName:     snap.ProfileName,
			CurrentGroup:    curGroup,
			CurrentNode:     curNode,
			ProxyGroup:      proxyGroup,
			ProxyNodes:      proxyNodes,
			SpeedUp:         metrics.Up,
			SpeedDown:       metrics.Down,
			UpTotal:         metrics.UpTotal,
			DownTotal:       metrics.DownTotal,
			Connections:     metrics.Connections,
			Memory:          metrics.Memory,
			Version:         snap.CoreVersion,
			Page:            page,
			Profiles:        append([]ipc.ProfileLite(nil), cachedProfiles...),
			UpdatedAt:       time.Now().Unix(),
		}
		if !haveState || !lastState.Equal(state) {
			d.server.SetState(state)
			lastState = state
			haveState = true
		}
	}
	for {
		select {
		case <-d.done:
			return
		case <-d.refreshCh:
			push(true)
		case <-ticker.C:
			push(false)
		}
	}
}

func (d *Daemon) startTray() error {
	if d.tray == nil {
		d.tray = &trayManager{
			paths: d.paths,
			onGiveUp: func(err error) {
				log.Printf("托盘不可用，已停用托盘显示：%v", err)
				_ = d.ctrl.SetShowTray(false)
			},
		}
	}
	return d.tray.Start()
}

func (d *Daemon) stopTray() {
	if d.tray != nil {
		d.tray.Stop()
	}
}

func (d *Daemon) handle(cmd string, args map[string]any) (any, error) {
	switch cmd {
	case ipc.CmdPing:
		return nil, nil
	case ipc.CmdShow:
		if d.server.HasRole("tui") {
			// The TUI is already open; just try to raise it. Do not post a
			// desktop notification here: clicking "显示" repeatedly must not
			// produce a pile of notifications.
			system.ActivateWindow()
			return nil, nil
		}
		launchTUI("")
		return nil, nil
	case ipc.CmdPage:
		page := strArg(args, "page")
		if page == "" {
			return nil, fmt.Errorf("缺少页面参数")
		}
		d.page.Store(page)
		data, _ := json.Marshal(page)
		d.server.BroadcastEvent(ipc.Event{Type: "navigate", Data: data})
		if d.server.HasRole("tui") {
			system.ActivateWindow()
			return nil, nil
		}
		launchTUI(page)
		return nil, nil
	case ipc.CmdQuit:
		// Tray "退出" means a complete exit: stop the core even if the
		// advanced "stop core on daemon exit" preference is disabled.
		go func() {
			time.Sleep(120 * time.Millisecond)
			d.ctrl.Stop(context.Background())
			d.Shutdown()
		}()
		return nil, nil
	case "shutdown":
		go func() {
			time.Sleep(120 * time.Millisecond)
			d.Shutdown()
		}()
		return nil, nil
	case "snapshot":
		return d.ctrl.Snapshot(), nil
	case "settings":
		return d.ctrl.Settings(), nil
	case "metrics":
		return d.ctrl.Metrics(), nil
	case "history":
		return d.ctrl.History(), nil
	case "logs":
		return d.ctrl.Logs(), nil
	case "connections":
		return d.ctrl.Connections(), nil
	case "rules":
		return d.ctrl.Rules(), nil
	case "proxies":
		return d.ctrl.Proxies(), nil
	case "profiles":
		return d.ctrl.Profiles(), nil
	case "profile-content":
		return d.ctrl.ProfileContent(strArg(args, "id"))
	case "start":
		ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
		defer cancel()
		return nil, d.ctrl.Start(ctx)
	case "stop":
		d.ctrl.Stop(context.Background())
		return nil, nil
	case "toggle", ipc.CmdToggleCore:
		ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
		defer cancel()
		return nil, d.ctrl.Toggle(ctx)
	case "restart":
		ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
		defer cancel()
		return nil, d.ctrl.Restart(ctx)
	case "set-mode":
		return nil, d.ctrl.SetMode(strArg(args, "mode"))
	case "set-system-proxy":
		return nil, d.ctrl.SetSystemProxy(boolArg(args, "enabled"))
	case "set-tun":
		return nil, d.ctrl.SetTUN(boolArg(args, "enabled"))
	case "set-tun-stack":
		return nil, d.ctrl.SetTUNStack(strArg(args, "stack"))
	case "set-lan":
		return nil, d.ctrl.SetAllowLAN(boolArg(args, "enabled"))
	case "set-ipv6":
		return nil, d.ctrl.SetIPv6(boolArg(args, "enabled"))
	case "set-autostart":
		// Login autostart must start the daemon and tray, not open a terminal.
		exec := findDaemonBinary()
		if exec == "" {
			exec = strArg(args, "exec")
		}
		err := d.ctrl.SetAutostart(boolArg(args, "enabled"), exec)
		d.triggerStateRefresh()
		return nil, err
	case "copy-env":
		s := d.ctrl.Settings()
		env := fmt.Sprintf("export http_proxy=http://127.0.0.1:%d\nexport https_proxy=http://127.0.0.1:%d\nexport all_proxy=socks5://127.0.0.1:%d\nexport HTTP_PROXY=http://127.0.0.1:%d\nexport HTTPS_PROXY=http://127.0.0.1:%d\nexport ALL_PROXY=socks5://127.0.0.1:%d\nexport no_proxy=localhost,127.0.0.1,::1\nexport NO_PROXY=localhost,127.0.0.1,::1\n", s.MixedPort, s.MixedPort, s.MixedPort, s.MixedPort, s.MixedPort, s.MixedPort)
		return nil, system.CopyToClipboard(env)
	case "set-auto-start-core":
		return nil, d.ctrl.SetAutoStartCore(boolArg(args, "enabled"))
	case "set-stop-on-quit":
		return nil, d.ctrl.SetStopCoreOnQuit(boolArg(args, "enabled"))
	case "set-auto-update":
		return nil, d.ctrl.SetAutoUpdateProfiles(boolArg(args, "enabled"))
	case "set-silent-start":
		return nil, d.ctrl.SetSilentStart(boolArg(args, "enabled"))
	case "set-show-tray":
		enabled := boolArg(args, "enabled")
		if err := d.ctrl.SetShowTray(enabled); err != nil {
			return nil, err
		}
		if enabled {
			if err := d.startTray(); err != nil {
				_ = d.ctrl.SetShowTray(false)
				return nil, err
			}
			return nil, nil
		}
		d.stopTray()
		return nil, nil
	case "set-update-interval":
		return nil, d.ctrl.SetUpdateInterval(intArg(args, "hours"))
	case "set-ports":
		return nil, d.ctrl.SetPorts(intArg(args, "mixed"), intArg(args, "api"))
	case "set-test-url":
		return nil, d.ctrl.SetTestURL(strArg(args, "url"))
	case "set-log-level":
		return nil, d.ctrl.SetLogLevel(strArg(args, "level"))
	case "set-core-path":
		return nil, d.ctrl.SetCorePath(strArg(args, "path"))
	case "set-profile-auto-update":
		return nil, d.ctrl.SetProfileAutoUpdate(strArg(args, "id"), boolArg(args, "enabled"))
	case "add-remote":
		p, err := d.ctrl.AddRemoteProfile(strArg(args, "url"), strArg(args, "name"))
		d.triggerStateRefresh()
		return p, err
	case "add-local":
		p, err := d.ctrl.AddLocalProfile(strArg(args, "path"), strArg(args, "name"))
		d.triggerStateRefresh()
		return p, err
	case "add-manual":
		p, err := d.ctrl.AddManualProfile(strArg(args, "name"), strArg(args, "text"))
		d.triggerStateRefresh()
		return p, err
	case "update-profile":
		p, err := d.ctrl.UpdateProfile(strArg(args, "id"))
		d.triggerStateRefresh()
		return p, err
	case "update-all-profiles":
		n, err := d.ctrl.UpdateAllProfiles()
		d.triggerStateRefresh()
		return n, err
	case "delete-profile":
		err := d.ctrl.DeleteProfile(strArg(args, "id"))
		d.triggerStateRefresh()
		return nil, err
	case "select-profile":
		err := d.ctrl.SelectProfile(strArg(args, "id"))
		d.triggerStateRefresh()
		return nil, err
	case "save-profile-content":
		err := d.ctrl.SaveProfileContent(strArg(args, "id"), strArg(args, "text"))
		d.triggerStateRefresh()
		return nil, err
	case "rename-profile":
		err := d.ctrl.RenameProfile(strArg(args, "id"), strArg(args, "name"))
		d.triggerStateRefresh()
		return nil, err
	case ipc.CmdMoveProfile:
		err := d.ctrl.MoveProfile(strArg(args, "id"), intArg(args, "delta"))
		d.triggerStateRefresh()
		return nil, err
	case "export-profile":
		return nil, d.ctrl.ExportProfile(strArg(args, "id"), strArg(args, "path"))
	case "test-proxy":
		return d.ctrl.TestProxy(strArg(args, "name"))
	case "test-group":
		return d.ctrl.TestGroup(strArg(args, "group"))
	case "select-proxy":
		err := d.ctrl.SelectProxy(strArg(args, "group"), strArg(args, "name"))
		d.triggerStateRefresh()
		return nil, err
	case "close-connection":
		return nil, d.ctrl.CloseConnection(strArg(args, "id"))
	case "close-all-connections":
		return nil, d.ctrl.CloseAllConnections()
	case "export-logs":
		return nil, d.ctrl.ExportLogs(strArg(args, "path"))
	case "clear-logs":
		d.ctrl.ClearLogs()
		return nil, nil
	case "check-core-update":
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		return d.ctrl.CheckCoreUpdate(ctx)
	case "install-core":
		var rel core.Release
		if raw, ok := args["release"]; ok {
			data, _ := json.Marshal(raw)
			_ = json.Unmarshal(data, &rel)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		return d.ctrl.InstallCore(ctx, rel)
	case "grant-tun":
		ctx, cancel := context.WithTimeout(context.Background(), 140*time.Second)
		defer cancel()
		return nil, d.ctrl.GrantTUN(ctx)
	case "open-data-dir":
		return nil, d.ctrl.OpenDataDir()
	case "refresh-proxies":
		d.ctrl.RefreshProxies()
		return nil, nil
	case "refresh-connections":
		d.ctrl.RefreshConnections()
		return nil, nil
	case "refresh-rules":
		d.ctrl.RefreshRules()
		return nil, nil
	case "refresh":
		d.ctrl.RefreshProxies()
		d.ctrl.RefreshConnections()
		d.ctrl.RefreshRules()
		return nil, nil
	case "set-last-page":
		return nil, d.ctrl.SetLastPage(strArg(args, "page"))
	case "set-compact":
		return nil, d.ctrl.SetCompact(boolArg(args, "enabled"))
	case "set-page":
		d.page.Store(strArg(args, "page"))
		return nil, nil
	default:
		return nil, fmt.Errorf("未知命令：%s", cmd)
	}
}

func strArg(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	v, _ := args[key].(string)
	return v
}

func boolArg(args map[string]any, key string) bool {
	if args == nil {
		return false
	}
	switch v := args[key].(type) {
	case bool:
		return v
	case string:
		return v == "true" || v == "on" || v == "1"
	case float64:
		return v != 0
	}
	return false
}

func intArg(args map[string]any, key string) int {
	if args == nil {
		return 0
	}
	switch v := args[key].(type) {
	case int:
		return v
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	}
	return 0
}
