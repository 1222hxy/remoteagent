# CLI 与 Codex 使用手册

命令名假设已经加入 PATH。若直接使用下载目录，在 Linux 上给命令名加 `./`，在 PowerShell 里加 `.\`。尖括号内是需要用实际值替换的参数。所有远端操作都显式指定设备别名。程序自己的选项放在 `--` 之前。

## 内置云端登录与自动连接

在已授权的 ChatGPT 中发送「@RemoteAgent 生成配对码」。两台电脑各自运行一次 `remoteagent login`，逐台生成并输入各自的一次性六位码。主控、被控和 ChatGPT MCP 共用该电脑保存的设备身份，启动 MCP 才会开放 ChatGPT 控制。Windows 使用当前账户 DPAPI，Linux 在私有目录中用权限 0600 的文件保存凭据。

1. 在目标机运行 `remoteagent host auto`，首次等待主控接入。已绑定时直接恢复，适合有持久数据目录的服务器。重新指定主控用 `remoteagent host auto --new`。
2. 在主控运行 `remoteagent cloud` 查看待连接设备，运行 `remoteagent device pair build-box` 并在标准输入提供目标机当前显示的六位连接码。两边的校验串一致后，在目标机输入 `y`。这一步不会再次消耗 ChatGPT 登录码。
3. 主控运行 `remoteagent route status build-box`。自动配置含 `lan` 直连、`workers` 云端中转和可选的 `webapi` 服务器中转。需要只走甲骨文时执行 `remoteagent route lock build-box webapi`，恢复自动选择用 `remoteagent route auto build-box`。

从旧版本升级后若提示本机管理进程不兼容，先用 `remoteagent manager stop` 关闭旧进程。主控和执行端请使用同一版本。离线重启后已知地址仍可直连，云端登录、首次自动配对和远程撤销需要联网。

## 首次授权

`remoteagent host` 由目标机所有者在本地执行，`remoteagent` 由主控机执行。配对后，主控机可以使用启动 `remoteagent host` 的账户所拥有的全部 Shell 权限。请先核对机器、指纹与授权范围。完整配对码和邀请通过可信渠道传递，避免写进命令行、聊天记录和日志。

| 方式 | 操作 |
| --- | --- |
| 一次性配对码 | 目标机执行 `remoteagent host pair-code`。主控执行 `remoteagent device pair build-box --address <目标地址:端口>`，按提示粘贴完整配对码。 |
| 一次性邀请 | 目标机执行 `remoteagent host id` 获得目标指纹。主控执行 `remoteagent device invite <目标指纹>`。目标机执行 `remoteagent host accept`，在标准输入提供邀请。然后在主控登记地址。 |
| 预授权公钥指纹 | 主控执行 `remoteagent device id`。在目标机核对并执行 `remoteagent host allow <主控指纹>`，用 `remoteagent host id` 取得目标指纹。然后在主控登记地址。 |

后两种方式用以下命令登记和核对。登记可以离线进行，`device info` 会通过当前通道向目标机验证身份。无需复制私钥。

```text
remoteagent device add build-box --fingerprint <目标指纹> --address <目标地址:端口>
remoteagent device show build-box
remoteagent device info build-box --json
```

- 两种临时凭据都绑定目标机，10 分钟内有效，成功使用一次后失效。配对码连续输错 5 次后需在目标机重新生成。邀请由目标机本地操作员接受，请先确认邀请来自预期主控。
- 别名长度为 1 到 63 个 ASCII 字符，以字母或数字开头，其余位置还允许 `.`、`_` 和 `-`。同一指纹只登记一次。网络地址变更时用 `route set`。
- `remoteagent device list` 显示本机登记和未登记的局域网候选。`remoteagent device discover` 会等候一轮发现结果。仅找到候选不会触发配对或运行命令。
- `remoteagent host peers` 列出已授权主控。`remoteagent host revoke <主控指纹>` 持久撤销授权并关闭该主控连接。在纯直连模式下，已启动任务可能继续运行。撤销当前中转主控会停止执行端和管理中的任务。`remoteagent device remove <别名>` 只移除主控侧登记。

## 交互式控制台

双击 Windows 单文件版 `RemoteAgent.exe`，Linux 运行 `./remoteagent`。首页按 `1` 进入主控端，按 `2` 进入被控端，按 `3` 选择语言及兼容模式，按 `4` 打开更新中心。只记住界面偏好，不记住角色。主控端用 `/back` 回首页，`/lang` 可重新选择语言。

| 被控端菜单 | 如何连接 |
| --- | --- |
| 1 自动连接 | 登录后等待首次授权或恢复已授权主控。主控端首页按 `1` 选择等待中的电脑，同机双窗口选「本机测试」。 |
| 2 局域网直连 | 选择可访问的私网地址。回环地址只供本机测试。 |
| 3 ChatGPT MCP | 开启当前账户的命令、截图和文件操作。详见[接入说明](mcp.md)。 |
| 4 高级设置 | 更换主控、配置自建 Worker、SSH、Web API、LAN 中转，管理已保存连接或指定其他 MCP 入口。 |

首页按 **5** 登录或重新登录。主控、被控和 ChatGPT MCP 共用本机登录。主控端首页按 **1** 进入设备列表，登录后全屏模式每 4 秒刷新一次。可直接选择设备，也可以手输被控窗口的六位连接码。核对校验串一致后，在被控端按 **2** 授权。后续选择已配对设备即可。更换默认主控用 **2 → 4 → 1**。

使用局域网及手动通道时，首次配对时在被控端选择「生成一次性配对码」，主控端按 **1** 选「手动连接」，输入地址、别名和配对码，核对指纹后确认。配对码有效期 10 分钟，兼容模式的终端滚动记录可能保留配对码。停止被控端会结束受管任务和会话，已保存的授权仍然有效。中转仅在恰好有一台已授权主控时允许省略主控指纹。

**六位码配对自动保存专属设备凭据。** 手动配置时，被控端可以仅本次输入、输入并保存或读取环境变量。主控端可以保存令牌或指定管理进程已持有的环境变量名。输入的令牌不回显。选择保存时，Windows 使用当前用户的 DPAPI 加密，Linux 在用户私有目录中单独保存明文文件，权限为 `0600`。被控端连接配置和令牌随控制台数据保存在本机，删除本地连接不会撤销服务端令牌或设备授权。Worker 需[单独部署](../workers/README.md)。

单文件版兼容主控命令和 `host` 子命令，例如 `RemoteAgent device list` 和 `RemoteAgent host peers`。默认复用原有的主控和被控数据目录。单文件版显式指定 `--home DIR` 时，主控数据位于 `DIR`，被控数据位于 `DIR/host`。以下为语言选择菜单。

| 按键 | 界面 |
| --- | --- |
| 1 | 中文全屏控制台 |
| 2 | English，使用 ASCII 边框、图标和提示 |
| 3 | English 逐行兼容模式，无需 ANSI 和全屏重绘 |
| 4 | 中文逐行兼容模式，适合旧版 Windows 10 控制台 |

Windows 10 版本早于 1809（内部版本号低于 17763），或控制台无法启用虚拟终端输入或输出时，程序自动使用逐行模式。逐行模式下输入选项或设备编号后按 Enter，输入 `/help` 查看命令，输入命令按 Enter 直接执行。退出用 `/exit`。语言选择不改变远端程序的输出或编码。

也可以运行 `remoteagent tui build-box` 直接选择目标。单次指定语言用 `remoteagent tui --lang en` 或 `--lang zh`，强制逐行模式用 `remoteagent tui --plain`。语言选项优先于环境变量 `RA_TUI_LANG` 和已保存偏好。支持 `--home` 和 `--config`。查看传统命令帮助用 `remoteagent --help`，自动化脚本继续使用原有子命令和 `--json`、`--jsonl`。

全屏模式中，用 ↑↓ 选择设备并按 Enter 核验身份。输入 `/` 打开菜单，可以继续打字筛选，用 ↑↓ 选择、Tab 补全、Enter 确定。空输入时 ↑↓ 回看当前设备的命令，PgUp 和 PgDn 翻阅输出。

| 输入 | 用途 |
| --- | --- |
| `/devices`、`/devices build-box` | 刷新设备列表或切换目标。 |
| `/id`、`/pair` | 显示主控指纹，或打开设备列表选择和添加设备。 |
| `/routes` | 添加或替换同类型通道、恢复自动选路、锁定或删除通道。 |
| `/info`、`/route`、`/system` | 分别核验设备、测试通道和查看 CPU、内存及系统盘用量。 |
| `/tasks`、`/logs <编号>` | 列出任务与会话，从缓存开头查看并跟随输出。输入 `/logs` 后按空格可从最近列表选择。 |
| `hostname`、`/run /usr/bin/hostname` | 直接执行一条远端 Shell 命令。以 `/` 开头的命令需加 `/run` 前缀。 |
| `/help`、`/clear`、`/exit` | 查看帮助、清空当前界面及输入历史、退出控制台。 |

**普通输入按 Shell 命令处理。** 核对设备名、Shell 和完整命令后按 Enter 直接执行，无需二次确认。每次使用独立的 Linux `/bin/sh -c` 或 Windows `powershell.exe -NoProfile -NonInteractive -Command`，标准输入关闭，显示 Shell 退出码。需要保留目录或与前台程序交互时，请使用[持久终端](#持久终端)。

全屏主控端每次核验完成后，间隔 3 秒检查当前设备的指纹、线路和延迟。检测到断线时清除旧延迟，且不会把断线时输入的命令排队重发。可用 `/info` 立即重试。逐行模式在连接时显示延迟，输入 `/route` 可重新测量。

主控命令行中，空行按回车可打开全屏操作菜单。Ctrl+C 清空输入，空闲时保留连接。空行按 Esc 回到设备列表，再按 Esc 回到首页。登录码输入时按 Ctrl+C 或 Esc 可直接取消。等待命令输出时按 Ctrl+C 或 Esc 只停止本地等待，远端进程可能仍在运行。可用 `/tasks` 与 `/logs` 核对进度。若提交结果不明，按提示查询原请求回执。全屏控制台只保留最近约 64 KiB 的显示内容，过滤终端控制序列。读取输出会更新与 CLI 共用的 `--resume` 位置。

## 选用直连和中转

`device pair`、`device add` 和 `route set` 都接受 `--address`（直连）、`--relay`（双方共用的中转入口）或两者一起使用。配置中转需同时指定 `--token-env`。先在主控端的环境中提供令牌，再启动管理进程。如果进程已经在运行，执行 `remoteagent manager stop`，后续命令会重新启动它。

首次使用中转可在目标机用 `remoteagent host serve --controller <主控指纹>` 加所选中转参数，然后按前述方式配对。之后使用原数据目录，授权持续到撤销，启动和重连无需交互。只有一个已配对主控时可以省略 `--controller`。需要同时支持直连就加上 `--listen`。详见[网络通道与配置](network.md)。

```text
remoteagent route set build-box --via webapi --address 192.168.1.25:8942 --relay https://relay.example.com --token-env RA_BOX_API
remoteagent route status build-box --json
remoteagent device info build-box --json
```

`route status` 主动测试当前策略允许的所有路径。`active` 表示选中的路径。核对具体命令经过哪条路径时，看该次远端响应的 `route` 和 `mode`。选路变化不会更改设备别名、任务或会话编号。

## 独立任务

`task run` 等到进程退出。普通管道模式在启动时关闭标准输入，分别传回标准输出和标准错误。程序和参数按列表提交，不会自动调用 Shell。需要重定向、管道或变量展开时明确指定目标机的 Shell。

```text
remoteagent task run build-box --json -- hostname
remoteagent task run build-box --dir /srv/project --timeout 5m -- go version
remoteagent task run build-box -- /bin/sh -c "pwd && uname -s"
remoteagent task run win-box -- cmd.exe /D /C ver
```

`task start` 立即返回 `task_id`，并保留输入。适合长命令和需要在运行中回答问题的程序。下列示例在 Linux 目标机启动 `cat`，发送一行、结束输入，再读完整输出。输入和日志命令可以由不同的 CLI 调用完成。

```text
remoteagent task start build-box --json -- /bin/cat
remoteagent task input build-box <task_id> --line "hello"
remoteagent task eof build-box <task_id>
remoteagent task logs build-box <task_id> --follow --jsonl
remoteagent task status build-box <task_id> --json
```

- `--dir` 指定目标机工作目录。`--timeout 10m` 由目标机计时，默认不设运行时限。一次任务切换目录或设置变量不会改变下次任务。
- 需要伪终端时用 `task start build-box --pty -- <程序>`，之后 `task attach build-box <task_id>`。PTY 合并输出流，可能带颜色、光标控制和输入回显。
- `task interrupt` 请求中断。`task kill` 请求终止任务。两者的参数都是设备名和任务编号。请用 `task status` 核实结果。
- `task list` 和 `session list` 均列出当前主控在该机持有的任务和会话。根据 `task_id` 或 `session_id` 区分。

## 持久终端

以下 PowerShell 示例从主控机操作 Linux 目标机，保留目录和临时变量。`session open` 默认在 Linux 使用 `/bin/sh`，在 Windows 使用 `cmd.exe /D /Q`。也可以在 `--` 后指定已安装的 Shell。

```powershell
$s = remoteagent session open build-box --json | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $s.state -ne "running") { throw "终端未启动" }
$id = $s.session_id
remoteagent session input build-box $id --line 'cd /tmp && export DEMO=ready'
remoteagent session input build-box $id --line 'pwd && echo "$DEMO"'
remoteagent session read build-box $id --resume
remoteagent session attach build-box $id --resume
```

`input` 成功表示目标端接受输入。前台程序可能尚未处理完毕，再次 `read --resume` 可读取后续内容。若需要某条命令的明确退出码，使用独立任务。Shell 暂时安静、出现提示符或成功收到按键，都不能证明前一条命令成功。

| 操作 | 行为 |
| --- | --- |
| `session input <别名> <id> <文本>` | 默认发送原文。`--line` 为 PTY 追加回车，为普通管道追加换行。`--stdin` 可从标准输入发送字节，含换行单次最多 32 KiB。 |
| `session read <别名> <id>` | 读取当前缓存。`--offset N` 从字节位置 N 开始，`--resume` 从本机已保存的位置继续。`--follow` 持续读至会话结束，本地 Ctrl+C 停止跟随。 |
| `session attach <别名> <id>` | 实时连接本机终端，尺寸变化自动同步。Ctrl+C 发送到远端，Ctrl+] 离开并保留进程。自动化请使用 `input` 和 `read`。 |
| `session resize <别名> <id> --cols 120 --rows 36` | 调整 PTY 窗口。普通管道不支持调整尺寸，PTY 不支持单独关闭输入。 |
| `session interrupt <别名> <id>` | 请求前台程序处理中断。程序可以捕获或忽略信号。Windows 普通管道使用 Ctrl+Break，依赖共享控制台。 |
| `session detach <别名> <id>` | 明确声明 Shell 已空闲，允许目标机按空闲超时回收。只在确认处于空闲提示符时使用。后续输入可解除空闲标记。 |
| `session close <别名> <id>` | 请求结束整个会话。操作系统及进程组行为可能使某些后代进程继续运行。 |

`task` 下也提供 `input`、`resize`、`attach`、`interrupt`。每次输入、调整大小、中断或管道 EOF 都使用递增的 `input_seq`。默认根据当前状态取下一个序号。自动化可以显式传 `--seq N`。如发生冲突，先查看 `last_input` 和输出。

## 交给 Codex 的执行约定

可以给主控机上的 Codex 说明目标别名、工作目录和允许的任务。例如以下指令适合已配对的构建机。

> 仅使用 remoteagent 操作 build-box。先用 device info 核对目标是 Linux，在 /srv/project 下执行 go build ./...，最长等待 10 分钟。保留任务编号，断线后按原编号恢复读取。报告实际退出码和出错位置。如果无法确认已有请求的结果，先查回执，不重新发起构建。

使用 `--json` 获取单个对象，持续观察用 `--jsonl`。诊断信息单独写到标准错误。设备、配置和工具数据通常在 `data` 中。任务与会话字段直接放在顶层。以下是精简的成功结果示例。

```json
{
  "version": 1,
  "device": "build-box",
  "route": "lan",
  "mode": "direct",
  "request_id": "0123456789abcdef0123456789abcdef",
  "task_id": "fedcba9876543210fedcba9876543210",
  "state": "exited",
  "exit_code": 0,
  "next_offset": 3,
  "gap": false,
  "chunks": [{"stream": "stdout", "data": "b2sK", "text": "ok\n"}]
}
```

- `route` 为 `lan`、`ssh`、`workers` 或 `webapi`。`mode` 为 `direct` 或 `relay`。
- `state` 可为 `starting`、`running`、`exited`、`start_failed`、`terminated`、`timeout`。仅 `state=exited` 且 `exit_code=0` 说明一次性任务成功。若有 `reason`，检查是否存在启动错误或输出不完整。
- `chunks[].stream` 是 `stdout`、`stderr` 或 `terminal`。`data` 保存原始字节的 Base64，完整的 UTF-8 块另有 `text`。二进制、旧编码或跨事件的字符应按顺序解码原始字节。
- 单次 `--json` 最多聚合 4 MiB 原始输出和 4096 块。缓存覆盖或聚合截断会设置 `gap=true`。长输出使用 `--jsonl`。`first_offset`、`next_offset`、`end_offset` 均为字节位置。
- `task start` 成功只说明任务已受理。查询命令成功只说明查到了状态。`task run` 等待的远端程序若退出码为 7，CLI 退出码为 1，结果仍保留 `exit_code=7`。

| CLI 退出码 | 含义 |
| --- | --- |
| 0 | 调用成功 |
| 1 | 远端任务失败，或其他执行、冲突、忙碌和未找到错误 |
| 2 | 参数或配置无效，或变更缺少 `--confirm` |
| 3 | 身份无法核验或授权已撤销 |
| 4 | 无法连接目标或本地管理进程 |
| 5 | `result_unknown`，无法确认操作结果 |
| 6 | 当前平台或操作不支持 |
| 130 | 本地读取被中断 |

## 断线后的三步核对

1. 只有请求编号时，运行 `remoteagent request lookup build-box <request_id> --json` 查询原回执。也可以先用 `remoteagent request list build-box --json` 找到最近的请求。回执中记录的是操作受理时的状态。
2. 已有任务编号时，运行 `remoteagent task status build-box <task_id> --json` 获取当前状态，再运行 `remoteagent task logs build-box <task_id> --resume --follow --jsonl`。会话用 `session status` 和 `session read`。
3. 若调用方保存了自己确实处理过的 `next_offset`，用 `--offset` 明确指定它。本机 `--resume` 使用管理进程已经读取的位置，可能领先于崩溃前业务程序实际处理的位置。若首次 `--resume` 就中断且没有可核实的偏移，保守做法是从 0 重新检查尚存缓存。

请求未确认时不要直接重新执行。目标端重启、回执过期或输出淘汰后，需用实际文件、进程或应用状态核对结果。更多说明见[网络通道与配置](network.md)。
