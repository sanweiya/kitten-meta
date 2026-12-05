# Kitten Meta 第三轮修复复审报告

- 复审日期：2026-12-05
- 复审对象：工作区相对提交 `a892930` 的未提交改动，以及 [fix-report-round3-2026-12-05.md](fix-report-round3-2026-12-05.md)
- 复审范围：daemon 锁与多实例边界、TUI 锁/日志隔离、系统代理会话环境同步、启动恢复通知、`RotatingWriter`、配置/订阅恢复、测试隔离、文档表述
- 复审方式：逐文件阅读 diff + 全量测试/静态检查 + 临时隔离测试与进程复现
- 本次复审未修改产品代码；复现用临时测试文件、daemon 进程与 `/tmp` 产物均已清理

---

## 一、验证基线

工作区当前有 16 个修改文件，第三轮修复尚未提交 git；以下检查全部通过，且覆盖率与修复报告一致。

| 检查 | 结果 |
| --- | --- |
| `go test -count=1 ./...` | 通过 |
| `go vet ./...` | 通过 |
| `go test -race -count=1 ./...` | 通过 |
| `go test -shuffle=on -count=1 ./...` | 通过 |
| `gofmt -l .` | 输出为空 |
| `go mod tidy -diff` | 无差异 |
| `CGO_ENABLED=0 go build ./...` | 通过 |

| 包 | 覆盖率 |
| --- | ---: |
| `internal/app` | 35.6% |
| `internal/config` | 74.5% |
| `internal/controller` | 18.9% |
| `internal/daemon` | 42.2% |
| `internal/paths` | 71.1% |
| `internal/system` | 44.9% |
| `internal/tui` | 55.1% |

---

## 二、已确认有效的修复

以下改动经代码、测试与隔离复现核对，确认有效：

- daemon 锁改为运行目录级 `runtime/daemon.lock`，锁文件写入 `pid` 与 `socket`；同 socket 竞争静默幂等退出，同 runtime 不同 socket 返回包含 `KITTEN_META_HOME/CONFIG/RUNTIME` 指引的错误（`internal/daemon/daemon.go:175-213`）。
- TUI 锁与日志按 socket 隔离：默认 socket 保持 `runtime/tui.lock` 与 `logs/tui.log`，自定义 socket 使用 `<socket>.tui.lock` 与 `logs/tui-<hash>.log`（`internal/paths/paths.go:94-125`）。
- `RotatingWriter` 使用 `closed` 区分关闭状态与轮转失败后的空句柄；后续 `Write` 会重开文件并通过 `Stat()` 重新校正尺寸（`internal/paths/paths.go:212-256`）。
- 旧 `profiles.json`（`Version < 2`）迁移写盘失败降级为日志警告，内存中的 `CustomName=true` 仍保留，不再阻止启动（`internal/config/profiles.go:203-207`）。
- `uniqueCorruptPath` 避免同秒损坏备份/隔离目录互相覆盖；`SettingsStore`/`ProfileStore` 提供 `TakeRecoveryNotice()`（`internal/config/settings.go:134-171`、`internal/config/profiles.go:146-162`）。
- `syncInitialSystemProxy` 将耗时探测移出 `opMu`，提交前复核 `shuttingDown`、`proxyOpGen` 与 `MixedPort`（`internal/controller/controller.go:114-155`）。
- `SetSystemProxy` 显式处理 `settings.Set` 失败，返回“系统代理已开启/关闭，但保存设置失败”，并广播状态（`internal/controller/controller.go:668-735`）。
- daemon 的 `setupLogging` 失败改为返回错误，在开放 socket 前以明确错误退出（`internal/daemon/daemon.go:77-85`、`223-235`）。
- `--desktop` 拉起终端时透传 `--socket`（`internal/app/app.go:150-152`）。
- app 重复启动测试隔离了 `PATH`，避免调用宿主 `wmctrl`/`xdotool`。
- README 与 `docs/development.md` 已说明同一 runtime 只允许一个 daemon，以及独立实例需要独立目录。

