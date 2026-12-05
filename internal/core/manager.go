// Package core owns the mihomo binary, its generated configuration, and the
// child process lifecycle.
package core

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sanweiya/kitten-meta/internal/config"
	"github.com/sanweiya/kitten-meta/internal/geodata"
	"github.com/sanweiya/kitten-meta/internal/mihomo"
	"github.com/sanweiya/kitten-meta/internal/netutil"
	"github.com/sanweiya/kitten-meta/internal/paths"
	"github.com/sanweiya/kitten-meta/internal/system"
	"github.com/sanweiya/kitten-meta/internal/version"
)

// Error is a user-facing core problem.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func coreErr(format string, args ...any) error { return &Error{Message: fmt.Sprintf(format, args...)} }

// Progress reports a percentage and a human-readable phase.
type Progress func(percent int, message string)

// Release describes a downloadable mihomo release asset.
type Release struct {
	Tag     string `json:"tag"`
	Asset   string `json:"asset"`
	URL     string `json:"url"`
	Size    int64  `json:"size"`
	Page    string `json:"page"`
	Current string `json:"current"`
}

// Manager controls one mihomo process.
type Manager struct {
	paths    paths.Paths
	settings *config.SettingsStore

	opMu sync.Mutex
	mu   sync.Mutex

	cmd         *exec.Cmd
	waitCh      chan struct{}
	gen         uint64
	api         *mihomo.Client
	apiPort     int
	apiSecret   string
	startedAt   time.Time
	intentional bool
	onExit      func(code int, err error)

	versionMu    sync.Mutex
	versionCache string
	versionPath  string
}

// New creates a manager.
func New(p paths.Paths, st *config.SettingsStore) *Manager {
	s := st.Snapshot()
	return &Manager{
		paths:     p,
		settings:  st,
		api:       mihomo.NewClient(s.APIPort, s.APISecret),
		apiPort:   s.APIPort,
		apiSecret: s.APISecret,
	}
}

// API returns a reusable client for the current controller settings.
func (m *Manager) API() *mihomo.Client {
	s := m.settings.Snapshot()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.api == nil || m.apiPort != s.APIPort || m.apiSecret != s.APISecret {
		m.api = mihomo.NewClient(s.APIPort, s.APISecret)
		m.apiPort = s.APIPort
		m.apiSecret = s.APISecret
	}
	return m.api
}

// Binary locates an executable mihomo.
func (m *Manager) Binary() (string, error) {
	s := m.settings.Snapshot()
	if p := config.ExpandPath(s.CorePath); p != "" {
		if executable(p) {
			return p, nil
		}
	}
	for _, candidate := range m.paths.CoreCandidates() {
		if executable(candidate) {
			return candidate, nil
		}
	}
	if p, err := exec.LookPath("mihomo"); err == nil {
		return p, nil
	}
	return "", coreErr("未找到 mihomo 内核，请在设置页按 i 下载")
}

func executable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0
}

// Version runs `mihomo -v` and caches the parsed version.
func (m *Manager) Version(ctx context.Context, refresh bool) string {
	binary, err := m.Binary()
	if err != nil {
		return ""
	}
	m.versionMu.Lock()
	defer m.versionMu.Unlock()
	if !refresh && m.versionPath == binary && m.versionCache != "" {
		return m.versionCache
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, binary, "-v")
	cmd.Env = m.env()
	out, _ := cmd.CombinedOutput()
	v := ParseVersion(string(out))
	m.versionPath = binary
	m.versionCache = v
	return v
}

// ParseVersion extracts vX.Y.Z from mihomo output.
func ParseVersion(text string) string {
	re := regexp.MustCompile(`v\d+\.\d+\.\d+`)
	return re.FindString(text)
}

func versionTuple(v string) []int {
	re := regexp.MustCompile(`\d+`)
	var out []int
	for _, s := range re.FindAllString(v, -1) {
		n, _ := strconv.Atoi(s)
		out = append(out, n)
	}
	return out
}

// IsNewer reports whether latest is newer than current (or current is empty).
func IsNewer(current, latest string) bool {
	a, b := versionTuple(current), versionTuple(latest)
	if len(a) == 0 {
		return len(b) > 0
	}
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return y > x
		}
	}
	return false
}

// Running reports whether the child process is alive.
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cmd != nil && m.cmd.Process != nil && m.waitCh != nil
}

// StartedAt is when the current process was launched.
func (m *Manager) StartedAt() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.startedAt
}

// PID returns the running core PID, or zero.
func (m *Manager) PID() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd == nil || m.cmd.Process == nil {
		return 0
	}
	return m.cmd.Process.Pid
}

