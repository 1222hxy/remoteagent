# 按需管理已配对的设备

用 `remoteagent tools <模块> <设备> [操作] [参数...] [--confirm]` 调用。所有路径、进程号和包名都属于目标机。工具使用 `remoteagent host` 当前账户的权限，不请求提权，不定期采集或上报数据。

## 先查看可用操作

用 `remoteagent tools capabilities <设备>` 查询八个模块。要获取已配对设备 `build-box` 的 JSON 结果，运行 `remoteagent tools capabilities build-box --json`。该命令不接受操作名或其他位置参数。

每个模块的 `actions` 列出支持的操作名。`system` 和 `hardware` 的列表为空，调用时省略操作名。依赖外部程序的模块还会列出 `tools`，其中 `name` 是程序名，`used_by` 标明受影响的操作或字段。例如，缺少 `nvidia-smi` 只影响 `system` 的 `gpu` 字段。

查询只检查目标机上预设的本地文件路径，不运行这些程序、不采集指标，也不发起网络诊断。`status` 为 `present` 表示找到文件，`missing` 表示未找到，`unknown` 表示无法核实。实际操作还取决于账户权限、系统服务、硬件和驱动。

## 调用示例

以下示例假设已配对的 Linux 设备别名为 `build-box`。最后一行只预览清理范围。

```text
remoteagent tools system build-box
remoteagent tools disk build-box large /home 500
remoteagent tools process build-box list
remoteagent tools maintenance build-box services
remoteagent tools disk build-box clean
```

## 查询

| 模块 | 设备名之后的操作和参数 | 结果与限制 |
| --- | --- | --- |
| `system` | 无 | CPU 使用率、内存、系统盘空间、网络收发速率和 GPU。CPU 与网络取约 250 毫秒的样本。`uptime_seconds` 为开机秒数。`gpu` 为 `nvidia-smi` 提供的显卡对象数组，含 `utilization_percent`、`memory_used_mib`、`memory_total_mib`、`temperature_c`、`power_w`。 |
| `hardware` | 无 | 设备与 CPU 型号、逻辑 CPU 数、CPU 温度、电量、充电状态和电池健康度。健康度按满充容量除以设计容量计算。硬件或驱动未提供数据时返回 `null`，具体原因见 `errors` 下的同名字段。Windows 优先读取 LibreHardwareMonitor 或 OpenHardwareMonitor 的 WMI 数据。 |
| `disk` | `usage [绝对路径]`（默认） | 返回该路径所在文件系统的容量与占用。省略路径时取系统盘。 |
| `disk` | `list` | 查询本机挂载分区。容量单位为字节，`used_percent` 为百分比，`fstype` 为文件系统类型。不提供 inode 统计时省略对应字段。 |
| `disk` | `large <绝对目录> [最小MiB]` | 默认下限 100 MiB，按大小列出最多 20 个普通文件。遍历上限 10 万个条目，达到上限后标记 `partial`。`skipped` 是遇到读取错误的条目数。 |
| `process` | `list`（默认） | 最多列出 2048 个进程。包含可读取的 PID、名称、启动时间 `started_ms`、累计 CPU 秒数和常驻内存字节数。 |
| `software` | `list`（默认） | Windows 查询当前用户与机器级 32/64 位卸载注册表，不访问软件源，可能不包含仅通过商店安装的应用或便携软件。Debian/Ubuntu 使用 `dpkg-query` 并保留包状态。 |
| `network` | `interfaces`（默认）、`dns <主机>`、`ping <主机>` | 查看网卡、解析地址或用系统 ping 查看连通性、延迟与丢包。每次只接受一个主机名或 IP，ping 取首个解析地址发送 4 次请求。解析与探测合计限时 12 秒。ICMP 被阻断也会造成超时。 |
| `maintenance` | `services`（默认）、`startup`、`logs` | 查看服务、启动项或最近 40 条系统日志。Windows 使用 WMI 和 `wevtutil`，Linux 使用 systemd，启动项限已启用的服务。日志可能含敏感内容，请按需读取。 |

外部程序的标准输出最多保留 256 KiB，截断时附加 `[truncated]`。缺少必要的系统程序会返回 `unsupported`。设备权限、驱动、软件源及系统版本也会影响可用操作。

## 变更与确认

先省略 `--confirm` 发起请求。通过参数检查后，目标端返回 `confirmation_required`，列出主机名和影响范围。核对无误后在相同命令末尾加 `--confirm` 才会执行。预览不会锁定清理文件清单或包管理器的依赖方案。完整 Shell 的权限由操作系统控制，以下保护仅适用于这些预置操作。

| 模块 | 设备名之后的操作和参数 | 影响与保护 |
| --- | --- | --- |
| `disk` | `clean` | 只删除当前用户缓存目录下 `remoteagent/tmp` 顶层、最后修改超过 24 小时的 `ra-*.tmp` 普通文件。拒绝自定义清理路径，不递归删除。 |
| `process` | `kill <PID> <started_ms>` | 两个值必须来自同一条进程记录。核对启动时间后强制结束单个进程。拒绝执行端自身、其父进程及不同账户。Windows 拒绝关键进程和会话 0。Linux 需要 pidfd，拒绝 UID 小于 1000 或实际与有效 UID 不同的进程。 |
| `software` | `install <包ID>`、`uninstall <包ID>`、`update <包ID>` | 一次指定一个包，依赖包也可能发生变化。Windows 要求 WinGet 支持用户范围和非交互操作，按精确 ID 匹配。Debian/Ubuntu 用 `apt-cache` 核名，再用 `apt-get` 操作本机已有的软件源，不自动刷新索引。 |
| `power` | `shutdown`、`reboot`、`hibernate` | 向整台设备请求立即关机、重启或休眠，影响所有用户。依赖 Windows `shutdown.exe` 或 Linux `systemctl` 以及系统自身的权限和休眠支持。先保存工作。 |

连接可能在电源操作回执前中断。未收到回执时先核实目标机状态，避免重复执行。