---

## 三、高优先级问题

### 1. `applyEnv` 部分同步失败后的回滚会丢失清理依据，`Disable` 报告“已关闭”但会话仍指向 Kitten Meta 代理

相关位置：

- `internal/system/proxy.go:435-461`：`applyEnv`
- `internal/system/proxy.go:538-574`：`publishEnvChanges`
- `internal/system/proxy.go:576-604`：`runEnvTool`

`publishEnvChanges` 先执行 `dbus-update-activation-environment`，再执行 `systemctl --user set-environment`，即使第一个失败也会继续执行第二个，并只返回第一个错误。`applyEnv` 收到错误后：

```go
_ = os.Remove(s.envFile())
if !hadBackup {
    _ = os.Remove(s.envBackupPath())
}
return "", err
```

问题在于：`environment.d` 文件和备份被删除，但已经成功执行的那个会话同步工具无法回滚。结果是：

- 如果 `systemctl` 成功、`dbus` 失败，systemd 用户环境已写入 Kitten Meta 代理变量；
- 如果 `dbus` 成功、`systemctl` 失败，D-Bus activation 环境已写入；
- 随后 `Disable` 找不到 `environment.d`/备份，只清理 `fileWritten`（此时已为空），直接返回“系统代理已关闭”；
- 当前会话中新启动的应用仍会使用代理，而 UI 显示已关闭。

隔离复现结果（临时测试，已删除）：

```text
after failed Apply: backup exists=false envFile exists=false systemd http_proxy="http://127.0.0.1:7900"
Disable after failed Apply: msg="系统代理已关闭" err=<nil>
systemd http_proxy="http://127.0.0.1:7900"
all=map[ALL_PROXY:socks5://127.0.0.1:7900 ... HTTP_PROXY:http://127.0.0.1:7900 ...]
```

影响：这是本轮修复新引入的状态一致性问题。原实现会保留 `environment.d`，至少新会话可用；现在文件与备份都被删除，泄漏的会话变量无法再被 `Disable` 识别和清理。

建议：

- 仅在所有会话同步工具都成功、或确认失败工具未产生任何副作用后，才删除 `environment.d` 与备份；
- 部分失败时，利用 `envBackup` 对已成功的工具执行反向操作（恢复原值/取消变量），并保留备份直到清理成功；
- 不要无条件删除已经存在的 `environment.d`，应先保存旧内容并在失败时恢复；
- 至少让 `Disable` 在无法确认清理时返回错误，而不是“系统代理已关闭”。

### 2. 失败的重试 `Apply` 会提前改写 `envBackup.Written`，`Disable` 会把旧代理值误判为用户手动修改

相关位置：

- `internal/system/proxy.go:393-402`：`backupEnv` 对已有备份直接更新 `b.Written`
- `internal/system/proxy.go:472-481`：`disableEnv` 的手动修改保护

`backupEnv` 在 `publishEnvChanges` 之前就把 `Written` 改为本次新值：

```go
if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &b) == nil && b.Present != nil {
    b.Written = written
    ...
}
```

复现序列：

1. 首次 `Apply(7900)` 成功，`Written=7900`，systemd 环境为 7900；
2. 端口改为 7901，再次 `Apply(7901)`；
3. `backupEnv` 把 `Written` 改为 7901，但 `systemctl set-environment` 失败；
4. `applyEnv` 删除 `environment.d`，保留旧备份；
5. `Disable` 读取备份，`Written=7901`，systemd 当前值为 7900，命中了“用户手动修改”保护而 `continue`；
6. 备份随后被删除，systemd 环境仍保留 7900 的代理变量，原值 `http://original:1` 没有被恢复，`Disable` 返回成功。

复现输出：

```text
Disable after failed re-apply: msg="系统代理已关闭" err=<nil>
systemd http_proxy="http://127.0.0.1:7900" original_expected="http://original:1"
```

