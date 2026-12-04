# FlClash 与 Kitten Meta 资源对比

测量时间：2026-12-04，Linux amd64，X11/Cinnamon，16 GB RAM。  
采样 30 秒、1 秒间隔；CPU 为**单核百分比**；内存取稳定值。

## 被测进程

### FlClash（当前正在运行）

| 角色 | PID | 用户 | RSS | PSS | CPU 平均 | 线程 |
| --- | ---: | --- | ---: | ---: | ---: | ---: |
| FlClash GUI | 1839 | cx | 246.8 MB | 171.9 MB | 0.07% | 84 |
| FlClashCore | 4587 | root | 86.3 MB | 不可读 | 0.10% | 22 |
| FlClashHelperService | 4542 | root | 3.5 MB | 不可读 | 0.00% | 18 |
| **合计** | | | **336.6 MB** | **≈261.7 MB（估算）** | **0.17%** | **124** |

`FlClashCore` 以 root 运行，`smaps_rollup` 不可读；合计 PSS 用 GUI 的 PSS 加上另外两个进程的 RSS 估算。

### Kitten Meta（同一台机器，mihomo 作为核心）

| 角色 | PID | RSS | PSS | CPU 平均 | 线程 |
| --- | ---: | ---: | ---: | ---: | ---: |
| TUI | 548681 | 17.8 MB | 17.8 MB | 1.26% | 17 |
| daemon | 548687 | 16.2 MB | 16.2 MB | 0.10% | 14 |
| tray | 548708 | 13.9 MB | 13.8 MB | 0.07% | 14 |
| mihomo | 548756 | 49.2 MB | 49.2 MB | 0.07% | 16 |
| **合计（TUI 打开）** | | **97.1 MB** | **97.1 MB** | **1.50%** | **61** |
| **合计（TUI 关闭）** | | **79.0 MB** | **79.0 MB** | **0.17%** | **44** |

## 节省估算

| 口径 | FlClash | Kitten Meta | 节省 |
| --- | ---: | ---: | ---: |
| 整包 RSS，TUI 打开 | 336.6 MB | 97.1 MB | **239.5 MB（71.2%）** |
| 整包 RSS，TUI 关闭 | 336.6 MB | 79.0 MB | **257.6 MB（76.5%）** |
| 仅前端，TUI 打开 | 250.3 MB | 47.9 MB | **202.4 MB（80.9%）** |
| 仅前端，TUI 关闭 | 250.3 MB | 29.8 MB | **220.5 MB（88.1%）** |
| 整包 PSS（估算） | ≈261.7 MB | 97.1 MB | **≈164.6 MB（62.9%）** |
| 磁盘 | 156 MB | 79 MB（19 MB 程序 + 60 MB mihomo） | **77 MB（49.4%）** |
| 线程数 | 124 | 61（TUI 打开）/ 44（关闭） | **63 / 80** |
| CPU，TUI 打开 | 0.17% | 1.50% | **+1.33 个百分点** |
| CPU，TUI 关闭 | 0.17% | 0.17% | **基本持平** |

## 结论

- **内存是主要收益**：按 RSS 约省 **240 MB（71%）**；按更公平的 PSS 估算约省 **165 MB（63%）**。保守可认为 **160–240 MB**。
- **如果不需要一直开着 TUI**，后台只保留 daemon + tray + mihomo，约 **79 MB**，比 FlClash 少 **约 258 MB（77%）**，CPU 与 FlClash 持平。
- **CPU 不是收益项**：TUI 打开时约 1.5% 单核（主要来自 1 Hz 全屏重绘），FlClash 约 0.17%；关闭 TUI 后两者都约 0.17%。在 16 核机器上，1.5% 单核约等于整机 0.09%。
- **磁盘**：FlClash 安装 156 MB；Kitten Meta 程序 19 MB + mihomo 60 MB，约 79 MB。
- **线程数**：124 → 61（TUI 打开），约减半。
- FlClashCore 86.3 MB 与 mihomo 49.2 MB 的差异来自不同构建/配置/Geo 数据，不应直接当作所有环境的固定差值；主要节省来自 GUI 前端（246.8 MB → 47.9 MB）。

## 复测

Kitten Meta 侧：

```bash
./scripts/resource-test.py --seconds 30
```

FlClash 侧按进程名采样 `/proc/<pid>/status`、`stat`、`smaps_rollup` 即可；核心以 root 运行时 PSS 可能不可读。
