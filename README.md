# Kitten Meta

<img src="assets/kitten-meta.svg" width="72" alt="Kitten Meta">

**Kitten Meta** 是一个使用 Go、[Bubble Tea](https://github.com/charmbracelet/bubbletea) 与 [mihomo](https://github.com/MetaCubeX/mihomo) 内核打造的 Linux 终端代理控制台。它提供覆盖「概览、代理、订阅、连接、规则、日志、设置」的键盘优先 + 全鼠标交互 TUI，并通过独立后台服务 `kitten-meta-daemon` 与纯 Go 系统托盘 `kitten-meta-tray` 管理内核生命周期与系统代理——关闭终端窗口不会断网，重新打开 TUI 即可接管现有内核。

![概览](docs/screenshots/preview.png)

---

## 核心特性

### 1. 终端优先，兼具完整鼠标交互
- **自适应布局**：常规宽度采用「左侧常驻导航 + 右侧内容区」，窄终端自动或手动切换为紧凑顶部标签模式。
- **即点即用**：支持点击侧栏/顶部标签切页、点击列表选中并二次点击执行、滚轮滚动，以及点击顶栏 `[规则模式]` / 概览与代理页 `[规则] [全局] [直连]` 胶囊按钮切换代理模式。
- **外部编辑不失焦**：按 `e` 调用 `$VISUAL`/`$EDITOR` 编辑 YAML，退出回到 TUI 后自动重新启用终端鼠标上报并校验热应用。
- **颜色服务于状态识别**：运行/停止/异常、节点延迟分级、日志级别与当前选中项均使用明确配色（默认启用色彩，可用 `--no-color` 关闭）。

### 2. 进程分离与低内存设计
- **三进程分工**：`kitten-meta`（TUI 前端）、`kitten-meta-daemon`（常驻后台服务）、`kitten-meta-tray`（独立托盘进程）。关闭 TUI 仅断开 RPC 连接，内核与托盘保持运行。
- **低内存占用**：
  - 后台服务（`GOGC=30`、`GOMEMLIMIT=16MiB`）、托盘（`GOGC=25`、`GOMEMLIMIT=8MiB`）与 mihomo 子进程（`GOGC=50`）分别配置了轻量 GC/内存上限。
  - 无 TUI 客户端连接时自动释放仅 TUI 使用的连接/规则缓存、放慢后台轮询并将闲置堆内存归还操作系统；TUI 打开或外部查询时按需实时拉取。
  - 订阅存储仅按 `mtime`/`size` 缓存统计摘要而不长期持有完整 YAML AST；mihomo API 响应采用流式 JSON 解码。

### 3. 内核与订阅管理
- **内核自动管理**：按 `settings.core_path` → 数据目录 `bin/mihomo` → 程序目录 → 系统 `PATH` 查找内核；支持从 GitHub Release 拉取对应架构的最新 mihomo（下载、`gzip` 解压、`mihomo -v` 校验并原子替换）。
- **多来源订阅**：支持远程订阅（YAML / base64、`Profile-Title`、`Subscription-Userinfo`）、本地 YAML 文件与手动新建配置。
- **配置管理**：支持 `[`/`]` 或鼠标按钮上下调整顺序、单独/批量更新、定时自动更新、外部编辑器修改、导出 YAML，以及启动前 `mihomo -t` 校验。
- **Geo 数据准备**：规则包含 `GEOIP`、`SRC-GEOIP` 或 `GEOSITE` 时自动校验并下载 `geoip.metadb` / `geosite.dat`（依次尝试 jsDelivr、GitHub 镜像、GitHub 原始地址，并支持本地代理回退）。

### 4. 纯 Go 独立系统托盘（无 GTK / CGO 依赖）
- 基于 `godbus/dbus` 实现 `org.kde.StatusNotifierItem` 与 `com.canonical.dbusmenu`，不依赖 GTK、XApp、CGO 或 AppIndicator 开发包，适用于 Cinnamon、KDE、XFCE（SNI 插件）等桌面环境。
- 托盘菜单支持：**打开主界面**、**启动/停止内核**、**重启内核**、**代理模式（规则/全局/直连）**、**快捷切换节点**（主策略组前 64 个节点）、**切换配置**、**更新当前订阅**、**系统代理**、**虚拟网卡（TUN）**、**允许局域网**、**自启动**、**复制环境变量**、**退出**。
- 图标根据内核状态生成并缓存 ARGB32 `IconPixmap`，D-Bus 菜单更新采用串行队列与状态去重，异常操作会弹出桌面通知提示。

### 5. Linux 系统集成
- **系统代理**：GNOME / Cinnamon / MATE / Budgie 等桌面优先使用 `gsettings`，其他桌面回退写入 `~/.config/environment.d/90-kitten-meta-proxy.conf` 并同步 D-Bus / systemd 用户环境；开启前备份原有设置，关闭时完整恢复。
- **TUN 权限**：自动检测 `CAP_NET_ADMIN` / `CAP_NET_RAW`，在概览/设置页支持通过 `pkexec setcap` 一键授权，支持 `mixed` / `gvisor` / `system` 栈切换。
- **桌面启动与唤醒**：支持 `.desktop` 静默启动与单实例窗口唤醒（`wmctrl` / `xdotool`），重复点击桌面图标只会前置已有窗口。

---

## 快速开始

### 环境要求
- Linux（X11 或 Wayland；系统托盘需会话 D-Bus 及 StatusNotifierHost）
- Go **1.24+**（仅源码构建需要，零 CGO 依赖）
- 终端支持 ANSI 色彩（建议 100×30 以上）
- 可选系统工具：`gsettings`（桌面代理）、`pkexec`（TUN 授权）、`wmctrl` 或 `xdotool`（唤醒终端窗口）

### 构建

```bash
git clone https://github.com/sanweiya/kitten-meta.git
cd kitten-meta
make build
```

构建产物位于 `bin/`：

```text
bin/kitten-meta          # TUI 前端（可随时关闭或重开）
bin/kitten-meta-daemon   # 常驻后台服务（管理内核、订阅、托盘与系统代理）
bin/kitten-meta-tray     # 独立系统托盘程序
```

### 安装与卸载

用户级安装（推荐，安装到 `~/.local/bin` 并创建开始菜单与桌面快捷方式）：

```bash
make install-user
# 或 ./scripts/install.sh --user
```

系统级安装（安装到 `/usr/local/bin` 与 `/usr/share/applications`）：

```bash
sudo make install-system
# 或 sudo ./scripts/install.sh --system
```

卸载用户级安装：

```bash
make uninstall-user
```

### 运行与命令行参数

```bash
kitten-meta
```

常用启动参数：

```text
--page=overview|proxies|profiles|connections|rules|logs|settings
                   启动后直接进入指定页面
--desktop          桌面快捷方式启动模式（遵守「静默启动」设置；指定 --page 时仍打开 TUI）
--no-tray          需要新建后台服务时不启动托盘
--show             唤醒已运行的 TUI 实例
--socket PATH      覆盖控制 socket 路径
--no-color         关闭终端彩色输出（默认忽略 NO_COLOR 环境变量）
--debug            同时将日志输出到 stderr
--version          输出版本与构建信息
```

首次使用流程：
1. 启动 `kitten-meta` 进入「概览」（初次运行会自带示例配置「本地直连」）。
2. 按 `i` 下载安装 mihomo 内核。
3. 按 `3` 进入「订阅」，按 `n` 导入远程订阅、本地 YAML 或手动新建配置，选中后按 `Enter` 设为当前配置。
4. 按 `S`（或在未运行时按 `Enter`）启动内核。
5. 在「概览」按 `s` 开启系统代理，或按 `t` 开启 TUN 模式（需先按 `g` / 设置页 `y` 授权）。

> 提示：按 `q`、`Ctrl+C` 或直接关闭终端只会退出 TUI；要连同后台服务、内核与托盘一并停止，请在 TUI 中按 `Q` 并确认、执行 `:shutdown`，或在托盘菜单选择「退出」。

---

## 快捷键与鼠标操作

### 全局快捷键

| 按键 | 功能 |
| --- | --- |
| `1`–`7` | 切换页面（在日志页 `1`–`4` 用于筛选日志级别） |
| `Tab` / `Shift+Tab` | 下一页 / 上一页 |
| `/` | 搜索当前页 |
| `:` | 打开底部命令栏 |
| `?` | 打开快捷键帮助弹窗 |
| `m` | 循环切换代理模式（规则 / 全局 / 直连） |
| `S` | 启动 / 停止内核 |
| `R` | 重启内核 |
| `r` | 刷新当前页数据 |
| `q` / `Ctrl+C` | 关闭 TUI（后台服务、内核与托盘继续运行） |
| `Q` | 停止后台服务与托盘（确认；内核按设置处理） |

### 鼠标操作

| 操作 | 功能 |
| --- | --- |
| 点击侧栏 / 顶部紧凑标签 | 切换页面 |
| 点击顶栏模式标签（如 `[规则模式]`） | 打开代理模式选择弹窗 |
| 点击概览 / 代理页 `[规则] [全局] [直连]` | 直接切换代理模式 |
| 点击概览状态区域 / 快捷开关 | 启动/停止内核；切换系统代理、TUN、允许局域网、开机启动 |
| 点击列表行 | 选中条目；再次点击执行对应操作（切换配置、选择节点、编辑设置） |
| 点击订阅操作按钮 | `更新` / `编辑配置` / `重命名` / `↑ 上移` / `↓ 下移` / `删除` / `+ 新增配置` |
| 鼠标滚轮 | 上下滚动列表、设置或日志 |
| 点击弹窗按钮 / 弹窗外部 | 执行选项或关闭帮助/模式选择弹窗 |

> 在终端内需要划词复制时，按住 `Shift` 即可临时绕过终端鼠标上报进行文本选择。

### 页面快捷键

- **概览**：`Enter` 启动内核（未运行时）、`s` 系统代理、`t` TUN、`l` 允许局域网、`a` 开机启动、`c` 复制代理环境变量、`i` 检查/下载内核、`g` 授予 TUN 权限
- **代理**：`↑`/`↓`（`j`/`k`）移动、`←`/`→`（`h`/`l`）切换策略组/节点列、`Enter` 使用选中节点、`t` 测节点延迟、`T` 测整组延迟、`o` 切换排序（默认 / 延迟 / 名称）、`g`/`G` 首尾跳转
- **订阅**：`n` 新增、`Enter` 使用、`u` / `U` 更新当前/全部远程订阅、`e` 外部编辑器编辑、`[` / `]` 上移/下移、`R` 重命名、`a` 自动更新开关、`x` 导出、`d` 删除
- **连接 / 规则**：`↑`/`↓` 选择、`PgUp`/`PgDn` 翻页、`x` / `X` 关闭选中/全部连接、`o` 连接排序（主机 / 流量 / 最新）、`r` 刷新、`/` 搜索
- **日志**：`1`–`4` 级别筛选（全部 / info+ / warning+ / error）、`p` 暂停/恢复、`f` 跟随最新、`c` 清空、`s` 导出到 `logs/tui-*.log`、`/` 搜索
- **设置**：`↑`/`↓` 选择、`Enter` 切换开关或编辑数值、`i` 检查/安装内核、`y` 授予 TUN 权限、`o` 打开数据目录、`R` 手动重启内核

### 常用命令（`:`）

```text
:start | :stop | :restart | :shutdown
:mode rule | global | direct
:proxy on | off
:tun on | off
:lan on | off
:page overview | proxies | profiles | connections | rules | logs | settings
:update all | :install-core | :refresh | :help | :quit
```

---

## 架构与数据路径

```text
┌─────────────────────────────┐        ┌────────────────────────────────┐
│ kitten-meta (TUI 前端)      │  RPC   │ kitten-meta-daemon (后台服务)   │
│  Bubble Tea Model / Pages   │◄──────►│  Controller                    │
│  controller.Remote          │ events │   ├─ CoreManager ──────────────┼──> mihomo
└─────────────────────────────┘        │   ├─ REST / WebSocket ─────────┼──> 127.0.0.1:API
                                       │   ├─ ProfileStore              │
                                       │   └─ SystemProxy               │
                                       │  IPC Server (Unix socket)      │
                                       └──────────────┬─────────────────┘
                                                      │ state / commands
                                             ┌────────▼─────────┐
                                             │ kitten-meta-tray │
                                             │  D-Bus SNI       │
                                             │  dbusmenu        │
                                             └──────────────────┘
```

遵循 XDG 目录规范：

```text
~/.local/share/kitten-meta/
├── profiles/           # 订阅与本地配置 YAML
├── bin/mihomo          # 自动下载或放置的 mihomo 内核
├── geoip.metadb        # GeoIP 数据库（按需准备）
├── geosite.dat         # GeoSite 数据库（按需准备）
├── logs/               # daemon.log / tui.log / core.log / tray.log / tui-*.log
└── state/              # 系统代理备份等状态文件

~/.config/kitten-meta/
├── settings.json       # 应用设置（0600）
└── profiles.json       # 订阅索引（0600）

$XDG_RUNTIME_DIR/kitten-meta/   # 若未设置则回退到 /tmp/kitten-meta-<uid>（0700，属主须为当前 UID）
├── control.sock        # 后台服务 Unix socket（可用 --socket / KITTEN_META_SOCKET 指定）
├── control.sock.lock   # IPC server 并发锁（<socket>.lock）
├── tui.lock            # TUI 单实例文件锁（自定义 socket 时为 <socket>.tui.lock）
├── daemon.pid          # 后台服务 PID
├── config.yaml         # 生成的运行时 mihomo 配置（0600）
└── core.pid            # 内核 PID
```

后台实例锁位于 `$XDG_RUNTIME_DIR/kitten-meta-locks/`（未设置 `XDG_RUNTIME_DIR` 时为 `/tmp/kitten-meta-locks-<uid>/`，0700），分别按 `KITTEN_META_HOME`、`KITTEN_META_CONFIG`、`KITTEN_META_RUNTIME` 三个目录加锁；任一目录被其他实例共享都会拒绝启动，避免共享 `settings.json`、`profiles.json`、`config.yaml` 与轮转日志。

可通过环境变量覆盖目录或二进制路径：`KITTEN_META_HOME`、`KITTEN_META_CONFIG`、`KITTEN_META_RUNTIME`、`KITTEN_META_SOCKET`、`KITTEN_META_TRAY`。如需同时运行多个后台实例，必须分别设置独立的 `KITTEN_META_HOME`、`KITTEN_META_CONFIG` 与 `KITTEN_META_RUNTIME`；系统代理、autostart 等桌面级资源仍是全局状态，建议只让一个实例接管系统代理。

---

## 开发、测试与资源测量

```bash
make test          # 单元测试
make vet           # go vet 静态检查
make race          # 竞态检测
make build         # 构建三个二进制到 bin/
```

使用真实 `mihomo` 二进制运行集成测试：

```bash
make integration MIHOMO=/path/to/mihomo
```

本地测量 `kitten-meta` / `daemon` / `tray` 自身内存与 CPU（不包含 `mihomo` 内核）：

```bash
./scripts/resource-test.py --seconds 30
```

历史版本与桌面客户端（FlClash）的对比测试方法及采样结果见 [docs/resource-comparison.md](docs/resource-comparison.md)。

---

## 故障排查

- **托盘图标不显示**：确认桌面环境存在 `org.kde.StatusNotifierWatcher` 服务；查看 `~/.local/share/kitten-meta/logs/tray.log`；确认 `kitten-meta-tray` 位于 `PATH` 或通过 `KITTEN_META_TRAY` 指定路径。
- **TUN 无法开启**：执行 `getcap ~/.local/share/kitten-meta/bin/mihomo` 检查是否包含 `cap_net_admin` 与 `cap_net_raw`；无 `pkexec` 时可手动执行 `sudo setcap cap_net_admin,cap_net_raw+ep ~/.local/share/kitten-meta/bin/mihomo`。
- **端口冲突**：可在「设置」页调整「混合代理端口」与「控制器端口」，或用 `ss -ltnp` 排查端口占用。
- **没有颜色**：默认忽略 `NO_COLOR`，若仍单色请确认终端支持 256/TrueColor（如 `TERM=xterm-256color`、`COLORTERM=truecolor`）。
- **运行时目录所有者不匹配**：`Runtime` 目录强制要求 `0700` 且属主为当前 UID；以 `sudo` 运行 daemon 时请设置独立的 `KITTEN_META_RUNTIME` 或 `unset XDG_RUNTIME_DIR`（默认回退到 `/tmp/kitten-meta-0`）。

---

## 第三方组件与许可证

- [Bubble Tea](https://github.com/charmbracelet/bubbletea) / [Bubbles](https://github.com/charmbracelet/bubbles) / [Lip Gloss](https://github.com/charmbracelet/lipgloss) — MIT
- [godbus/dbus](https://github.com/godbus/dbus) / [gorilla/websocket](https://github.com/gorilla/websocket) — BSD-2-Clause
- [go-runewidth](https://github.com/mattn/go-runewidth) — MIT
- [yaml.v3](https://gopkg.in/yaml.v3) — MIT / Apache-2.0
- [mihomo](https://github.com/MetaCubeX/mihomo) — GPL-3.0（运行时由用户按需下载，不随本仓库源码分发）

本项目使用 **MIT License** 开源，详见 [LICENSE](LICENSE)。