影响：失败的重试会永久污染备份基线；用户看到系统代理已关闭，实际 systemd/D-Bus 会话仍使用旧端口，且原值丢失。这个问题不要求用户手动修改环境变量，只需要一次端口变更和一次瞬时同步失败。

类似地，如果 `backupEnv` 成功但随后写 `environment.d` 失败（`internal/system/proxy.go:447-449`），`Written` 同样已经被改写，也会出现相同的保护误判。

建议：

- 把备份的 `Written` 更新推迟到 `environment.d` 写入和会话同步都成功之后；
- 失败时恢复备份中旧的 `Written`，而不是只根据 `hadBackup` 决定是否删除备份；
- 如果无法回滚，保留备份并让 `Disable` 能识别“本次写入未完成”，不要把它当作手动修改。

### 3. runtime 级 daemon 锁仍无法阻止跨 runtime 共享 data/config

相关位置：

- `internal/paths/paths.go:94-99`：`WithSocket` 不再修改 `DaemonLock`
- `internal/paths/paths.go:76-89`：`DaemonLock` 固定为 `runtime/daemon.lock`
- `internal/daemon/daemon.go:175-213`：锁只检查 runtime 路径

修复报告第 2 项称“通过运行目录级 `daemon.lock` 禁止同 data/runtime 下运行多个 daemon”，但实际锁的作用域只有 runtime：只要两个 daemon 的 `KITTEN_META_RUNTIME` 不同，即使 `KITTEN_META_HOME`/`KITTEN_META_CONFIG` 完全相同，两边都能拿到锁并启动。

隔离复现（两个 daemon 均使用同一 `home`/`cfg`，仅 runtime 不同）：

```text
rt-a socket=yes
rt-b socket=yes
daemon.log:
1 ... daemon 启动，socket=.../rt-a/control.sock
2 ... daemon 启动，socket=.../rt-b/control.sock
```

两个进程都向同一个 `home/logs/daemon.log` 写入启动日志。继续运行会再次出现第二轮复审指出的问题：

- 两个 `RotatingWriter` 独立计数、共享同一路径，轮转时互相覆盖/丢日志；
- 两个 daemon 同时读写 `settings.json`、`profiles.json` 与 `state/system-proxy-env.json`；
- 两个 core 可能争用默认端口，两个托盘争用桌面资源。

文档要求“并行多实例须同时设置独立的 `KITTEN_META_HOME`、`KITTEN_META_CONFIG` 与 `KITTEN_META_RUNTIME`”，但代码没有强制或校验这一点；用户只设置不同的 runtime 就能绕过新锁，恢复原来的共享写入风险。

建议：

- 让锁覆盖所有会被共享的可变根：至少在 `Data`/`Config`/`Runtime` 各取一把锁，或把锁放在 `Data`（或 `Config`）下，使共享任一目录的实例必然冲突；
- 或在锁文件中记录 `Data`/`Config` 路径，启动时扫描/校验是否被其他 runtime 的实例占用；
- 如果决定只支持“同 runtime 单实例”，修复报告与文档应明确写出“锁不校验跨 runtime 的 data/config 共享”，不要使用“禁止同 data/runtime”的表述。

### 4. 启动恢复通知同步执行，可能把 socket 就绪推迟到 `ensureDaemon` 超时

相关位置：

- `internal/daemon/daemon.go:105-109`：通知在 `ipc.NewServer` 之前同步执行
- `internal/system/notify.go:17-25`：`Notify` 同步 `Run()`，超时 4 秒
- `internal/app/app.go:238`：`ensureDaemon` 等待 8 秒

`daemon.Run` 在创建 IPC server 之前调用：

```go
for _, notice := range []string{settings.TakeRecoveryNotice(), profiles.TakeRecoveryNotice()} {
    if notice != "" {
        ctrl.AddWarning(notice)
        system.Notify("Kitten Meta 配置已恢复默认", notice)
    }
}
```

