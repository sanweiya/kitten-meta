// Package tray implements the separate kitten-meta-tray executable: a
// StatusNotifierItem and dbusmenu that talks to the TUI over a Unix socket.
package tray

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/sanweiya/kitten-meta/internal/ipc"
	"github.com/sanweiya/kitten-meta/internal/system"
)

// notify is replaceable in tests so notification policy can be verified
// without touching the desktop notification daemon.
var notify = system.Notify

// Options configures the tray process.
type Options struct {
	Socket           string
	ExitOnDisconnect bool
	ParentPID        int
}

// Run starts the tray and blocks until it is closed.
func Run(opts Options) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		select {
		case <-sigCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	t := &app{opts: opts}
	t.setCancel(cancel)
	sni, err := NewSNI(t.show, t.toggle, t.menu)
	if err != nil {
		return err
	}
	t.sni = sni
	defer sni.Close()
	runtime.GC()
	debug.FreeOSMemory()
	client := ipc.NewClient(opts.Socket, t.onState, t.onGone)
	t.client = client
	client.Start(ctx)
	if opts.ParentPID > 0 {
		go t.watchParent(ctx)
	}
	log.Printf("托盘已启动：socket=%s", opts.Socket)
	<-ctx.Done()
	client.Stop()
	return nil
}

type app struct {
	opts   Options
	sni    *SNI
	client *ipc.Client

	mu            sync.Mutex
	connected     bool
	everConnected bool
	lastState     ipc.State
	goneTimer     *time.Timer
	quitOnce      sync.Once
	cancel        context.CancelFunc
}

func (a *app) setCancel(cancel context.CancelFunc) { a.cancel = cancel }

func (a *app) onState(state ipc.State) {
	a.mu.Lock()
	if a.connected && a.lastState.Equal(state) {
		a.mu.Unlock()
		return
	}
	a.connected = true
	a.everConnected = true
	a.lastState = state
	if a.goneTimer != nil {
		a.goneTimer.Stop()
		a.goneTimer = nil
	}
	a.mu.Unlock()
	a.sni.Update(state, true)
}

func (a *app) onGone() {
	a.mu.Lock()
	was := a.connected
	a.connected = false
	a.mu.Unlock()
	if was {
		a.sni.Update(ipc.State{}, false)
	}
	a.mu.Lock()
	ever := a.everConnected
	a.mu.Unlock()
	if a.opts.ExitOnDisconnect && ever {
		a.mu.Lock()
		if a.goneTimer == nil {
			a.goneTimer = time.AfterFunc(5*time.Second, func() {
				a.mu.Lock()
				ever := a.everConnected
				a.mu.Unlock()
				if ever {
					log.Printf("后台服务已断开，关闭托盘")
					a.quit()
				}
			})
		}
		a.mu.Unlock()
	}
}

func (a *app) quit() {
	a.quitOnce.Do(func() {
		if a.cancel != nil {
			a.cancel()
		}
	})
}

func (a *app) menu(id int32) {
	cmd, args, ok := a.sni.Action(id)
	if !ok {
		return
	}
	if cmd == ipc.CmdQuitTray {
		// Disconnected tray: nothing else is running.
		a.quit()
		return
	}
	// Routine toggles are reflected by the menu checkbox and tooltip. Do not
	// post a desktop notification for every click; reserve notifications for
	// failures and for actions whose result is otherwise invisible.
	timeout := 15 * time.Second
	switch cmd {
	case ipc.CmdToggleCore, ipc.CmdRestart, ipc.CmdSetSystemProxy, ipc.CmdSetTUN,
		ipc.CmdSetLAN, ipc.CmdSelectProfile, ipc.CmdUpdateProfile:
		timeout = 180 * time.Second
	case ipc.CmdQuit:
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	callErr := a.client.Call(ctx, cmd, args, nil)
	if callErr != nil {
		log.Printf("托盘命令 %s 失败：%v", cmd, callErr)
	}
	if title, body, ok := menuNotification(cmd, callErr); ok {
		notify(title, body)
	}
}

// menuNotification decides whether a tray menu action deserves a desktop
// notification. Routine toggles are already visible through the menu
// checkmarks and tooltip, so notifying on them would make the tray noisy.
func menuNotification(cmd string, callErr error) (title, body string, ok bool) {
	if callErr != nil {
		return "Kitten Meta 操作失败", callErr.Error(), true
	}
	if cmd == ipc.CmdCopyEnv {
		return "Kitten Meta", "代理环境变量已复制", true
	}
	return "", "", false
}

func (a *app) show() {
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	if connected {
		if err := a.client.Send(ipc.CmdShow, nil); err == nil {
			return
		}
	}
	launchTUI()
}

func (a *app) toggle() {
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	if connected {
		_ = a.client.Send(ipc.CmdToggleCore, nil)
	}
}

func (a *app) watchParent(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !processAlive(a.opts.ParentPID) {
				a.quit()
				return
			}
		}
	}
}

func processAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return err == syscall.EPERM
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	s := string(stat)
	if i := lastIndexByte(s, ')'); i >= 0 {
		fields := fieldsAfter(s[i+1:])
		if len(fields) > 0 && fields[0] == "Z" {
			return false
		}
	}
	return true
}

func lastIndexByte(s string, b byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == b {
			return i
		}
	}
	return -1
}

func fieldsAfter(s string) []string {
	var out []string
	start := -1
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' || s[i] == '\n' {
			if start >= 0 {
				out = append(out, s[start:i])
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, s[start:])
	}
	return out
}

func launchTUI() {
	exe, err := os.Executable()
	if err != nil {
		notify("Kitten Meta", "找不到主程序")
		return
	}
	bin := filepath.Join(filepath.Dir(exe), "kitten-meta")
	if _, err := os.Stat(bin); err != nil {
		if p, err := exec.LookPath("kitten-meta"); err == nil {
			bin = p
		} else {
			notify("Kitten Meta", "找不到 kitten-meta，可执行文件未安装")
			return
		}
	}
	if err := system.LaunchTerminal(bin); err != nil {
		notify("Kitten Meta", "启动终端失败："+err.Error())
	}
}
