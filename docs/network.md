# 直连优先与双端主动中转

## 登录一次，自动选择路径

内置云端使用 [通用登录码](cli.md#内置云端登录与自动连接)。两端分别登录，首次连接还需在目标机确认。云端按一个私人空间管理设备，只有该空间的 Access 授权用户才能发码和撤销。已登录设备可以看到等待配对的目标机。保管好设备凭据，不要把授权码发给他人。

- 自动连接从活动网卡选择一个私有 IPv4 地址，监听 8942 端口，每 10 秒重新检查。没有可用地址或端口被占用时仍可中转。首次配对服务会暂存指纹、可选私网地址和短码，三分钟后失效。后续通过已认证的探测响应刷新地址，只向本机同网段的私网 IPv4 地址尝试自动直连。
- 主控优先直连。两条中转并行探测，按默认顺序优先 Worker，其次甲骨文。正常调用复用选中的连接，心跳发现直连恢复后切回。任务和回执始终保存在目标机。
- `/route` 显示可用性、当前选路和延迟。被控端的「已接入」只表示入口接受了等待连接。被控端会同时向两个入口登记，即使主控正在直连。
- `revoke_pairing` 撤销设备的云端登录、MCP 接入及关联中转。甲骨文每 10 秒同步已授权的连接编号，连续无法同步时最多沿用 90 秒的授权快照，到期后关闭中转连接。请另行使用 `host revoke` 撤销独立的本地授权。

## 手动配置和自建入口

两台设备能互相访问时，主控直接连接目标机。如果两台都在 NAT 后面，只需要中转服务器有一个双方可达的入口。两端分别从自己的网络主动发起连接，中转服务器无需访问目标机地址。

```text
                 直连可用
主控机 remoteagent ──────────────────→ 目标机 remoteagent host

                 直连不可用
主控机 remoteagent ──→ 同一个中转入口 ←── 目标机 remoteagent host
```

两条路径使用相同的设备身份、配对授权和端到端双向 TLS 1.3。命令、任务、回执和输出留在目标机。中转可见设备对索引、连接时间、流量大小及各自的入口凭据。它只配对在线连接，不执行命令，也不保存离线请求。

| `--via` | 主控直连 `--address` | 主控中转 `--relay` | 目标机中转参数 | 目标端环境变量 |
| --- | --- | --- | --- | --- |
| `lan` | 目标机 `host:port` | `https://relay.example.com` | `--lan-relay` | `RA_LAN_HOST_TOKEN` |
| `ssh` | `ssh://target` | `ssh://relay` | `--ssh` | `RA_SSH_HOST_TOKEN` |
| `webapi` | 目标机 `host:port` | `https://relay.example.com` | `--webapi` | `RA_HOST_TOKEN` |
| `workers` | 目标机 `host:port` | `https://worker.example.com` | `--workers` | `RA_WORKERS_HOST_TOKEN` |

- 只给 `--address` 就只使用直连。只给 `--relay` 就只使用中转。两者一起提供时优先直连，主控的中转配置还需要 `--token-env`。
- 对 `lan`、`webapi` 和 `workers`，直连使用相同的目标机 TLS 接口，流量不经过中转或 Cloudflare。SSH 直连通过本机 OpenSSH 到目标机。
- 目标机指定中转参数后，默认只发起出站连接，保留受当前账户保护的本机管理接口。若要同时接受直连，在本次 `serve` 命令中显式提供 `--listen`。目标端启动后就会向中转登记等待，主控正常直连时，任务流量只走直连。

## 先跑通双端主动中转

下面用自托管 Web API 举例。示例中的域名、证书路径、指纹和私网 IP 都需要替换。程序名假设已在 PATH 中。

### 1. 准备中转和两份凭据

生成两个不同的随机 Bearer 令牌，每个 32 到 4096 个字符，建议各用 32 字节随机数的十六进制编码。只传令牌原值。通过可信方式分发到各自的进程环境，避免放进命令行、URL、日志或 Git。

| 秘密 | 中转进程 | 目标端 | 主控端 |
| --- | --- | --- | --- |
| 目标端令牌 | `RA_HOST_TOKEN` | `RA_HOST_TOKEN` | 无需提供 |
| 主控端令牌 | `RA_RELAY_TOKEN` | 无需提供 | `RA_BOX_API`，可换成其他以 `RA_` 开头的变量名 |

在中转服务器上运行 `ra-relay`，使用两端信任、域名匹配的 HTTPS 证书。仅回环 IP 允许省略证书。示例用 9845 端口。

```text
ra-relay serve --listen 0.0.0.0:9845 --cert /path/to/fullchain.pem --key /path/to/private.pem
```

通过已有 HTTPS 入口提供服务时，可以让 `ra-relay serve` 仅监听默认的 `127.0.0.1:9845`。入口需保留 `Authorization`、`X-RA-*` 头和请求体，允许 `POST /v2/link` 长轮询，建议请求超时至少 30 秒。所有属于一次通信的请求都要到达同一中转进程。中转在内存中最多保存 64 个等待和 64 组活动连接，每次传输最多 64 KiB，失联的一侧 45 秒后释放。

### 2. 主控机取得自己的指纹

先把主控端令牌提供给管理进程。若管理进程已运行，先执行 `remoteagent manager stop`，下次调用将从当前环境重新启动。登记文件只记录令牌变量名。SSH 配置或令牌变动后也按此操作。

```text
remoteagent device id
```

通过可信渠道把打印出的完整主控指纹交给目标机操作者。在目标机独立核对指纹和中转域名。

### 3. 首次配对

两端都没有公网 IP、目标机也不开放直连端口时，在目标机执行下面的命令。

```text
remoteagent host serve --controller <主控指纹> --webapi https://relay.example.com:9845
```

首次配对时，在目标机另一个终端运行 `remoteagent host pair-code`，通过可信方式将完整配对码交给主控操作者。也可以使用[邀请或预授权](cli.md)。`--controller` 只选择主控，访问仍需配对。配对授予目标端当前账户的完整 Shell 权限。

**以后重启**时沿用相同账户、数据目录和令牌。若只有一个已配对主控，启动命令可简化为

```text
remoteagent host serve --webapi https://relay.example.com:9845
```

执行端无需交互终端，无授权时长上限，可由服务器已有的进程管理器运行。存在多个已配对主控时，用 `--controller` 选择一个。`remoteagent host stop` 停止执行端并保留配对，`remoteagent host revoke <主控指纹>` 撤销配对并断开当前主控。重启执行端会结束它所管理的任务。

### 4. 主控机配对和执行

```text
remoteagent device pair build-box --via webapi --relay https://relay.example.com:9845 --token-env RA_BOX_API
remoteagent route status build-box --json
remoteagent task run build-box --json -- hostname
```

配对码从标准输入读取。成功的任务响应里可以看到 `"route":"webapi"` 和 `"mode":"relay"`。如果已经登记了 `build-box`，用 `remoteagent route set build-box` 代替第一条命令的 `remoteagent device pair build-box`，沿用后面的参数，无需重复配对。

## 同时启用直连和中转

如果两台设备有时能在同一内网互通，可以在启动执行端时就指定目标机的私网地址。下面是一对完整的双路径配置，假设设备已登记。目标机运行第一行，主控机运行第二行。

```text
remoteagent host serve --listen 192.168.1.25:8942 --webapi https://relay.example.com:9845
remoteagent route set build-box --via webapi --address 192.168.1.25:8942 --relay https://relay.example.com:9845 --token-env RA_BOX_API
```

同一条 `remoteagent host serve` 命令可以同时指定多个中转入口，所有通道共用一个任务管理器和同一位已配对主控。中转合计最多占用 32 个等待或活动连接。`remoteagent host serve` 输出的 `relays` 表示本次配置的入口类型，实际连通情况用主控的 `route status` 核对。

### 内网

`lan` 直连支持下文的局域网发现。两端不在同一内网时，可用相同的 Go 中转服务。目标机把中转端的 `RA_HOST_TOKEN` 对应值放在 `RA_LAN_HOST_TOKEN` 中。

```text
remoteagent host serve --listen 192.168.1.25:8942 --lan-relay https://relay.example.com:9845
remoteagent route set build-box --via lan --address 192.168.1.25:8942 --relay https://relay.example.com:9845 --token-env RA_BOX_API
```

### SSH

两端使用各自已授权的 OpenSSH 配置和已核验的主机密钥。别名 `target` 指向目标机，`relay` 指向同一台中转服务器。默认使用本机 SSH 配置，可在相应进程环境中用 `RA_SSH_CONFIG` 指定可信配置文件的绝对路径。认证必须能在批处理模式完成。SSH 中转另需上文的两份中转令牌，目标端使用 `RA_SSH_HOST_TOKEN`，主控端这里使用 `RA_BOX_SSH`。

中转服务器在回环地址运行 `ra-relay serve`，只需 SSH 入口可达。下例分别在目标端、主控端执行。完全不能直连时可省略第一行的 `--listen` 和第二行的 `--address`。

```text
remoteagent host serve --listen 127.0.0.1:8942 --ssh ssh://relay
remoteagent route set build-box --via ssh --address ssh://target --relay ssh://relay --token-env RA_BOX_SSH
```

程序通过 [OpenSSH 的标准输入输出转发](https://man.openbsd.org/ssh.1) 连接两个固定的回环服务。直连时由主控连到目标机的 `127.0.0.1:8942`。中转时双方分别登录中转机并连接该机的 `127.0.0.1:9845`。管理员只需允许对应的转发目的地。程序启用[严格主机密钥检查](https://man.openbsd.org/ssh_config.5)，不请求远端 Shell，不开启反向监听。

### Cloudflare Workers

按 [Worker 配置说明](../workers/README.md) 绑定 Durable Object 并配置 HTTPS 入口和两个独立的 Secret。目标机的 `RA_WORKERS_HOST_TOKEN` 对应 Worker 的 `HOST_TOKEN`，主控示例中的 `RA_BOX_WS` 对应 `ACCESS_TOKEN`。使用此入口无需自托管 `ra-relay`。

```text
remoteagent host serve --listen 192.168.1.25:8942 --workers https://worker.example.com
remoteagent route set build-box --via workers --address 192.168.1.25:8942 --relay https://worker.example.com --token-env RA_BOX_WS
```

两端都填同一个 HTTPS 根地址，程序自动使用 `wss` 和 `/v2/ws`。Worker 只匹配当前在线的 WebSocket，并在每个设备对内隔离各条连接。

## 直连与发现

在目标机把监听地址指定为本机的实际私网 IP。按需添加 `--advertise` 公布服务。下列地址是示例。

```text
remoteagent host serve --listen 192.168.1.25:8942 --advertise
```

在主控端发现并配对。完整配对码由目标机上的 `remoteagent host pair-code` 生成。

```text
remoteagent device discover
remoteagent device pair build-box --via lan --address 192.168.1.25:8942
remoteagent device info build-box --json
```

启用自动发现时，主控管理进程启动后浏览约两秒的 `_remoteagent._tcp.local.` 服务。`device list` 中的 `discovering` 表示本轮尚未完成。公告包含匿名实例名、协议版本、完整指纹和私网地址。只把结果作为候选，须独立核对身份。默认不公布目标机，也不会扫描地址段。多网卡机器指定具体监听 IP 可以限制公告范围。组播隔离时按地址添加。

## 选路、切换与锁定

管理进程启动时探测已登记设备。普通调用先尝试所有允许的直连路径，直连都不可用时再探测中转。每组内并行验证，默认按 `lan → ssh → workers → webapi` 选择，默认每组最多等 3 秒。慢速链路可调大 `routing.probe_timeout`。手动执行 `route status` 时会同时检查所有允许的路径，显示通道、模式、可达性、延迟、失败原因和当前选择。

```text
remoteagent route status build-box --json
remoteagent route lock build-box ssh
remoteagent route auto build-box
remoteagent route remove build-box ssh
```

`route set` 会整体替换同一通道的网络参数，保留设备身份。`route lock` 限定通道种类，仍可在该通道的直连和中转之间切换。要固定单一路径，在 `route set` 中只填该路径，再锁定通道。删除前先解除锁定，至少保留一个通道。

正常运行时复用选中的连接。心跳重新检查直连是否恢复，通常每 30 秒检查一次，也可用 `device info` 立即检查。离线时逐步延长检查间隔，最长两分钟。后台仅检查连接和本主控是否有活动任务，不运行电脑管理工具。目标端等待 Workers 匹配期间每 25 秒检查连接，10 秒无响应时重连。目标端遇到临时网络错误时退避重连，入口明确拒绝令牌时停止重试该入口。

## 弱网时的行为

- 启动任务或发送输入前，主控记录 `request_id`。若尚未建立连接，可在备用路径首次提交。写操作可能已经送达时只查原回执，无法确认就返回 `result_unknown`。不会离线排队执行新命令。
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
remoteagent --config examples/controller.json config --json
remoteagent host --config examples/host.json config --json
remoteagent manager status
remoteagent manager resident
remoteagent manager on-demand
remoteagent manager stop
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
