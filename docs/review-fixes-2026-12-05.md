# Kitten Meta 修复提交复审报告

- 复审日期：2026-12-05
- 复审对象：[fix-report-2026-12-05.md](fix-report-2026-12-05.md) 与提交 `e9111ad`
- 复审范围：本次修复涉及的 daemon 生命周期、IPC 锁、运行时配置、系统代理、配置与订阅存储、TUI 交互、日志轮转、文档与测试
- 复审方式：阅读提交 diff + 全量测试/静态检查 + 隔离环境中的针对性复现
- 结论：修复总体方向正确，大部分问题已解决；但存在 6 项由修复引入或未完成的高优先级问题，以及若干中低优先级边界问题
- 本次复审未修改任何项目文件；复现用临时目录与 daemon 进程均已清理

---

## 一、验证基线

| 检查 | 结果 |
| --- | --- |
| `go test -count=1 ./...` | 通过 |
| `go vet ./...` | 通过 |
| `go test -race -count=1 ./...` | 通过 |
| `gofmt -l .` | 输出为空 |
| `go mod tidy -diff` | 无差异 |
| 工作区状态 | 干净，`e9111ad` 领先 `origin/main` 1 个提交 |

关键包覆盖率与修复报告基本一致：

| 包 | 覆盖率 |
| --- | ---: |
| `internal/daemon` | 22.7% |
| `internal/paths` | 50.0% |
| `internal/system` | 37.4% |
| `internal/netutil` | 58.1% |
| `internal/config` | 72.2% |
| `internal/tui` | 54.6% |
| `internal/controller` | 15.0% |
| `internal/core` | 13.9% |
| `internal/app` | 0.7% |

## 二、修复有效的部分

以下修复经代码与测试核对，基本成立：

- IPC `NewServer` 新增 `<socket>.lock`，并发测试在 10×20 轮中严格只有一个胜出。
- `BuildRuntime` 清理了 `port`、`socks-port`、`listeners`、`authentication`、`external-ui*`、`external-doh-server` 等字段，并在 `AllowLAN=false` 时强制 `bind-address=127.0.0.1`。
- `OpenURI`、`LaunchTerminal` 增加了 `go cmd.Wait()`；`OpenDataDir` 改为复用 `system.OpenPath`。
- `maxDownload` 未知长度时从 64 KiB 起步，不再预分配 64 MiB。
- `SetPorts`/`SetLogLevel`/`SetCorePath` 改为 180s RPC，`AddRemoteProfile` 增至 180s。
- 配置与订阅索引的 JSON 解析失败会备份为 `.corrupt-*` 并恢复默认值。
- base64 配置在 `AddManual`/`AddLocalFile`/`SaveContent` 中统一解码后落盘。
- `ProfileStore` 的主要写入操作增加了内存/文件回滚；`Delete` 不再复用底层切片。
- 日志恢复、清空改为异步 `tea.Cmd`；`Ctrl+C` 在弹窗/搜索/命令栏下可退出。
- `pendingRestart` 在真正重启（PID/StartedAt 变化）、停止或启停成功后清除。
- 托盘失败增加指数退避与最大快速失败次数，并在放弃时关闭 `ShowTray`。
- 核心进程引入 `gen`/`waitCh` 代次，旧的 `watch` 不会清理新进程的 PID 或触发旧回调。

---

## 三、高优先级问题

### 1. daemon 锁按 runtime 固定，破坏了 `--socket` / `KITTEN_META_SOCKET` 多实例

相关位置：

- `internal/paths/paths.go:82`：`DaemonLock = runtime/daemon.lock`
- `internal/daemon/daemon.go:53-55`：仅覆盖 `p.Socket`
- `internal/daemon/daemon.go:62`：获取固定的 `p.DaemonLock`
- `internal/app/app.go:201-215`：启动 daemon 时传入 `--socket`，但等待自定义 socket

隔离复现结果：

```text
A：默认 socket（<runtime>/control.sock）启动成功
B：同一 runtime，--socket <runtime>/custom.sock
    B 退出码 0（被 daemon 锁判定为已有实例）
    custom.sock 不存在
```

影响：

- 已有默认 daemon 时，`--socket` 自定义实例无法启动。
- 自定义 socket daemon 运行时会反过来阻塞正常启动。
- `ensureDaemon` 把子进程的正常退出当成「可能在竞争」，继续等待 8 秒，最终报「后台服务在 8 秒内未就绪」，用户难以定位真实原因。

建议：