`system.Notify` 内部使用 4 秒 `CommandContext` 并同步等待 `notify-send`。当 settings 与 profiles 同时损坏时，最坏会阻塞 8 秒，恰好等于 `ensureDaemon` 的 8 秒启动期限。

实测（损坏 `settings.json` + `profiles.json`，`notify-send` 睡眠不返回）：

```text
socket_ready_ms=8019
```

影响：TUI 可能在 socket 建立前判定“后台服务在 8 秒内未就绪”，向用户报错并退出；但 daemon 随后仍会继续启动并监听 socket。用户重试后又能连上，形成“第一次失败、第二次成功”的困惑。启动通知不是关键路径，不应阻塞 socket 创建。

建议：

- 将恢复通知改为异步（`go system.Notify(...)`），或移动到 `ipc.NewServer` 成功之后；
- 或者把通知放到 `forwardEvents`/`stateLoop` 启动后，以非阻塞方式发送；
- 同时缩短 `Notify` 的超时，避免桌面通知服务异常时拖慢启动。

---

## 四、中优先级问题

### 5. `Apply`/`Disable` 的 `synced` 提示没有进入产品 UI

`applyEnv` 与 `disableEnv` 已经根据 `synced` 返回不同中文提示，例如“当前无可用会话同步工具，新会话生效”。但所有产品调用点都丢弃了返回的消息：

- `internal/controller/controller.go:507`：`if _, err := c.systemProxy.Apply(s.MixedPort); err != nil`
- `internal/controller/controller.go:681`：`_, err := c.systemProxy.Apply(s.MixedPort)`
- `internal/controller/controller.go:707`：`_, err := c.systemProxy.Disable()`
- `internal/controller/controller.go:898`：`if _, err := c.systemProxy.Disable(); err != nil`

只有测试直接调用 `SystemProxy.Apply/Disable` 并断言消息。因此当系统只写入 `environment.d`、当前会话未同步时，TUI/托盘仍会显示普通成功，修复报告第 3 项所称的“用户可见准确提示”并未实现。

建议：在 `SetSystemProxy`、`startLocked`、`disableSystemProxy` 中检查返回消息，对 `synced=false` 或部分同步的情况发 `warn` toast；或把消息通过 RPC 结果返回给 TUI。

### 6. `disableEnv` 在“仅 unset”或部分工具可用时仍可能报告成功并删除备份

`internal/system/proxy.go:488-502` 的有备份分支只在 `len(restore) > 0` 时检查 `synced`：

```go
if len(restore) > 0 {
    if !synced {
        return "系统代理已关闭（已移除环境配置文件；当前无可用会话同步工具）", nil
    }
    return "系统代理已关闭，已恢复原有代理环境变量", nil
}
return "系统代理已关闭", nil
```

如果原来所有代理变量都不存在（`Present=false`），只有 `unset` 列表，而同步工具不可用，则直接返回“系统代理已关闭”，随后删除备份。若这些变量是在启用时由可用的 systemd/D-Bus 写入的，当前会话仍保留变量，且备份已被删除，无法再重试清理。

另外，`publishEnvChanges` 的 `synced` 只表示“至少一个工具执行成功”；如果启用时 dbus 与 systemctl 都成功，禁用时只剩 systemctl 可用，`synced=true`，消息会声称“已恢复原有代理环境变量”，但 D-Bus activation 环境没有被清理。

建议：分别记录 systemctl 与 D-Bus 的同步结果；对未确认清理的通道保留备份并提示用户；不要在 `!synced` 时无条件删除备份。

### 7. “完全独立多实例”的边界被高估

即使三个 `KITTEN_META_*` 目录都独立，仍共享桌面级资源：