// OnExit installs a callback invoked for unexpected exits.
func (m *Manager) OnExit(fn func(code int, err error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onExit = fn
}

// Start builds the runtime config, validates it, and launches mihomo.
func (m *Manager) Start(ctx context.Context, profile map[string]any, progress Progress) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if m.Running() {
		return nil
	}
	binary, err := m.Binary()
	if err != nil {
		return err
	}
	s := m.settings.Snapshot()
	if s.TUN && !m.NetAdminAvailable() {
		return coreErr("TUN 模式需要 CAP_NET_ADMIN/CAP_NET_RAW 权限，请在设置页按 y 授权，或以 root 运行")
	}
	report(progress, 2, "检查端口与上次会话…")
	if err := m.cleanupStale(); err != nil {
		return err
	}
	if err := checkPorts(s); err != nil {
		return err
	}
	report(progress, 8, "生成运行时配置…")
	runtimeCfg, err := config.BuildRuntime(profile, s)
	if err != nil {
		return err
	}
	if required := geodata.Required(runtimeCfg); len(required) > 0 {
		report(progress, 10, "检查 GeoIP / GeoSite 数据…")
		geoProgress := func(percent int, message string) {
			report(progress, 10+percent/3, message)
		}
		ports := []int{s.MixedPort, 7890, 7897, 7898, 7899, 1080}
		if err := geodata.Ensure(ctx, m.paths.Data, required, ports, geoProgress); err != nil {
			return coreErr("%s", err)
		}
	}
	if err := config.WriteRuntime(m.paths.RunConfig, runtimeCfg); err != nil {
		return err
	}
	report(progress, 22, "校验 mihomo 配置…")
	if ok, output := m.validate(ctx, binary, m.paths.RunConfig); !ok {
		return coreErr("配置校验失败：\n%s", tailLines(output, 8))
	}
	if err := os.MkdirAll(filepath.Dir(m.paths.CoreLog), 0o755); err != nil {
		return err
	}
	logFile, err := os.OpenFile(m.paths.CoreLog, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return coreErr("打开内核日志失败：%s", err)
	}
	_, _ = fmt.Fprintf(logFile, "===== %s %s · %s =====\n", version.AppName, version.Version, time.Now().Format("2006-01-02 15:04:05"))
	cmd := exec.Command(binary, "-d", m.paths.Data, "-f", m.paths.RunConfig)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.Env = m.env()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return coreErr("启动内核失败：%s", err)
	}
	_ = logFile.Close()
	_ = os.WriteFile(m.paths.CorePID, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	waitCh := make(chan struct{})
	m.mu.Lock()
	m.gen++
	gen := m.gen
	m.cmd = cmd
	m.waitCh = waitCh
	m.startedAt = time.Now()
	m.intentional = false
	m.mu.Unlock()
	go m.watch(cmd, waitCh, gen)
	report(progress, 30, "等待控制器就绪…")

	api := m.API()
	deadline := time.Now().Add(100 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		exited := false
		select {
		case <-waitCh:
			exited = true
		default:
		}
		if exited || !processAlive(cmd.Process.Pid) {
			break
		}
		probeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		_, verr := api.Version(probeCtx)
		cancel()
		if verr == nil {
			ready = true
			break
		}
		select {
		case <-ctx.Done():
			m.stopLocked()
			return ctx.Err()
		case <-time.After(350 * time.Millisecond):
		}
	}
	if !ready {
		tail := m.LogTail(14)
		m.stopLocked()
		if tail != "" {
			return coreErr("mihomo 未能就绪：\n%s", tail)
		}
		return coreErr("mihomo 在 100 秒内未能启动")
	}
	report(progress, 100, "内核已启动")
	return nil
}

func (m *Manager) watch(cmd *exec.Cmd, waitCh chan struct{}, gen uint64) {
	err := cmd.Wait()
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	m.mu.Lock()
	current := m.gen == gen
	if m.cmd == cmd {
		m.cmd = nil
		m.startedAt = time.Time{}
	}
	if m.waitCh == waitCh {
		m.waitCh = nil
	}
	intentional := m.intentional
	fn := m.onExit
	m.mu.Unlock()
	close(waitCh)
	if current {
		_ = os.Remove(m.paths.CorePID)
	}
	if current && !intentional && fn != nil {
		fn(code, err)
	}
}

// Stop terminates the process group gracefully, then forcefully.
func (m *Manager) Stop() {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.stopLocked()
}

func (m *Manager) stopLocked() {
	m.mu.Lock()
	cmd := m.cmd
	waitCh := m.waitCh
	m.intentional = true
	m.cmd = nil
	m.startedAt = time.Time{}
	m.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	if waitCh != nil {
		select {
		case <-waitCh:
		case <-time.After(6 * time.Second):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			select {
			case <-waitCh:
			case <-time.After(2 * time.Second):
			}
		}
	}
	_ = os.Remove(m.paths.CorePID)
}