- 让 daemon 锁与 socket 绑定，例如 `p.Socket + ".daemon.lock"`；或要求自定义 socket 必须配套 `KITTEN_META_RUNTIME`，并在文档中明确。
- 增加「同一 runtime、不同 socket 并发启动」的回归测试。

### 2. 切页防抖会把旧页面写回 `LastPage`

相关位置：

- `internal/tui/model.go:254-260`
- `internal/tui/update.go:72-78`

复现序列：

1. 当前 `LastPage = overview`。
2. 切到 Profiles：`pageSaveSeq` 递增，600ms tick 等待中。
3. 在 tick 触发前切回 Overview：因为 `id == m.settings.LastPage`，不会递增序号，也不会取消旧 tick。
4. 旧 tick 触发时序号仍然匹配，`msg.page ("profiles") != m.settings.LastPage ("overview")`，于是把 `LastPage` 写成 `profiles`。

结果：当前固定显示 Overview，但下次启动 TUI 会打开 Profiles。

建议：

- 每次 `navigate` 都递增序号并替换旧 tick，或在返回已持久页面时显式使旧 tick 失效。
- 增加快速往返切页的回归测试。

### 3. `syncInitialSystemProxy` 与 `SetSystemProxy` / `Stop` 存在竞态

相关位置：

- `internal/controller/controller.go:112-131`：初始化同步
- `internal/controller/controller.go:624`：`SetSystemProxy`
- `internal/controller/controller.go:499`：`Stop`

问题：

- `syncInitialSystemProxy` 先快照设置并执行 `IsEnabled`，gsettings 后端可能耗时数秒。
- 随后直接写 `c.proxyActive`，再调用 `settings.Set`。
- 全程没有 `opMu`，也没有请求代次或状态校验。

竞态示例：

1. 初始化读到旧快照（`SystemProxyPreference=false`）。
2. 用户在此期间关闭系统代理，`SetSystemProxy(false)` 完成并写入 false。
3. 初始化同步随后根据旧快照把 `proxyActive=true`、`SystemProxyPreference=true` 写回。

结果：实际系统代理已关闭，但设置偏好被重新打开；下次启动内核会自动恢复系统代理。

建议：

- 将初始化同步纳入控制器生命周期串行化，或在写回前检查当前状态、设置值和请求代次。
- 增加「启动探测期间关闭代理」的并发测试。

### 4. `SetSystemProxy(false)` / `Shutdown` 仍会无条件把 `proxyActive` 设为 false

相关位置：

- `internal/controller/controller.go:651-661`：`SetSystemProxy(false)` 直接 `Disable`，随后无条件 `proxyActive=false`
- `internal/controller/controller.go:583-590`：`Shutdown` 调用辅助方法后又无条件设为 false
- `internal/controller/controller.go:823`：`disableSystemProxy` 已能回读实际状态

问题：`Disable` 失败时，UI 可能显示「系统代理已关闭」，实际代理仍在开启。虽然 `SetSystemProxy(false)` 会返回错误，但状态已经被改写，事件推送与真实状态不一致。

建议：这两处统一使用 `disableSystemProxy` 的返回值；失败时保留可观测错误并避免状态回退。

### 5. 日志轮转发生在获取锁之前，重复启动会轮转正在使用的日志

相关位置：

- `internal/app/app.go:53`：`setupLogging` 在 `acquireTUILock`（`:66`）之前
- `internal/daemon/daemon.go:60`：`setupLogging` 在 `acquireDaemonLock`（`:62`）之前
- `internal/daemon/daemon.go:185`：启动时轮转 `daemon.log`
- `internal/app/app.go:196`：父进程先打开 `DaemonLog` 作为子进程 stdout/stderr
- `internal/paths/paths.go:120`：`RotateLog` 直接 rename

隔离复现：

```text
已有 daemon 正在运行，daemon.log 被外部填充到 3 MiB；
再启动一个重复 daemon：
  daemon.log.1 = 3145728 字节（活动 daemon 继续写入的旧 inode）
  daemon.log   = 73 字节（新进程创建的空日志）
```

影响：

- 活动 daemon 的日志被改名到 `.1`，新 `daemon.log` 为空。
- 再次发生重复启动时，活动日志可能被再次覆盖或变成不可见。
- `ensureDaemon` 父进程持有的 stdout/stderr 句柄同样指向旧 inode，而子进程 `log` 输出到新文件，日志被拆分。

建议：

