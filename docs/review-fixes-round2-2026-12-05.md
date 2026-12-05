# Kitten Meta 第二轮修复复审报告

- 复审日期：2026-12-05
- 复审对象：提交 `a892930` 与 [fix-report-round2-2026-12-05.md](fix-report-round2-2026-12-05.md)
- 关联文档：[review-fixes-2026-12-05.md](review-fixes-2026-12-05.md)
- 复审范围：多 socket 实例、daemon/TUI 锁、日志轮转、系统代理状态同步、配置/订阅恢复、TUI 切页持久化、文档与测试
- 复审方式：阅读提交 diff + 全量测试/静态检查 + 并发与多实例边界分析
- 本次复审未修改任何项目文件，工作区保持干净

---

## 一、验证基线

| 检查 | 结果 |
| --- | --- |
| `go test -count=1 ./...` | 通过 |
| `go vet ./...` | 通过 |
| `go test -race -count=1 ./...` | 通过 |
| `go test -shuffle=on ./...` | 通过 |
| `gofmt -l .` | 输出为空 |
| `go mod tidy -diff` | 无差异 |

覆盖率与第二轮修复报告基本一致：

| 包 | 覆盖率 |
| --- | ---: |
| `internal/app` | 36.1% |
| `internal/daemon` | 41.0% |
| `internal/paths` | 66.0% |
| `internal/config` | 73.8% |
| `internal/controller` | 17.8% |
| `internal/system` | 39.9% |
| `internal/tui` | 55.1% |

## 二、已确认修复有效的部分

以下修复经代码与测试核对，确认有效：

- 切页防抖改为每次 `navigate` 递增 `pageSaveSeq`，`saveLastPageMsg` 同时校验当前页面；快速往返切页不会回写旧 `LastPage`。
- daemon 锁改为绑定 `<socket>.daemon.lock`，新增加 `Paths.WithSocket`；同 runtime 下不同 socket 的锁不再互相冲突。
- 锁错误通过 `paths.IsLockContention` 区分 `EWOULDBLOCK`/`EAGAIN` 与其他文件系统错误。
- TUI 与 daemon 均改为先获取锁、再打开 `RotatingWriter`；重复启动不会轮转活跃日志。
- `ensureDaemon` 改用 runtime 下的临时 boot 日志捕获早期 stderr，并在返回前清理。
- `syncInitialSystemProxy`、`SetSystemProxy(false)`、`Shutdown` 增加了 `proxyOpGen` 代次保护与真实状态回读。
- 旧 `profiles.json`（version < 2）会迁移 remote 订阅的 `CustomName`，并升级索引版本。
- `LoadSettings` 对 JSON 语法错误和 `Validate()` 语义错误都会备份并恢复默认值。
- `LoadProfiles` 对损坏索引会把孤儿 YAML 移入 `corrupt-orphans-<时间戳>/`。
- `ProfileStore.Update`/`SaveContent` 在更新前文件缺失且索引写入失败时删除新建 YAML。
- env 代理 `Disable` 失败会保留备份并支持重试；手动修改过的变量会被跳过。
- `SystemProxy.Backend()`/`BackendLabel()` 改为非阻塞读取；controller 测试改用 `NewEnvSystemProxy`。
- `BuildRuntime` 清理全部 `external-*` 字段后再写回受控的 `external-controller`。
- README 已移除不存在的订阅按钮文案，并补充 runtime 锁文件与 0700 权限说明。

---

## 三、高优先级问题

### 1. 多 socket 实例仍然共享全部数据、日志与内核路径

`internal/paths/paths.go:90` 的 `WithSocket` 只更新 `Socket` 与 `DaemonLock`：

```go
p.Socket = socket
p.DaemonLock = daemonLockForSocket(socket)
```

以下路径仍按 runtime/data/config 固定，不随 socket 变化：

- `Settings`、`ProfileIdx`、`Profiles`、`Data`（`internal/paths/paths.go:63-73`）
- `DaemonLog`、`TrayLog`、`RunConfig`、`CorePID`、`DaemonPID`（`internal/paths/paths.go:74-83`）
- `TUILock`（`internal/paths/paths.go:82`）

后果：

- 两个 daemon 共享同一份 `settings.json`、`profiles.json` 和订阅 YAML，可能互相覆盖或触发迁移/隔离冲突。
- 两个 daemon 可能同时启动 mihomo，竞争同一组混合/控制器端口与同一个 `runtime/config.yaml`。
- 系统代理、托盘、`daemon.pid`、`core.pid` 都不是实例级隔离的。
- `TUILock` 仍是 runtime 级，因此无法通过 `--socket` 同时打开第二个 TUI。
- `docs/development.md:63` 声称「支持同 runtime 多 socket 实例」，但实际只支持多 socket daemon，无法安全运行独立实例。

新增测试 `TestRunAllowsCustomSocketAlongsideDefaultLock` 只验证两个 socket 都能监听，没有启动 core/tray，也没有检查 settings/profiles/logs 是否隔离，不能证明生产多实例安全。