- env 代理写入 `$XDG_CONFIG_HOME/environment.d/90-kitten-meta-proxy.conf`（`internal/system/proxy.go:330-337`），不受 `KITTEN_META_CONFIG` 控制；
- gsettings 代理是桌面全局状态；
- autostart 写入 `$XDG_CONFIG_HOME/autostart/kitten-meta.desktop`（`internal/system/autostart.go:10-23`）；
- 默认 `MixedPort`/`APIPort` 相同，两个实例不修改端口就无法同时启动 core；
- 多个 TUI 窗口标题相同，`ActivateWindow` 无法定位到具体实例。

两个独立实例同时开启系统代理会互相覆盖/删除同一个 `environment.d` 文件，`state/system-proxy-env.json` 的备份语义也会交叉。README 的“完全独立”应改为“数据/日志/锁可独立；系统代理、autostart、默认端口等桌面级资源仍需用户自行协调，且同一时间只应有一个实例接管系统代理”。

### 8. `opMu` 仍跨越较长的外部命令，`onCoreExit` 还在锁内同步通知

`syncInitialSystemProxy` 的两阶段改造是正确的，但 `SetSystemProxy`、`startLocked`、`stopLocked`、`Shutdown` 仍在 `opMu` 内执行 `Apply`/`Disable`：

- `publishEnvChanges` 在设置场景串行执行 2 个命令，每个 5 秒超时（`internal/system/proxy.go:593`）；
- 在恢复+取消场景最多 4 个命令，最坏约 20 秒；
- `onCoreExit` 在 `opMu` 内调用 `system.Notify`（`internal/controller/controller.go:908-940`），后者同步等待最多 4 秒。

因此当 systemd/D-Bus 或通知服务异常时，`Start`/`Stop`/`SetSystemProxy`/`Shutdown` 可能被阻塞十几秒。建议缩短外部命令超时、把 `Notify` 移出锁外，或把代理应用/恢复改为异步状态机。

### 9. `SetOnClientsChanged` 注册与首个 TUI 连接之间存在窗口

`internal/daemon/daemon.go:124-129`：

```go
server, err := ipc.NewServer(p.Socket, d.handle)
...
d.server = server
server.SetOnClientsChanged(func() {
    ctrl.SetTUIConnected(server.HasRole("tui"))
})
```

`ipc.NewServer` 已经启动 acceptLoop；如果 TUI 在 `SetOnClientsChanged` 之前完成连接，回调不会为该客户端触发，`ctrl.tuiConnected` 会一直保持 false，直到 TUI 断开重连。后果：

- `pendingWarnings` 中的恢复提示不会投递给本次 TUI；
- `pollConnections`/`pollNode` 不会因该连接启动；
- 控制器仍以“无 TUI”模式运行，影响缓存释放与轮询策略。

虽然窗口很小，但新加的恢复告警队列正好依赖这条路径。建议在设置回调后立即执行一次 `ctrl.SetTUIConnected(server.HasRole("tui"))`，或让 `ipc.NewServer` 支持在 acceptLoop 前注册回调。

### 10. 锁占有者解析与混合版本兼容

`readLockOwnerSocket` 只读取锁文件第二行：

- 旧版本 `a892930` 的锁文件只写 PID，没有 socket 行；如果用户在新版本启动时仍运行着旧版本 daemon，锁文件路径也不同（旧版是 `<socket>.daemon.lock`），新版本看不到旧实例；
- 具体场景：旧版默认 daemon 正在运行，用户用新版本 `--socket` 启动另一个 socket，新版会拿到 `runtime/daemon.lock` 并启动，继续共享 data/config；
- 如果新版本 daemon 恰好在 flock 后、写入 socket 行前被暂停，另一个不同 socket 的实例在 100ms 重试后读到空 socket 行，会按“同 socket”静默退出，`ensureDaemon` 最终报 8 秒未就绪，而不是明确的冲突提示。

建议至少把“无法读取 owner socket”视为显式错误并提示可能的多实例冲突；对混合版本升级窗口，可在文档中要求先停止旧 daemon，或同时检查旧锁路径。

### 11. 其他边界

