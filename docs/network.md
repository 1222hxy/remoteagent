# 网络通道与配置

`ractl` 将多条线路绑定到同一个目标机公钥指纹。每次建立新连接时，主控校验目标机指纹，执行端核验主控身份和本机授权。直连和中转传递相同的应用层 TLS 1.3 连接。中转可以看到连接时间、流量和自身入口凭据，命令和终端输出在两端解码。

## 先判断两端如何互通

| 通道名 | 主控连接到哪里 | 需要准备的条件 |
| --- | --- | --- |
| `lan` | 目标机的 `IP:端口` | 两端在互通的内网或受管私网。默认地址只允许同机使用。 |
| `ssh` | 主控本机已授权的 SSH 转发端点 | 使用已有 SSH 基础设施核验 SSH 主机身份，管理员负责建立和维护转发。地址必须是回环 IP 加端口。 |
| `workers` | 受信任的 HTTPS 域名，客户端使用 WebSocket | 独立部署 TypeScript Worker，提供能访问指定目标机桥接端口的固定 HTTPS 源站。 |
| `webapi` | 自托管的 `ra-relay` 入口 | 允许 HTTPS POST 和长轮询。上游是固定的目标机桥接接口。无需浏览器或 WebSocket。 |

**两台设备都在 NAT 后面**时，先确认是否有双方可用的受管私网或管理员提供的转发入口。`ra-host` 由用户前台启动，不会自行向公网中转机建立反向链路。仅有一台公网服务器或一个空的 Worker，仍需要把固定上游接到目标机。若没有这段网络，工具会报告不可达。每个中转入口绑定一个固定目标，不能通过客户端参数选择任意上游。

## 直连与发现

在目标机把监听地址指定为本机的实际私网 IP。按需添加 `--advertise` 公布服务。下列地址是示例。

```text
ra-host serve --listen 192.168.1.25:8942 --advertise
```

在主控端发现并配对。完整配对码由目标机上的 `ra-host pair-code` 生成。

```text
ractl device discover
ractl device pair build-box --via lan --address 192.168.1.25:8942
ractl device info build-box --json
```

启用自动发现时，主控管理进程启动后浏览约两秒的 `_remoteagent._tcp.local.` 服务。`device list` 中的 `discovering` 表示本轮尚未完成。公告包含匿名实例名、协议版本、完整指纹和私网地址。只把结果作为候选，须独立核对身份。默认不公布目标机，也不会扫描地址段。多网卡机器指定具体监听 IP 可以限制公告范围。组播隔离时按地址添加。

## 选路、切换与锁定

默认优先级为 `lan → ssh → workers → webapi`。只对已登记的线路并行验证设备身份和授权，默认每轮最多等 3 秒。高优先级线路已确认时可提前结束。`route status` 会验证当前策略允许的全部线路，并返回可达性、延迟、失败原因和活动线路。网关在线无法替代目标机验证。

```text
ractl route set build-box --via ssh --address 127.0.0.1:10842
ractl route status build-box --json
ractl route lock build-box ssh
ractl route auto build-box
ractl route remove build-box ssh
```

`route set` 只替换同种线路，保留原设备身份。`lock` 期间只使用指定线路，断线不自动换线。删除前先解除对该线路的锁定，至少保留一条可用配置。地址变化后可再次 `route set`，不用重新授权。

自动模式优先复用已选连接，故障时尝试其他验证成功的线路。后台只检查连通性及当前主控是否仍有运行任务。离线时逐步延长探测间隔，最长两分钟。用户手动请求可立即触发重新选路。

## 可选的中转入口

入口与上游分别使用独立、随机的 Bearer 令牌。每个令牌至少 32 个字符，建议使用 32 字节随机数的十六进制表示。只设置原值。用现有的私密配置方式向进程提供环境变量，避免出现在命令行、提交、日志和截图里。中转令牌和目标机配对授权都要有效。

| 进程 | 需要的配置 |
| --- | --- |
| 目标端 `ra-host` | 仅开启桥接时需要 `RA_ORIGIN_TOKEN`。它用于校验上游访问，启动桥接后从子进程环境移除。 |
| `ra-relay` | `RA_RELAY_TOKEN` 用于主控访问，`RA_ORIGIN_TOKEN` 对应目标端的上游令牌。两者必须不同。 |
| Worker | `ACCESS_TOKEN` 用于主控访问，`ORIGIN_TOKEN` 对应上游令牌，`ORIGIN_URL` 固定为管理员指定的 HTTPS 源站。 |
| 主控管理进程 | 每条中转线路用 `--token-env` 指定其入口令牌的变量名，例如 `RA_BOX_API` 和 `RA_BOX_WS`。只保存变量名。 |

主控进程从启动环境获取令牌。若已运行，先用 `ractl manager stop` 停止它，在提供了新变量的终端中执行下一次 `ractl` 命令。主控无需持有上游令牌。

### 自托管 Web API

下面是同机验证的三段命令。先在每个进程的环境中分别提供上表的令牌。主控侧 `RA_BOX_API` 与中转侧 `RA_RELAY_TOKEN` 的值相同。`ra-host` 和 `ra-relay` 各留一个前台窗口。

```text
ra-host serve --listen 127.0.0.1:8942 --bridge-listen 127.0.0.1:8943
```

```text
ra-relay serve --listen 127.0.0.1:9845 --origin http://127.0.0.1:8943
```