建议：

- 若要支持真正多实例，需要让 `Data`/`Config`/`Runtime`/日志/PID 全部按 socket 或实例 ID 分区；
- 或明确要求自定义 socket 必须同时设置独立的 `KITTEN_META_HOME`、`KITTEN_META_CONFIG`、`KITTEN_META_RUNTIME`，并修正文档；
- 测试应使用不同 data/config 目录，或断言两个实例不会互相写同一份 settings/profiles/log。

### 2. `RotatingWriter` 在多 daemon 共享日志时会互相破坏

每个 daemon 都拥有独立的 `RotatingWriter` 和私有 `size` 计数，但路径相同：

- `internal/daemon/daemon.go:195` 打开 `p.DaemonLog`
- `internal/daemon/tray.go:54` 打开 `p.TrayLog`

当两个 daemon 共享同一 runtime/data 时：

1. daemon A 的 writer 达到 2 MiB，把 `daemon.log` 改名为 `daemon.log.1`，并打开新的 `daemon.log`；
2. daemon B 仍持有旧 inode 的文件描述符，继续写入 `.1`；
3. daemon B 之后轮转时，会把新的 `daemon.log` 改名为 `.1`，覆盖 A 仍在写入的旧 inode；
4. A 的日志最终可能不可见或丢失。

`daemon.log`/`tray.log` 没有跨进程锁或实例隔离；这个问题正好出现在本轮新放开的「不同 socket、同 data」场景中。

建议：

- 多实例必须使用独立日志路径；
- 或在日志层引入跨进程锁；
- 至少增加两个 daemon 共享日志路径的回归测试，明确禁止该用法。

### 3. `applyEnv` 仍忽略会话环境同步失败

`internal/system/proxy.go:433` 的 `applyEnv`：

```go
_ = s.publishEnvChanges(values, nil)
return "系统代理已写入会话环境，新启动的应用生效", nil
```

如果 `dbus-update-activation-environment` 或 `systemctl --user set-environment` 失败，`publishEnvChanges` 会返回错误，但 `applyEnv` 忽略它并返回成功。后果：

- `environment.d` 文件写入成功，但当前 systemd/D-Bus 会话未更新；
- `SetSystemProxy(true)` 仍会设置 `SystemProxyPreference=true`、`proxyActive=true`；
- 用户看到「已开启」，但当前会话中新启动的应用可能没有代理。

同样，`internal/system/proxy.go:450` 的 `disableEnv` 在 systemd 不可用或工具缺失时，`runEnvTool` 可能跳过命令并返回 nil，但仍返回「已恢复原有代理环境变量」，实际没有执行恢复。

建议：

- `applyEnv` 传播 `publishEnvChanges` 的错误，或至少记录日志并在 UI 提示「配置文件已写入，但当前会话未同步」；
- `disableEnv` 区分「真正恢复」与「工具不可用跳过」，避免误导性成功消息。

### 4. `syncInitialSystemProxy` 持 `opMu` 跨越最长可达十几秒的探测

`internal/controller/controller.go:113-143` 在 `opMu` 内执行：

- `Backend()`（非阻塞）
- `IsEnabled()`（gsettings 后端最多 3 次 `gsettings get`，每次 5s）
- `settings.Set` 与事件发送

这修复了竞态，但也意味着 daemon 启动后的首批 `Start`/`Stop`/`SetSystemProxy` 可能被探测阻塞数秒；自动启动内核也会被推迟。

建议改为两阶段模式：

1. 在锁外执行探测；
2. 持 `opMu` 校验 `proxyOpGen`/状态后提交结果。

或进一步缩短 gsettings 探测超时。

### 5. `SetSystemProxy` 忽略 `settings.Set` 错误

`internal/controller/controller.go:655-689` 多处使用：

```go
_ = c.settings.Set(func(st *config.Settings) { ... })
```

当系统代理切换成功但设置写盘失败时：

- 实际系统代理状态与 `SystemProxyPreference` 可能不一致；
- 下次内核启动时可能错误地恢复或跳过系统代理；
- 函数仍返回 nil，UI 不会提示偏好未保存。

建议至少记录日志，或把设置写入失败合并进返回值。

### 6. `LoadProfiles` 的旧格式迁移会写入只读索引

`internal/config/profiles.go:143-185` 在 `Version < 2` 时无条件 `saveLocked()`。

如果 `profiles.json` 只读（只读备份、共享目录或权限异常），升级后 daemon 会直接启动失败，而旧版本还能只读加载。

建议：

- 迁移失败时仍返回内存中的 store，并记录「下次可写时再迁移」；
- 或把迁移写入视为非致命错误，保留旧版本。

### 7. `ensureDaemon` 的 boot 日志在子进程仍存活时就被删除

`internal/app/app.go:209-216` 创建 `daemon-boot-*.log`，并在 `ensureDaemon` 返回时删除；但子进程的 stdout/stderr 仍指向该已删除路径。

