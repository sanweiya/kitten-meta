# Kitten Meta

**Kitten Meta** 是一个用 Go、[Bubble Tea](https://github.com/charmbracelet/bubbletea) 与 mihomo 内核实现的 Linux 终端代理控制台。它把「状态、节点、订阅、连接、规则、日志、设置」做成键盘优先的 TUI，并通过**独立后台服务** `kitten-meta-daemon` 管理内核与托盘。关闭终端窗口只会退出 TUI，内核、后台服务和托盘图标继续运行；下次打开 TUI 会自动接管现有内核。

> 功能范围参考了同目录下的 `cat-meta`（Python/GTK 项目），但界面、交互、进程模型和托盘实现均为 TUI 重新设计，没有复用其 GTK 界面。

![概览](docs/screenshots/overview.png)

| 订阅 | 代理 |
| --- | --- |
| ![订阅](docs/screenshots/profiles.png) | ![代理](docs/screenshots/proxies.png) |

| 设置 | 日志 |
| --- | --- |
| ![设置](docs/screenshots/settings.png) | ![日志](docs/screenshots/logs.png) |

托盘图标（Cinnamon 面板）：

![托盘](docs/screenshots/tray.png)

---

## 为什么是 TUI

- **一屏掌握状态**：左侧常驻导航，右侧是当前页面；顶部栏只保留品牌、当前配置、模式与时间；侧栏底部显示运行状态与速度，底部是上下文快捷键。
- **键盘优先**：数字键切页、`/` 搜索、`:` 命令栏、`?` 快捷键帮助，所有列表都支持方向键与翻页。
- **不照搬桌面表单**：订阅、节点、连接、规则都用适合终端的列表/双栏/表格呈现；设置使用可滚动的分组行，而不是大量开关控件。
- **颜色用于识别而不是装饰**：运行/停止/异常、延迟高低、日志级别、当前选中行都有独立颜色；默认启用 24-bit 色，`--no-color` 可关闭。
- **TUI 可随时关闭**：内核与托盘在后台服务中运行，关掉终端不会断网；重新打开 TUI 会接管同一个内核。
- **可脚本化**：控制 socket 支持 `show`、`page`、`start`、`stop`、`restart`、`set-mode` 等命令，TUI、托盘和外部脚本共用同一套协议。

---

## 功能

### 内核

- 自动发现 mihomo：`settings.core_path` → 数据目录 `bin/mihomo` → 程序目录 → `/usr/local/bin`、`/usr/bin`、`PATH`。
- 从 GitHub 获取当前架构的最新 release，下载、gzip 解压、执行 `-v` 校验后原子替换；下载优先走本机 mihomo，未运行时回退到常见本地代理端口（7890/7897/7898/7899/1080），最后才直连。
- 启动前生成运行时配置，执行 `mihomo -t` 校验；端口占用、上次会话遗留进程、进程组退出都会处理。
- 实时读取 `/version`、`/connections`、`/proxies`、`/rules`，通过 `/traffic`、`/logs` WebSocket 获取速度和日志。
- 首次使用 `GEOIP`/`GEOSITE` 规则时，主动准备 GeoIP / GeoSite 数据；依次尝试 jsDelivr、GitHub 加速镜像、GitHub 原始地址和本地代理，避免 mihomo 直连 GitHub 卡住。
- 内核异常退出会关闭实际系统代理、记录日志尾部并提示。

### 订阅

- 远程订阅、本地 YAML、手动配置三种来源。
- 支持 Clash / mihomo YAML、base64 编码订阅、`Profile-Title`、`Subscription-Userinfo`。
- 原子写入；按文件 mtime/size 缓存解析结果，切页不会反复解析大订阅。
- 远程订阅可单独或批量更新；自动更新间隔可配置；当前订阅更新后自动重启内核。
- 按 `e` 用 `$VISUAL`/`$EDITOR` 编辑 YAML，保存退出后校验并热应用；本地配置不会误触发网络更新。
- 展示节点/策略组/规则/Provider 数量、流量配额与到期时间。
- 详情栏直接预览 YAML 前 18 行，导入后无需离开 TUI 即可确认内容。

### 系统集成

- 系统代理：优先使用 GNOME/Cinnamon 的 GSettings，其他桌面回退到 `~/.config/environment.d` 会话环境变量。
- **恢复语义**：开启系统代理时备份原有代理设置；关闭时恢复原设置，而不是简单写成 `none`。
- TUN：检测 `CAP_NET_ADMIN`/`CAP_NET_RAW`；设置页可按 `y` 通过 `pkexec setcap` 授权。
- 开机启动：写入 `~/.config/autostart/kitten-meta.desktop`，登录后静默启动后台服务与托盘，不弹出终端。
- 静默启动：开启后，从桌面图标/开始菜单启动时只确保后台服务与托盘运行，不打开 TUI；关闭时则自动打开终端 TUI。
- 桌面通知、终端窗口唤醒（`wmctrl`，可用时）。

### 系统托盘（独立进程）

- `kitten-meta-tray` 是独立可执行文件，由 `kitten-meta-daemon` 在启动时拉起；也可手动运行。
- 纯 Go 实现 **StatusNotifierItem + com.canonical.dbusmenu**，不依赖 GTK、XApp、CGO 或 appindicator 开发包。
- 菜单包含：显示、暂停、规则 / 全局 / 直连、虚拟网卡、系统代理、自启动、复制环境变量、退出。勾选框使用原生 dbusmenu `checkmark` 渲染。
- 托盘状态由后台服务通过 Unix socket 每秒推送；点击菜单通过同一 socket 发命令回后台服务。
- 图标由程序生成 ARGB32 `IconPixmap`，同时安装 `kitten-meta.svg`/PNG 到用户 hicolor 主题，兼容只认图标名的面板。
- **TUI 关闭后托盘继续运行**；只有后台服务退出或托盘被显式关闭时托盘才退出。托盘使用 `--exit-on-disconnect=true` 跟随后台服务生命周期。
- 菜单操作会等待后台确认；失败时弹出桌面通知（例如本地配置不能“更新订阅”、TUN 未授权），不会再静默无反应。
- 「自启动」写 `Terminal=false` 的 autostart 项，登录后只启动 daemon 与托盘；旧版本写入的终端启动项会在 daemon 启动时自动迁移。

---

## 快速开始

### 环境要求

- Linux（X11 或 Wayland 均可；托盘需要会话 D-Bus 与 StatusNotifierWatcher）
- Go **1.24+**
- 终端支持 ANSI 颜色；推荐 100×30 以上
- 可选：`wmctrl`（托盘唤醒终端）、`pkexec`（TUN 授权）、`gsettings`（桌面代理）

不需要 GTK 开发头文件、Node.js 或 Python。

### 构建

```bash
git clone <your-repo> kitten-meta
cd kitten-meta
make build
```

产物：

```text
bin/kitten-meta          TUI 前端（可随时关闭/重开）
bin/kitten-meta-daemon   长驻后台服务（内核、托盘、状态）
bin/kitten-meta-tray     独立托盘程序
```

也可以直接：

```bash
go build -o bin/kitten-meta ./cmd/kitten-meta
go build -o bin/kitten-meta-daemon ./cmd/kitten-meta-daemon
go build -o bin/kitten-meta-tray ./cmd/kitten-meta-tray
```

### 运行

```bash
./bin/kitten-meta
```

首次运行会创建示例配置「本地直连」。按 `i` 下载 mihomo，按 `Enter` 启动内核；按 `n` 导入机场订阅。

TUI 启动时会自动确保 `kitten-meta-daemon` 在运行，并由后台服务拉起托盘。**直接关闭终端窗口或按 `q` 只关闭 TUI**，内核与托盘继续运行。需要连同内核和托盘一起停止时：

- 在 TUI 中按 `Q` 并确认；
- 或执行 `:shutdown`；
- 或在托盘菜单选择「退出」。

下次运行 `kitten-meta` 会连接到现有后台服务，显示仍在运行的内核，不会重启它。

常用启动参数：

```text
--page=overview|proxies|profiles|connections|rules|logs|settings
--desktop          .desktop 启动模式（遵守“静默启动”设置；--page 存在时仍打开 TUI）
--no-tray          仅在需要新启动后台服务时不启动托盘；已有后台服务时不会改变托盘状态
--no-color         关闭颜色（默认忽略 NO_COLOR，保证 TUI 可识别）
--show             唤醒已运行的实例
--socket PATH      覆盖控制 socket 路径
--debug            同时把日志输出到 stderr
--version          打印版本
```

### 安装

用户级：

```bash
make install-user
# 或 ./scripts/install.sh --user
```

系统级：

```bash
sudo make install-system
# 或 sudo ./scripts/install.sh --system
```

用户级安装会同时创建：

- 开始菜单项：`~/.local/share/applications/kitten-meta.desktop`
- 桌面图标：`~/桌面/kitten-meta.desktop`（按 `xdg-user-dir DESKTOP` 自动定位）
- 图标：`~/.local/share/icons/hicolor/.../kitten-meta.*`
- 程序：`~/.local/bin/kitten-meta`、`kitten-meta-daemon`、`kitten-meta-tray`

用户级 `.desktop` 使用绝对 `Exec` 路径，不依赖桌面会话的 `PATH`；桌面图标会设为可执行并写入 `metadata::trusted=true`。安装后可以从开始菜单或桌面双击打开：默认会启动后台服务、托盘并打开终端 TUI；如果开启「设置 → 静默启动」，则只启动后台服务与托盘，不弹终端。即使关闭静默启动，重复点击也只会唤醒已有 TUI，不会启动第二个实例。

系统级安装会把菜单项装到 `/usr/share/applications`，不会替每个用户创建桌面图标；需要桌面图标时，把该 `.desktop` 复制到自己的桌面目录并设为可信即可。

---

## 第一次使用

1. 启动后进入「概览」。
2. 按 `i` 检查并下载 mihomo 内核（下载完成后按 `R` 重启内核）。
3. 按 `3` 进入「订阅」，按 `n`：
   - 远程订阅：粘贴 http/https 订阅链接；
   - 本地 YAML：输入文件路径；
   - 手动配置：创建后自动打开外部编辑器。
4. 选中配置按 `Enter` 使用，再按 `S` 或 `Enter` 启动内核。
5. 在「概览」按 `s` 开启系统代理，或按 `t` 使用 TUN（需授权）。

---

## 快捷键

### 全局

| 键 | 动作 |
| --- | --- |
| `1`–`7` | 切换页面（日志页上 `1`–`4` 为级别过滤） |
| `Tab` / `Shift+Tab` | 下一页 / 上一页 |
| `/` | 搜索当前页 |
| `:` | 命令栏 |
| `?` | 快捷键帮助 |
| `m` | 循环规则/全局/直连模式 |
| `S` | 启动 / 停止内核 |
| `R` | 重启内核 |
| `r` | 刷新当前页 |
| `q` | 关闭 TUI（确认；内核/托盘/后台服务继续） |
| `Q` | 停止后台服务与托盘（确认；内核按设置停止） |
| `Ctrl+C` | 关闭 TUI |

### 鼠标

| 操作 | 动作 |
| --- | --- |
| 点击左侧导航 / 顶部标签 | 切换页面 |
| 点击列表行 | 选中；再次点击执行（订阅、节点、设置） |
| 点击概览快捷开关 | 切换系统代理 / TUN / 局域网 / 开机启动 |
| 滚轮 | 滚动列表、设置或日志 |
| 点击弹窗选项 | 取消 / 确认 / 选择导入方式 |

鼠标通过终端鼠标上报工作；在部分终端中按住 `Shift` 可临时恢复文本选择。

### 概览

| 键 | 动作 |
| --- | --- |
| `Enter` | 启动内核（未运行时） |
| `s` | 系统代理开关 |
| `t` | TUN 开关 |
| `l` | 允许局域网 |
| `a` | 开机启动 |
| `i` | 检查/安装内核更新 |
| `g` | 授予 TUN 权限 |

### 代理

| 键 | 动作 |
| --- | --- |
| `↑`/`↓`、`j`/`k` | 移动当前焦点 |
| `Tab` | 策略组 / 节点列表切换焦点 |
| `←`/`→`、`h`/`l` | 切换策略组 |
| `Enter` | 使用选中节点（仅手动策略组；URLTest 等自动组由内核选择） |
| `t` | 测试选中节点延迟 |
| `T` | 测试整个策略组 |
| `r` | 刷新 |
| `g`/`G` | 跳到首/尾 |

### 订阅

| 键 | 动作 |
| --- | --- |
| `n` | 新增（远程/本地/手动） |
| `Enter` | 使用选中配置 |
| `u` / `U` | 更新当前 / 全部远程订阅 |
| `e` | 外部编辑器编辑 YAML |
| `d` | 删除（确认） |
| `R` | 重命名 |
| `a` | 切换该配置自动更新 |
| `x` | 导出 YAML |

### 连接 / 规则

| 键 | 动作 |
| --- | --- |
| `↑`/`↓` | 选择 |
| `PgUp`/`PgDn` | 翻页 |
| `x` / `X` | 关闭选中连接 / 全部断开 |
| `o` | 连接排序（主机/流量/时间） |
| `r` | 刷新 |
| `/` | 搜索主机、链路、规则或进程 |

### 日志

| 键 | 动作 |
| --- | --- |
| `1`–`4` | 全部 / info+ / warning+ / error |
| `p` | 暂停/恢复日志显示（暂停时新日志计数） |
| `f` | 跟随最新日志 |
| `c` | 清空 |
| `s` | 导出到数据目录 `logs/tui-*.log` |
| `/` | 搜索 payload |

### 设置

| 键 | 动作 |
| --- | --- |
| `↑`/`↓` | 选择 |
| `Enter` | 切换开关或编辑数值 |
| `i` | 检查/安装内核 |
| `y` | 授予 TUN 权限 |
| `o` | 打开数据目录 |
| `R` | 手动重启内核（端口、日志级别、TUN 等修改已自动应用） |

### 命令栏

```text
:start            启动内核
:stop             停止内核
:restart          重启内核
:shutdown         停止后台服务与托盘（内核按设置）
:mode rule        切换模式（rule/global/direct）
:proxy on         开启系统代理
:tun off          关闭 TUN
:lan on           允许局域网
:page logs        切换页面
:update all       更新全部远程订阅
:install-core     检查并安装最新内核
:refresh          刷新当前页
:help             打开帮助
```

---

## 数据与配置路径

遵循 XDG：

```text
~/.local/share/kitten-meta/
├── profiles/           # 每份订阅/本地配置的 YAML
├── bin/mihomo          # 下载的内核
├── logs/daemon.log     # 后台服务日志
├── logs/tui.log        # TUI 前端日志
├── logs/core.log       # mihomo stdout/stderr
├── logs/tray.log       # 托盘日志
├── geo/                # 预留
└── state/              # 系统代理备份等

~/.config/kitten-meta/
├── settings.json       # 应用设置（0600）
└── profiles.json       # 订阅索引（0600）

$XDG_RUNTIME_DIR/kitten-meta/
├── control.sock        # 后台服务 ↔ TUI/托盘 Unix socket
├── tui.lock            # TUI 单实例锁（flock）
├── daemon.pid          # 后台服务 PID
├── config.yaml         # 运行时 mihomo 配置（0600）
└── core.pid
```

如果 `XDG_RUNTIME_DIR` 不存在，runtime 目录回退到 `/tmp/kitten-meta-<uid>`。

调试/测试可覆盖：

```bash
KITTEN_META_HOME=/tmp/km/data \
KITTEN_META_CONFIG=/tmp/km/config \
KITTEN_META_RUNTIME=/tmp/km/run \
KITTEN_META_SOCKET=/tmp/km/control.sock \
./bin/kitten-meta
```

`KITTEN_META_TRAY` 可指定托盘可执行文件路径。

---

## 系统代理与 TUN

### 系统代理

- GNOME 系（Cinnamon、MATE、GNOME、Budgie…）使用 `gsettings` 写 `org.gnome.system.proxy.*`。
- 其他桌面写 `~/.config/environment.d/90-kitten-meta-proxy.conf`，并尝试更新 D-Bus 激活环境与 systemd 用户环境；新启动的应用生效。
- 开启前备份当前代理配置到 `state/system-proxy.json`；关闭时恢复原配置。
- 暂停内核或后台服务退出时**始终关闭实际系统代理**，但保留 `settings.system_proxy` 偏好；恢复内核或下次启动会自动重新应用，避免代理指向已停止的端口。关闭 TUI 不影响系统代理。

### TUN

- 需要 `CAP_NET_ADMIN` 与 `CAP_NET_RAW`。
- 设置页按 `y` 会执行 `pkexec setcap cap_net_admin,cap_net_raw+ep <mihomo>`；也可手动：

```bash
sudo setcap cap_net_admin,cap_net_raw+ep ~/.local/share/kitten-meta/bin/mihomo
```

- TUN 开启时若内核未运行会先启动，运行中则重启；同时自动补充 DNS 配置（fake-ip、nameserver 等）。
- TUN 栈可在设置页切换 `mixed` / `gvisor` / `system`；修改后若内核在运行会自动重启，失败会回滚设置。
- 未授权时点击 TUN 会直接提示授权方式，不会把开关留在“已开启”但内核实际未运行的状态。

---

## Geo 数据

当订阅规则包含 `GEOIP`、`SRC-GEOIP` 或 `GEOSITE` 时，启动前会检查：

```text
<data>/geoip.metadb
<data>/geosite.dat
```

缺失时按以下顺序下载：

1. jsDelivr `MetaCubeX/meta-rules-dat`
2. `gh-proxy.com` GitHub 镜像
3. GitHub 原始 release
4. 以上地址分别尝试直连、本机混合代理端口、常见本地代理端口（7890/7897/7898/7899/1080）与环境代理

下载后会做最小体积与内容校验，再原子写入。

---

## 资源占用

以下为 **Kitten Meta 自身进程**的实测值，**不包含 mihomo 内核**。测试环境：Linux amd64、Go 1.27、120×36 终端、30 秒采样（1 秒间隔）；CPU 为单核百分比。

| 场景 | 进程 | RSS | PSS | CPU 平均 |
| --- | --- | ---: | ---: | ---: |
| 内核停止，TUI 打开 | TUI | 15.0 MB | 14.9 MB | 0.87% |
| | daemon | 11.1 MB | 11.1 MB | 0.00% |
| | tray | 11.8 MB | 11.8 MB | 0.00% |
| | **合计** | **37.9 MB** | **37.8 MB** | **0.87%** |
| 内核停止，TUI 已关闭 | daemon + tray | 23.0 MB | 23.0 MB | 0.07% |
| 内核运行，TUI 打开 | TUI | 15.3 MB | 15.3 MB | 1.26% |
| | daemon | 16.2 MB | 16.2 MB | 0.10% |
| | tray | 13.9 MB | 13.9 MB | 0.07% |
| | **合计** | **45.5 MB** | **45.4 MB** | **1.43%** |
| 内核运行，TUI 已关闭 | daemon + tray | 29.8 MB | 29.8 MB | 0.10% |

说明：

- 测试中 mihomo 自身约 48.8 MB RSS，未计入上表。
- Go 静态二进制没有 GTK/共享库映射，因此 PSS 与 RSS 基本一致。
- TUI 的约 1% CPU 主要来自 1 Hz 全屏重绘；daemon/tray 在状态未变化时接近 0。
- 托盘只在菜单相关状态变化时重绘，图标按内核状态缓存，避免每秒重建菜单。
- TUI 不再每秒 RPC 拉取状态；状态、指标、日志、连接通过事件流更新。

复测：

```bash
# TUI 打开时
./scripts/resource-test.py --seconds 30

# 关闭 TUI 后，测量常驻 daemon + tray
./scripts/resource-test.py --seconds 30
```

与当前运行的 FlClash 的完整对比见 [docs/resource-comparison.md](docs/resource-comparison.md)。简要结论：按 RSS 约省 240 MB（71%）；关闭 TUI 后约省 258 MB（77%），CPU 基本持平；TUI 打开时 CPU 约 1.5% 单核。

脚本通过 `/proc/<pid>/status`、`smaps_rollup`、`stat` 采样，自动识别 TUI/daemon/tray，**不会统计 mihomo**。

## 架构

```text
┌─────────────────────────────┐        ┌────────────────────────────────┐
│ kitten-meta (TUI 前端)      │  RPC   │ kitten-meta-daemon (长驻)      │
│  Bubble Tea Model / Pages   │◄──────►│  Controller                    │
│  controller.Remote          │ events │   ├─ CoreManager ──────────────┼──> mihomo
└─────────────────────────────┘        │   ├─ REST / WebSocket ─────────┼──> 127.0.0.1:API
                                       │   ├─ ProfileStore              │
                                       │   └─ SystemProxy               │
                                       │  IPC server (Unix socket)      │
                                       └──────────────┬─────────────────┘
                                                      │ state 1 Hz / commands
                                             ┌────────▼─────────┐
                                             │ kitten-meta-tray │
                                             │  D-Bus SNI       │
                                             │  dbusmenu        │
                                             └──────────────────┘
```


关键设计：

- **进程职责分离**：`kitten-meta-daemon` 是唯一拥有内核、Controller、订阅状态和系统代理的进程；TUI 只是前端。
- **TUI 关闭不等于内核退出**：终端关闭、`q`、`Ctrl+C` 只断开 TUI 的 RPC 连接；daemon 和托盘继续运行。`Q`/`:shutdown`/托盘「退出」才会结束 daemon。
- **重开即接管**：TUI 通过 Unix socket 调用 `snapshot/settings/...` 并订阅事件，显示同一个内核和同一份历史数据，不会重复启动 mihomo。
- **单实例**：daemon 用 Unix socket 保证单实例；TUI 用 `flock` 保证同一时间只有一个终端界面。
- **UI 不阻塞**：启动/停止、订阅下载、内核更新、测速都通过 `tea.Cmd` 调用后台 RPC；进度通过事件流回到 TUI。
- **托盘不共享内存**：状态和命令都走 line-delimited JSON Unix socket，托盘崩溃不会影响内核。
- **托盘不依赖 GTK**：使用 godbus 导出 `org.kde.StatusNotifierItem` 与 `com.canonical.dbusmenu`，可在 Cinnamon、KDE、XFCE（配合 SNI 插件）等环境工作。
- **配置生成不改原文件**：运行时配置是订阅 YAML 的深拷贝叠加应用设置，原始订阅保留注释与顺序。

---

## 开发与测试

```bash
make test          # 单元测试
make vet           # go vet
make race          # race detector
make build
```

使用真实 mihomo 的集成测试：

```bash
make integration MIHOMO=/path/to/mihomo
# 或
KITTEN_META_TEST_MIHOMO=/path/to/mihomo go test ./internal/core -run RealMihomo -v
```

测试覆盖：

- 设置校验/原子写入/重启判定
- 订阅 YAML/base64/Header/增删改查/远程更新
- 运行时配置生成
- 内核版本解析、release 资源选择、真实 mihomo 启停
- Geo 规则识别
- IPC 状态广播、RPC 调用与事件流
- 托盘菜单结构与动作映射
- TUI 各页面在 120×36、80×24、70×24 下的尺寸与渲染

### 后台服务与接管手工检查

```bash
./bin/kitten-meta          # 启动 TUI + daemon + tray
# 在 TUI 中启动内核，然后关闭终端窗口或按 q
ps -ef | grep -E 'kitten-meta-daemon|kitten-meta-tray|mihomo'
./bin/kitten-meta          # 重新打开 TUI，应显示同一个内核与持续增长的运行时长
```

要停止全部：TUI 中按 `Q`，或托盘菜单「退出」。

### 托盘 D-Bus 手工检查

```bash
# 运行 TUI 后查找 item
gdbus call -e \
  -d org.kde.StatusNotifierWatcher \
  -o /StatusNotifierWatcher \
  -m org.freedesktop.DBus.Properties.Get \
  org.kde.StatusNotifierWatcher RegisteredStatusNotifierItems

# 查看属性 / 菜单
gdbus introspect -e -d org.kde.StatusNotifierItem-<pid>-1 -o /StatusNotifierItem
gdbus call -e -d org.kde.StatusNotifierItem-<pid>-1 \
  -o /MenuBar -m com.canonical.dbusmenu.GetLayout 0 1 "[]"

# 模拟点击“启动/停止内核”
gdbus call -e -d org.kde.StatusNotifierItem-<pid>-1 \
  -o /MenuBar -m com.canonical.dbusmenu.Event 2 clicked "<0>" 0
```

---

## 故障排查

### 托盘图标不显示

1. 确认会话 D-Bus 有 watcher/host：

```bash
gdbus call --session --dest org.kde.StatusNotifierWatcher \
  --object-path /StatusNotifierWatcher \
  --method org.freedesktop.DBus.Properties.Get \
  org.kde.StatusNotifierWatcher IsStatusNotifierHostRegistered
```

2. 查看 `~/.local/share/kitten-meta/logs/tray.log`。
3. 确认托盘程序存在：`which kitten-meta-tray`，或设置 `KITTEN_META_TRAY`。
4. 部分面板会隐藏 `Passive` 状态图标；Kitten Meta 默认保持 `Active`，仅在错误时使用 `NeedsAttention`。
5. 如果面板只认图标名，执行 `gtk-update-icon-cache -f -t ~/.local/share/icons/hicolor` 后重登面板。

### 没有颜色

Kitten Meta 默认忽略环境中的 `NO_COLOR`，因为颜色用于状态识别。若要强制单色：

```bash
kitten-meta --no-color
```

如果仍无颜色，确认终端支持 ANSI/24-bit，例如 `TERM=xterm-256color`、`COLORTERM=truecolor`。

### 启动时等待几秒

Bubble Tea 启动时会向终端查询背景色（OSC 11）。极简终端/伪终端如果不回应，会等待超时；使用常见终端（GNOME Terminal、Konsole、Kitty、Alacritty、WezTerm 等）即可。

### 端口被占用

设置页修改「混合代理端口」「控制器端口」，或检查是否有其他 mihomo：

```bash
ss -ltnp | grep -E ':(7900|19098)'
```

Kitten Meta 启动前只清理使用自己的 runtime 配置的遗留 mihomo，不会动其他实例。

### TUN 启动失败

```bash
getcap ~/.local/share/kitten-meta/bin/mihomo
```

应包含 `cap_net_admin` 和 `cap_net_raw`。没有 `pkexec` 时需手动 `setcap` 或 root 运行。

### 订阅/内核下载失败

- 订阅与内核下载优先走当前混合端口；内核未运行时回退到常见本地代理端口，再直连，最后使用环境代理。回环地址始终直连优先。
- 内核与 Geo 数据支持本地代理回退；若都没有网络，可手动把 mihomo 放到 `~/.local/share/kitten-meta/bin/mihomo`，在设置页填写路径。
- 查看 `logs/daemon.log`、`logs/tui.log`、`logs/core.log`。

### 退出后内核仍在运行

这是**预期行为**：关闭终端窗口、按 `q` 或 `Ctrl+C` 只退出 TUI，后台服务、内核和托盘继续运行。要停止内核：

- 按 `Q` 并确认；
- 执行 `:shutdown`；
- 或在托盘菜单选择「退出」。

设置项「服务退出时停止内核」控制**后台服务退出**时是否结束 mihomo；默认开启。关闭该项时，daemon 退出后内核会保留，适合外部进程管理。

---

## 第三方组件

- [Bubble Tea](https://github.com/charmbracelet/bubbletea) — MIT
- [Bubbles](https://github.com/charmbracelet/bubbles) — MIT
- [Lip Gloss](https://github.com/charmbracelet/lipgloss) — MIT
- [godbus/dbus](https://github.com/godbus/dbus) — BSD-2-Clause
- [gorilla/websocket](https://github.com/gorilla/websocket) — BSD-2-Clause
- [go-runewidth](https://github.com/mattn/go-runewidth) — MIT
- [yaml.v3](https://gopkg.in/yaml.v3) — MIT/Apache-2.0
- [mihomo](https://github.com/MetaCubeX/mihomo) — GPL-3.0（运行时下载，不随本仓库分发）

## License

MIT，见 [LICENSE](LICENSE)。