```text
ractl route set build-box --via webapi --address http://127.0.0.1:9845 --token-env RA_BOX_API
ractl route lock build-box webapi
ractl device info build-box --json
ractl route auto build-box
```

上例假设 `build-box` 已配对。初次只能经中转访问时，使用 `ractl device pair build-box --via webapi --address <入口> --token-env RA_BOX_API`。配对码照常从标准输入提供。

- `--bridge-listen` 只允许回环 IP。它是中转上游，使用独立端口，与 `--listen` 的直连协议不同。
- `ra-relay` 仅允许回环测试省略入口证书，其他监听地址需同时指定 `--cert` 和 `--key`。跨机上游使用受信任的固定 HTTPS 源站。不要在源站 URL 中携带路径、用户名、查询或片段。
- 入口只转发 `POST /v1/link`，不跟随重定向。上游每轮读取最多等 15 秒。代理需允许长轮询。连接中断时关闭受影响的数据流，若关闭通知丢失，空闲链路租约为 45 秒。

### Cloudflare Workers

按 [Worker 配置说明](../workers/README.md) 设置受管入口和固定 HTTPS 源站。目标端使用与 Web API 相同的回环桥接接口。主控使用 HTTPS 入口地址，协议适配器会自动连接 `wss` 和 `/v1/ws`。下面的域名为占位符。

```text
ractl route set build-box --via workers --address https://worker.example.com --token-env RA_BOX_WS
ractl route lock build-box workers
ractl device info build-box --json
ractl route auto build-box
```

Worker 和 Web API 共用目标侧桥接接口时，总共最多接入 32 条活动连接。中转不保管会话或任务结果。

## 弱网时的行为

- 启动任务或发送输入前，主控记录 `request_id`。写操作丢失回执时查原回执，无法确认就返回 `result_unknown`。不会离线排队执行新命令。
- `task run`、持续跟随和 `attach` 收到不可达错误时，对只读请求按原编号和字节偏移退避重试，每轮连续失败最多约 30 秒。授权拒绝不重试。若已失去输入回执，先查询原编号与目标端状态。
- `attach` 检测到断线会提示暂停输入，暂停期间按键会丢弃。恢复后先补齐输出，再核对最后确认的输入序号。如序号改变，需重新检查会话。
- 目标端默认每个任务保留最近 4 MiB 原始输出，超过后覆盖最早部分。收到 `gap=true` 时，`first_offset` 是目标端当前最早可读位置。详见 [CLI 恢复步骤](cli.md)。
- 目标端只在内存中保留进程、输出和回执。停止执行端或系统重启后，请重新核实实际状态，不能依赖旧编号恢复或保证操作只发生一次。

## 本地配置和容量

主控和执行端分别读取 [controller.json](../examples/controller.json) 与 [host.json](../examples/host.json)。默认目录如下。可用 `--config <路径>` 指定偏好文件，`--home <目录>` 单独指定某一角色的私有数据目录。

| 平台 | 主控 | 执行端 |
| --- | --- | --- |
| Windows | `%APPDATA%\remoteagent\controller` | `%APPDATA%\remoteagent\host` |
| Linux | `$XDG_CONFIG_HOME/remoteagent/controller` | `$XDG_CONFIG_HOME/remoteagent/host` |

Linux 未设置 `XDG_CONFIG_HOME` 时使用 `~/.config`。给两个角色分配不同目录，让程序创建私有目录。Linux 要求当前用户持有并设为 `0700`。Windows 要求私有 ACL，避免直接复用具有继承权限的项目目录。不要共享或提交身份密钥、授权、设备和历史文件。

```text
ractl --config examples/controller.json config --json
ra-host --config examples/host.json config --json
ractl manager status
ractl manager resident
ractl manager on-demand
ractl manager stop
```

`config` 用于离线校验。配置文件缺省字段继承默认值，未知字段报错。修改主控配置后停止并重新启动管理进程，修改执行端配置则需安排重启，先处理运行中的任务。

| 配置 | 默认值和作用 |
| --- | --- |
| `manager.mode`、`manager.idle_timeout` | `on_demand`，空闲 10 分钟后退出。收到正在执行一次性任务的确认时继续运行。`resident` 保持常驻。命令行切换只影响当前管理进程。 |
| `discovery.enabled` | `true`，允许启动时自动发现。关闭后仍可手动执行 `device discover`。 |
| `routing.mode`、`routing.priority`、`routing.probe_timeout` | 默认自动选路，优先级见上文。设备级锁定可覆盖全局策略。 |
| `sessions.max_jobs` | 最多同时运行 32 个一次性任务或持久会话。已结束的任务释放并发名额。 |
| `sessions.output_buffer_bytes` | 单个任务或会话默认 4194304 字节，允许 1 KiB 到 64 MiB。 |
| `sessions.detached_idle_timeout` | 通过 `session detach` 明确标记空闲后，默认 30 分钟无访问则回收。未输出内容不会自行触发超时。 |
| `sessions.finished_retention` | 已完成结果默认保留 30 分钟。保留最近最多 256 条，输出缓存、流标签及错误文本合计预算 64 MiB，最新一条可单独超额。容量不足时先淘汰旧结果。 |

主控的 `history.json` 保存最近 256 条操作的编号、设备、状态等元数据，以及最多 1024 个续读位置，不保存命令正文、输出或按键。目标端最多保留 16384 条请求回执，达到上限会返回 `busy`。运行中的任务会继续保留启动回执。