func (m *Manager) validate(ctx context.Context, binary, cfgPath string) (bool, string) {
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, binary, "-t", "-d", m.paths.Data, "-f", cfgPath)
	cmd.Env = m.env()
	out, err := cmd.CombinedOutput()
	if cctx.Err() == context.DeadlineExceeded {
		return false, "配置校验超时"
	}
	if err != nil {
		return false, strings.TrimSpace(string(out))
	}
	return true, strings.TrimSpace(string(out))
}

func (m *Manager) env() []string {
	env := os.Environ()
	env = append(env, "MIHOMO_HOME="+m.paths.Data)
	if _, ok := os.LookupEnv("GOGC"); !ok {
		env = append(env, "GOGC=50")
	}
	return env
}

func checkPorts(s config.Settings) error {
	for _, item := range []struct {
		port  int
		label string
	}{
		{s.MixedPort, "混合代理端口"},
		{s.APIPort, "控制器端口"},
	} {
		if item.port < 1 || item.port > 65535 {
			return coreErr("%s %d 无效", item.label, item.port)
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", item.port))
		if err != nil {
			return coreErr("%s %d 已被占用", item.label, item.port)
		}
		_ = ln.Close()
	}
	return nil
}

func (m *Manager) cleanupStale() error {
	data, err := os.ReadFile(m.paths.CorePID)
	if err != nil {
		return nil
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		_ = os.Remove(m.paths.CorePID)
		return nil
	}
	if !processAlive(pid) {
		_ = os.Remove(m.paths.CorePID)
		return nil
	}
	cmdline, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if !bytes.Contains(cmdline, []byte(m.paths.RunConfig)) {
		_ = os.Remove(m.paths.CorePID)
		return nil
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	for i := 0; i < 40; i++ {
		if !processAlive(pid) {
			_ = os.Remove(m.paths.CorePID)
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = os.Remove(m.paths.CorePID)
	return nil
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	text := string(stat)
	if i := strings.LastIndex(text, ")"); i >= 0 {
		fields := strings.Fields(text[i+1:])
		if len(fields) > 0 && fields[0] == "Z" {
			return false
		}
	}
	return true
}

// LogTail returns the last n lines of the core log without loading large files whole.
func (m *Manager) LogTail(n int) string {
	if n <= 0 {
		return ""
	}
	f, err := os.Open(m.paths.CoreLog)
	if err != nil {
		return ""
	}
	defer f.Close()
	const maxRead = 64 << 10
	if st, err := f.Stat(); err == nil && st.Size() > maxRead {
		if _, err := f.Seek(-maxRead, io.SeekEnd); err == nil {
			data, err := io.ReadAll(f)
			if err != nil {
				return ""
			}
			// Drop the partial first line after a mid-file seek.
			if idx := bytes.IndexByte(data, '\n'); idx >= 0 {
				data = data[idx+1:]
			}
			return tailLines(string(data), n)
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return ""
	}
	return tailLines(string(data), n)
}

func tailLines(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// Memory returns the process RSS in bytes.
func (m *Manager) Memory() int64 {
	pid := m.PID()
	if pid == 0 {
		return 0
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, _ := strconv.ParseInt(fields[1], 10, 64)
				return kb * 1024
			}
		}
	}
	return 0
}

// NetAdminAvailable reports whether TUN can be created.
func (m *Manager) NetAdminAvailable() bool {
	if os.Geteuid() == 0 {
		return true
	}
	binary, err := m.Binary()
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "getcap", binary).Output()
	if err != nil {
		return false
	}
	s := strings.ToLower(string(out))
	return strings.Contains(s, "cap_net_admin") && strings.Contains(s, "cap_net_raw")
}

// GrantTUN asks polkit for the two capabilities required by TUN.
func (m *Manager) GrantTUN(ctx context.Context) error {
	binary, err := m.Binary()
	if err != nil {
		return err
	}
	pkexec, err := exec.LookPath("pkexec")
	if err != nil {
		return coreErr("系统缺少 pkexec，无法请求授权")
	}
	cctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, pkexec, "setcap", "cap_net_admin,cap_net_raw+ep", binary)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return coreErr("TUN 授权失败：%s", msg)
	}
	if !m.NetAdminAvailable() {
		return coreErr("授权命令已执行，但未检测到 capabilities")
	}
	return nil
}

// CheckUpdate resolves the latest release and compares versions.
func (m *Manager) CheckUpdate(ctx context.Context) (Release, error) {
	rel, err := m.ResolveRelease(ctx)
	if err != nil {
		return Release{}, err
	}
	rel.Current = m.Version(ctx, true)
	return rel, nil
}

// ResolveRelease queries GitHub and selects the asset for this architecture.
func (m *Manager) ResolveRelease(ctx context.Context) (Release, error) {
	proxyPort := 0
	if m.Running() {
		proxyPort = m.settings.Snapshot().MixedPort
	}
	release, err := netutil.GitHubLatestRelease(ctx, version.CoreRepo, proxyPort)
	if err != nil {
		return Release{}, coreErr("无法获取最新版本：%s", err)
	}
	tag, _ := release["tag_name"].(string)
	if ParseVersion(tag) == "" {
		return Release{}, coreErr("GitHub 返回的版本号无效")
	}
	assets, _ := release["assets"].([]any)
	name, url, size := selectAsset(assets, runtime.GOARCH, tag)
	page, _ := release["html_url"].(string)
	return Release{Tag: tag, Asset: name, URL: url, Size: size, Page: page}, nil
}

func selectAsset(assets []any, arch, tag string) (name, url string, size int64) {
	type asset struct {
		name string
		url  string
		size int64
	}
	var list []asset
	for _, raw := range assets {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		n, _ := m["name"].(string)
		u, _ := m["browser_download_url"].(string)
		sz, _ := m["size"].(float64)
		list = append(list, asset{name: n, url: u, size: int64(sz)})
	}
	pick := func(pred func(string) bool) (asset, bool) {
		for _, a := range list {
			if pred(a.name) {
				return a, true
			}
		}
		return asset{}, false
	}
	if a, ok := pick(func(n string) bool {
		return strings.Contains(n, "linux-"+arch+"-compatible-") && strings.HasSuffix(n, ".gz")
	}); ok {
		return a.name, a.url, a.size
	}
	if a, ok := pick(func(n string) bool {
		return strings.Contains(n, "linux-"+arch+"-") && strings.HasSuffix(n, ".gz") &&
			!strings.Contains(n, "go1") && !strings.Contains(n, "-v1-") &&
			!strings.Contains(n, "-v2-") && !strings.Contains(n, "-v3-")
	}); ok {
		return a.name, a.url, a.size
	}
	name = fmt.Sprintf("mihomo-linux-%s-compatible-%s.gz", arch, tag)
	url = fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", version.CoreRepo, tag, name)
	return name, url, 0
}

// Install downloads and atomically installs a release.
func (m *Manager) Install(ctx context.Context, rel Release, progress Progress) (string, error) {
	if rel.URL == "" {
		var err error
		rel, err = m.ResolveRelease(ctx)
		if err != nil {
			return "", err
		}
	}
	report(progress, 3, "下载 "+rel.Tag+"…")
	proxyPort := 0
	if m.Running() {
		proxyPort = m.settings.Snapshot().MixedPort
	}
	data, err := netutil.Download(ctx, rel.URL, proxyPort, 128<<20, func(done, total int64) {
		percent := 5
		if total > 0 {
			percent = 5 + int(done*80/total)
		}
		report(progress, percent, fmt.Sprintf("下载内核 %s…", formatBytes(done)))
	})
	if err != nil {
		return "", coreErr("下载 mihomo 失败：%s", err)
	}
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return "", coreErr("解压内核失败：%s", err)
		}
		data, err = io.ReadAll(io.LimitReader(zr, 256<<20))
		_ = zr.Close()
		if err != nil {
			return "", coreErr("解压内核失败：%s", err)
		}
	}
	report(progress, 90, "校验内核…")
	if err := os.MkdirAll(m.paths.Bin, 0o755); err != nil {
		return "", err
	}
	tmp := filepath.Join(m.paths.Bin, ".mihomo-new")
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, tmp, "-v").CombinedOutput()
	if err != nil || ParseVersion(string(out)) == "" {
		_ = os.Remove(tmp)
		return "", coreErr("下载的内核无法运行：%s", strings.TrimSpace(string(out)))
	}
	target := filepath.Join(m.paths.Bin, "mihomo")
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := m.settings.Update(func(s *config.Settings) { s.CorePath = target }); err != nil {
		return "", err
	}
	m.versionMu.Lock()
	m.versionCache = ""
	m.versionPath = ""
	m.versionMu.Unlock()
	report(progress, 100, "内核已安装")
	return target, nil
}

// OpenDataDir opens the data directory in the desktop file manager.
func (m *Manager) OpenDataDir() error {
	return system.OpenPath(m.paths.Data)
}

func report(fn Progress, percent int, message string) {
	if fn != nil {
		fn(percent, message)
	}
}

func formatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB"}
	v := float64(n)
	for _, u := range units {
		v /= 1024
		if v < 1024 {
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%.1f TB", v/1024)
}

// ErrNotInstalled can be used by callers to distinguish a missing binary.
var ErrNotInstalled = errors.New("mihomo 未安装")