正常路径下 daemon 已 `setupLogging` 到 `daemon.log`，问题不大；但：

- 如果 `setupLogging` 失败，daemon 后续的 stderr/panic 会写入已 unlink 的文件，日志丢失；
- 如果 daemon 在 socket 建立后、日志初始化前出现异常，boot 日志已被删除，排障信息不可见。

建议：

- 成功启动后延迟到子进程完成日志初始化再清理；
- 或保留 boot 日志到 daemon 自己确认已重定向后再删除；
- 至少把「日志初始化失败」视为错误而不是静默继续。

### 8. `RotatingWriter` 轮转失败后 writer 会永久失效

`internal/paths/paths.go:186-207` 在轮转时：

- 关闭旧文件；
- rename；
- 打开新文件；若打开失败，返回错误并把 `w.file` 留为 nil；
- 后续 `Write` 一律返回 `os.ErrClosed`，没有重试机会。

对于长期运行的 daemon/tray，这会让日志在一次磁盘/权限抖动后永久消失。建议在后续 `Write` 中尝试重新打开，或保留 fallback writer/stderr。

---

## 四、中优先级问题

### 9. TUI 锁仍未按 socket 隔离

`Paths.WithSocket` 只改 `Socket`/`DaemonLock`，`TUILock` 仍是 `runtime/tui.lock`。因此：

- 默认 daemon + 自定义 socket daemon 可以共存；
- 但无法同时打开两个 TUI；
- `app.Run` 的 duplicate 分支会把页面命令发到自定义 socket，然后只唤醒已有窗口，用户可能误以为自定义实例已启动。

如果多 socket 的目标是 headless/API 实例，文档应明确；否则需要同步更新 `TUILock`。

### 10. 测试隔离仍有缺口

- `TestDuplicateTUIRunDoesNotRotateActiveLog` 调用 `Run` duplicate 分支，会执行真实的 `system.ActivateWindow()`，可能调用宿主 `wmctrl`/`xdotool`，违反测试隔离目标。
- `TestRunAllowsCustomSocketAlongsideDefaultLock` 在同一个 runtime/data 下启动两个 daemon，共享 `settings.json`/`profiles.json`/`daemon.log`；测试只验证 socket，不验证实例隔离。
- 缺少测试：
  - 两个 daemon 共享日志时的轮转行为；
  - `applyEnv` 的 `publishEnvChanges` 失败传播；
  - `LoadProfiles` 只读索引迁移失败；
  - `SetSystemProxy` 的 `settings.Set` 失败；
  - `RotatingWriter` 打开新文件失败后的恢复。

### 11. 恢复与迁移的边界细节

- `quarantineOrphanProfiles` 的目录名精确到秒；同一秒内重复损坏恢复可能覆盖同名隔离文件。
- `LoadProfiles` 对 legacy remote 统一设置 `CustomName=true`，会保留旧名称，但也意味着这些订阅的 `Profile-Title` 未来不会自动更新；这是安全取舍，建议在文档中说明。
- `LoadSettings` 对无效语义值会整体恢复默认设置，只写日志；用户会丢失端口、模式等设置而无 UI 提示，建议至少通过 toast/桌面通知告知。

---

## 五、文档与修复报告准确性

- `docs/development.md:63` 的「支持同 runtime 多 socket 实例」应改为「支持多 socket daemon；如需独立实例必须使用独立 data/config/runtime」，否则会误导用户。
- 第二轮修复报告声称「全部 6 项高优先级」「全部 8 项中优先级」已解决；实际情况：
  - 多 socket 仅锁定 socket，数据/日志/内核未隔离；
  - `applyEnv` 错误仍未传播；
  - `syncInitialSystemProxy` 以长探测换取了正确性，存在启动阻塞。
- README 的订阅按钮文案已修正，运行时数据路径也已补充锁文件；这部分已对齐。

---

## 六、建议优先顺序

1. 明确多实例语义：要么把所有数据/日志/PID/内核路径按实例隔离，要么要求 `KITTEN_META_HOME/CONFIG/RUNTIME` 独立，并修正文档和测试。
2. 修复 `RotatingWriter` 多进程共享日志的破坏（实例隔离或跨进程日志锁）。
3. 让 `applyEnv` 传播 `publishEnvChanges` 失败，并修正 `disableEnv` 的「未执行但报成功」。
4. 优化 `syncInitialSystemProxy` 的两阶段探测，避免长时间占用 `opMu`。
5. 处理 `settings.Set` 错误、只读索引迁移、boot 日志生命周期和 `RotatingWriter` 恢复。
6. 补上多实例/日志/错误传播的隔离测试，并清理 `TestDuplicateTUIRun` 的真实窗口激活副作用。

---

整体评价：第二轮修复显著提升了锁作用域、日志生命周期、系统代理状态一致性和配置恢复能力，方向正确；但「多 socket」目前只是锁层面的，数据/日志/内核/UI 仍未形成真正的实例隔离，是本轮最需要明确的边界。