- `runDesktop` 在 `--socket` 指向其他实例时仍用本进程的 `p.Settings` 判断 `SilentStart`（`internal/app/app.go:126-145`）；若只传 socket 而不带实例环境，静默启动决策会使用错误实例的设置。
- 多实例 TUI 的窗口标题都是“Kitten Meta”，`system.ActivateWindow` 只能按标题匹配，`--show`/重复启动可能唤醒错误的窗口。
- `quarantineOrphanProfiles` 在部分 YAML 移动失败时仍返回隔离目录，恢复提示会声称“原配置 YAML 已隔离”；当备份重命名失败时，日志还会出现“可结合  手动恢复”的空路径。
- `applyEnv` 在 `environment.d` 写入失败时（`internal/system/proxy.go:447-449`）不会清理刚创建/更新的备份；虽然通常无害，但会留下与真实状态不一致的备份。
- `TestRotatingWriterRecoversAfterRotationOpenFailure` 在 root 下直接 `t.Skip`，且没有分别覆盖“重命名失败”和“打开新文件失败”两条路径；在 root 容器中该恢复逻辑实际未被测试。

---

## 五、测试与文档准确性

### 测试隔离仍有缺口

`TestRunRejectsDifferentSocketInSameRuntime` 与 `TestRunAllowsIsolatedMultiInstance` 都启动真实 daemon，但没有隔离 `HOME`/`XDG_CONFIG_HOME`。对 `TestRunAllowsIsolatedMultiInstance` 运行 strace，观察到：

```text
openat("/home/cx/.config/environment.d/90-kitten-meta-proxy.conf", O_RDONLY)  # 4 次
newfstatat("/home/cx/.config/autostart/kitten-meta.desktop", ...)             # 2 次
```

原因：

- `SystemProxy.envFile()` 使用 `XDG_CONFIG_HOME`/`$HOME/.config`（`internal/system/proxy.go:330-337`）；
- `daemon.stateLoop` 初始化时调用 `system.AutostartEnabled()`（`internal/daemon/daemon.go:285`）。

这违反了 AGENTS.md 的“禁止读写宿主真实 XDG 目录”，并且宿主 `environment.d` 中若恰好有 Kitten Meta 代理配置，会让测试中的 `SystemProxyPreference` 变为 true，甚至触发 700ms 后的 core 自动启动。`refreshCoreInfo` 还会在宿主 PATH/`/usr/bin` 中探测并执行 `mihomo -v`。建议在两个测试中设置：

```go
t.Setenv("HOME", filepath.Join(base, "home"))
t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg"))
t.Setenv("PATH", filepath.Join(base, "bin"))
```

并确保 `mihomo` 不在测试 PATH 中。

### 缺失的回归测试

- `applyEnv` 部分同步失败的会话环境残留与备份删除（本报告第 1 项，已用临时测试复现）；
- 失败重试导致 `envBackup.Written` 污染（第 2 项，已用临时测试复现）；
- 两个 daemon 使用不同 runtime、相同 data/config 时仍能启动并共享日志（第 3 项，已用真实进程复现）；
- 启动通知阻塞导致 socket 超过 8 秒（第 4 项，已用真实进程复现 8019ms）；
- `Apply`/`Disable` 返回的 `synced=false` 消息是否到达 UI（第 5 项）；
- `disableEnv` 仅 unset、部分工具可用、备份保留语义（第 6 项）；
- `SetOnClientsChanged` 注册窗口与 `pendingWarnings` 投递（第 9 项）。

### 现有测试的不足

- `TestRunAllowsIsolatedMultiInstance` 只断言 `settings`/`profiles`/`daemon.log` 文件存在，没有验证两个实例的内容没有互相写入；构造的 `paths.Paths` 也只用于断言，实际 `Run` 仍从环境变量重新 `Resolve`。
- `TestApplyEnvPropagatesPublishFailureAndRollsBackEnvFile` 断言“失败后备份被删除”，正好把第 1 项的危险行为固化为预期；应改为断言“会话环境可清理/备份保留”。
- `TestLoadProfilesSameSecondCorruptionDoesNotOverwriteQuarantine` 的两次恢复会额外移动第一次恢复生成的 sample YAML，断言仍成立，但没有区分“本次损坏文件”和“恢复生成的文件”。
- `TestSyncInitialSystemProxyDoesNotOverwriteConcurrentDisable` 与 `TestSetSystemProxyDisableFailurePreservesActiveState` 使用 gsettings 脚本，但 `gsettings` 的 `set` 失败分支和 `synced` 消息均未被覆盖。