- 先获取 TUI/daemon 锁，再轮转并打开日志。
- 处理 `ensureDaemon` 父进程日志句柄与子进程轮转的交互。
- 增加「重复启动不轮转活动日志」的测试。

### 6. `CustomName` 没有迁移旧配置，用户已有重命名会被服务器标题覆盖

相关位置：

- `internal/config/profiles.go:82`：新增 `CustomName`
- `internal/config/profiles.go:143-158`：加载旧索引时未补迁移
- `internal/config/profiles.go:473-476`：仅在 `!CustomName` 时用 `Profile-Title` 自动改名

问题：升级前用户已经通过 `Rename` 改过的远程订阅，旧索引中没有 `custom_name` 字段，加载后为 false；下一次自动/手动更新订阅时，服务器返回的 `Profile-Title` 会覆盖用户名称。

新增测试只覆盖了「修复后执行 Rename」的新配置，没有覆盖旧格式 `profiles.json` 的迁移。

建议：

- 加载旧索引时做一次迁移（例如旧数据一律视为自定义名称，或记录「上次自动生成的标题」并与当前名称比较）。
- 增加旧格式索引的迁移测试。

---

## 四、中优先级问题

### 7. 日志轮转只发生在启动时，并非持续有界

- `RotateLog` 只在 `setupLogging` 和托盘首次打开日志时调用。
- daemon/TUI 长时间运行期间日志仍可无限增长。
- `trayManager` 重启后 `t.logf` 保持打开，不会再次检查大小。
- `internal/daemon/tray.go:146-148` 的重启路径如果 `startLocked` 本身失败（例如二进制被删除），只写日志，不增加失败计数、不触发 `onGiveUp`，`ShowTray` 仍为 true。

建议：按写入大小周期性轮转；托盘重启失败也纳入失败计数/通知。

### 8. ProfileStore 回滚在「更新前文件缺失」时不完整

相关位置：

- `internal/config/profiles.go:463-483`
- `internal/config/profiles.go:501-513`

`Update`/`SaveContent` 在 `saveLocked` 失败时只会在 `prevReadErr == nil` 时恢复旧文件。如果更新前文件缺失、更新后索引写入失败，新 YAML 会保留下来成为孤儿文件。

建议：更新前文件不存在时，失败后删除新文件，或提前将其视为错误而不是继续写入。

### 9. 损坏恢复只覆盖 JSON 语法错误

相关位置：

- `internal/config/settings.go:116`
- `internal/config/profiles.go:166-175`

`LoadSettings` 在 `Validate()` 失败时仍直接返回错误。例如旧版本或手动编辑产生 `mixed_port: 80`、端口相同等语义无效值，仍然会阻止 daemon/TUI 启动。

`LoadProfiles` 对损坏索引会重建 sample，但旧 YAML 文件会留在目录中成为孤儿；备份索引保留了，但用户需要手动恢复。

建议：

- `Validate` 失败也进入备份/默认值恢复流程，并输出明确提示。
- 在损坏索引恢复时提示旧 YAML 文件仍存在，或将其移动到隔离目录。

### 10. env 代理恢复失败被忽略，备份会被提前删除

相关位置：

- `internal/system/proxy.go:428-473`：`disableEnv`
- `internal/system/proxy.go:476-500`：`publishEnvChanges`

问题：

- `publishEnvChanges` 内的 `dbus-update-activation-environment` / `systemctl` 错误被 `runQuiet` 忽略。
- 无论是否真正恢复成功，`disableEnv` 都会删除 `system-proxy-env.json`。
- 最终仍返回「已恢复原有代理环境变量」。

结果：D-Bus/systemd 暂时不可用时，用户看到成功提示，但环境变量可能仍是 Kitten Meta 的值，且备份已丢失，无法重试。

另外，有备份时会直接恢复旧值，不检查用户是否在启用期间手动改过环境变量，可能覆盖用户的新设置。

建议：

- 让 `publishEnvChanges` 返回错误，成功后再删除备份；失败时保留备份并返回可重试错误。
- 明确恢复语义，或在恢复前比较当前值。

### 11. `SystemProxy` 的异步探测仍可能首次同步阻塞，测试会触碰宿主 gsettings

相关位置：

- `internal/system/proxy.go:66-80`：`NewSystemProxy` 启动 goroutine，但 `Backend()`/`BackendLabel()` 仍调用 `ensureBackend()`
- `internal/controller/controller_test.go:170`、`internal/controller/settings_event_test.go:37` 使用 `system.NewSystemProxy`

如果调用方先于探测 goroutine 进入 `sync.Once`，探测会在调用方同步执行，最长 1.5 秒（gsettings 操作还可能更久）。daemon socket 已先创建，但首个 `Snapshot`/tray 状态仍可能被阻塞。

同时，controller 测试中的 `NewSystemProxy` 会启动真实 `gsettings`/D-Bus 探测，与「纯隔离测试」的目标不完全一致。

建议：提供可注入/禁用的探测构造方式，测试中不要触发宿主命令。

### 12. 锁错误被统一映射为「已有实例」

相关位置：

- `internal/daemon/daemon.go:167-169`
- `internal/ipc/server.go:62-70`

任何 `flock` 错误（包括 ENOLCK、EBADF、文件系统不支持）都会返回 `errDaemonLocked` 或「已有 Kitten Meta 实例在运行」。在异常文件系统上，daemon 会静默退出，`ensureDaemon` 等 8 秒后报未就绪。

建议：只把 `EWOULDBLOCK`/`EAGAIN` 映射为「已锁定」，其他错误保留原始信息。

### 13. `ensurePrivateDir` 的所有者检查影响 root/共享 runtime

相关位置：

- `internal/paths/paths.go:101-116`

要求运行时目录必须属于当前 UID。若用户通过 `sudo` 运行 daemon（错误提示中也允许 root 运行），同时 `XDG_RUNTIME_DIR`/`KITTEN_META_RUNTIME` 指向用户目录，daemon 会因所有者不匹配直接失败。安全上合理，但属于新增行为，需要文档说明或提供明确的 root 路径。

另外只检查最终目录、不检查父目录；父目录可被替换时仍有 TOCTOU 风险。

### 14. 运行时配置净化仍有少量字段未覆盖

`internal/config/runtime.go:21-40` 已删除大部分监听/UI/认证字段，但仍保留 `external-controller-cors`、`external-controller-routing-mark` 等控制器字段。CORS 有 API secret 保护，风险较低，但建议按白名单统一处理控制器字段，避免未来 mihomo 新增字段绕过。

---

## 五、文档与测试问题

### 文档

- `README.md:148` 仍声称订阅操作按钮包含 `自动更新` / `导出`，但 `internal/tui/page_profiles.go:236-260` 的按钮只有更新、编辑、重命名、上移、下移、删除；`自动更新`/`导出` 是键盘 `a`/`x`。修复报告称已与代码对齐，实际没有完全对齐。
- README 的 runtime 目录列表没有新增 `daemon.lock`。
- 修复报告存在过度声明：
  - 第 7 项「关闭系统代理失败」未覆盖 `SetSystemProxy(false)`。
  - 第 8 项异步探测仍可能被首次 `Backend()` 同步执行。
  - 第 14 项「全部写操作失败回滚」有更新前文件缺失的例外。
  - 日志轮转是启动时轮转，并非持续有界。

### 测试缺口

- 未覆盖「同一 runtime、不同 `--socket`」的 daemon 锁回归（已用隔离 daemon 复现）。
- 未覆盖快速切页往返导致 `LastPage` 回写旧页面的场景。
- 未覆盖 `syncInitialSystemProxy` 与 `SetSystemProxy`/`Stop` 的并发。
- 未覆盖 `SetSystemProxy(false)` 失败后的真实状态回读。
- 未覆盖重复启动时日志轮转顺序与父进程日志句柄。
- 未覆盖旧格式 `profiles.json` 的 `CustomName` 迁移。
- `app` 覆盖率仍为 0.7%，`controller` 15.0%，`core` 13.9%。

---

## 六、建议修复顺序

1. 修复 daemon 锁的 socket 作用域，补「不同 socket 并发启动」测试（高优先级回归）。
2. 修复切页防抖的旧 tick 回写、`syncInitialSystemProxy` 串行化/代次校验、`SetSystemProxy(false)` 状态回读。
3. 调整日志轮转顺序（先锁后轮转），并让 TUI/daemon 运行期间也保持有界。
4. 为 `CustomName` 增加旧索引迁移。
5. 完成 env 备份恢复的错误传播与测试隔离。
6. 处理 ProfileStore 文件缺失回滚、配置语义无效恢复、锁错误分类等边界问题。
7. 修正文档与修复报告中的过度声明，补齐对应测试。

---

整体评价：本次修复显著改善了并发安全、配置净化和进程回收，主要架构方向正确；但 daemon 锁作用域、切页持久化、系统代理初始化竞态和日志轮转顺序是本轮必须优先回归的四个点。