### 文档与报告表述

- 修复报告第 2 项“禁止同 data/runtime 下运行多个 daemon”应改为“按 runtime 禁止；跨 runtime 共享 data/config 不受锁约束”。这条是报告里最明确的不准确表述。
- 修复报告第 3 项声称 `applyEnv`/`disableEnv` 给出了用户可见的准确提示；实际消息被 controller 全部丢弃（第 5 项）。
- 修复报告第 10 项声称测试已完全隔离；`TestRun*` 仍访问宿主 XDG 路径（strace 已证实）。
- README 的“完全独立的后台实例”应补充桌面全局资源限制（第 7 项）；`docs/development.md` 关于同一 runtime 单实例的表述基本准确，但没有说明跨 runtime 共享 data/config 的情况。
- 第 1、4、5、6、7、8、9 项的修复描述与代码基本一致，未发现新的夸大。

---

## 六、建议优先顺序

1. **修复 env 代理的事务语义**：`backupEnv` 延迟更新 `Written`；部分同步失败时反向清理或保留备份；不要删除仍可能被会话引用的 `environment.d` 与备份；`Disable` 在无法确认清理时返回错误。
2. **让 daemon 锁覆盖所有共享根**：Data/Config/Runtime 任一共享都应冲突，或显式校验并拒绝；同步修正修复报告和文档中的“同 data/runtime”表述。
3. **把启动通知移出关键路径**：`system.Notify` 异步化或放到 `ipc.NewServer` 之后；同时把 `onCoreExit` 的 `Notify` 移出 `opMu`。
4. **补齐代理消息链路**：`Apply`/`Disable` 的 `synced` 提示进入 toast/RPC；`disableEnv` 覆盖仅 unset 与部分工具可用的情况。
5. **测试隔离与回归**：为真实 daemon 测试设置 `HOME`/`XDG_CONFIG_HOME`/`PATH`；补充上述第 1–6 项的回归测试。
6. **边界修正**：`SetOnClientsChanged` 初始同步、锁占有者解析、`runDesktop` 目标实例设置、多实例窗口激活、恢复提示空路径等。

---

## 七、整体评价

第三轮修复方向正确：runtime 级锁、按 socket 隔离 TUI 锁/日志、`RotatingWriter` 自愈、非致命迁移、两阶段初始化探测和设置保存错误传播，都实质改善了前两轮指出的问题；全量测试、race、shuffle、vet、gofmt、tidy 与 `CGO_ENABLED=0` 构建全部通过。

但本轮仍有两个核心缺口：

1. **env 代理的“回滚”不是事务性的**：部分同步失败会删除唯一的清理依据，失败重试会污染备份基线，导致 UI 显示已关闭而当前会话仍使用 Kitten Meta 代理；这属于新引入的状态一致性回归。
2. **多实例安全边界仍是 runtime 级的**：不同 runtime 共享 data/config 时 daemon 锁不会阻止，`settings`/`profiles`/`daemon.log` 的共享写入与 `RotatingWriter` 跨进程轮转仍可复现；同时系统代理、autostart、默认端口等桌面级资源并未随目录隔离。

此外，启动通知的同步执行可能直接把 socket 就绪拖过 `ensureDaemon` 的 8 秒期限，而真实 daemon 测试仍会读取宿主 XDG 目录。建议在提交前优先处理第 1、2、4 项，并同步校准修复报告中“同 data/runtime”“用户可见提示”“测试完全隔离”的表述。
