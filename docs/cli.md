# CLI 与 Codex 使用手册

命令名假设已经加入 PATH。若直接使用解压目录，在 Linux 上给命令名加 `./`，在 PowerShell 里加 `.\`。尖括号内是需要用实际值替换的参数。所有远端操作都显式指定设备别名。程序自己的选项放在 `--` 之前。

## 首次授权

`ra-host` 由目标机所有者在本地执行，`ractl` 由主控机执行。配对后，主控机可以使用启动 `ra-host` 的账户所拥有的全部 Shell 权限。请先核对机器、指纹与授权范围。完整配对码和邀请通过可信渠道传递，避免写进命令行、聊天记录和日志。

| 方式 | 操作 |
| --- | --- |
| 一次性配对码 | 目标机执行 `ra-host pair-code`。主控执行 `ractl device pair build-box --address <目标地址:端口>`，按提示粘贴完整配对码。 |
| 一次性邀请 | 目标机执行 `ra-host id` 获得目标指纹。主控执行 `ractl device invite <目标指纹>`。目标机执行 `ra-host accept`，在标准输入提供邀请。然后在主控登记地址。 |
| 预授权公钥指纹 | 主控执行 `ractl device id`。在目标机核对并执行 `ra-host allow <主控指纹>`，用 `ra-host id` 取得目标指纹。然后在主控登记地址。 |

后两种方式用以下命令登记和核对。登记可以离线进行，`device info` 会通过当前通道向目标机验证身份。无需复制私钥。

```text
ractl device add build-box --fingerprint <目标指纹> --address <目标地址:端口>
ractl device show build-box
ractl device info build-box --json
```

- 两种临时凭据都绑定目标机，10 分钟内有效，成功使用一次后失效。配对码连续输错 5 次后需在目标机重新生成。邀请由目标机本地操作员接受，请先确认邀请来自预期主控。
- 别名长度为 1 到 63 个 ASCII 字符，以字母或数字开头，其余位置还允许 `.`、`_` 和 `-`。同一指纹只登记一次。网络地址变更时用 `route set`。
- `ractl device list` 显示本机登记和未登记的局域网候选。`ractl device discover` 会等候一轮发现结果。仅找到候选不会触发配对或运行命令。
- `ra-host peers` 列出已授权主控。`ra-host revoke <主控指纹>` 持久撤销授权并关闭该主控连接。在纯直连模式下，已启动任务可能继续运行。撤销当前中转主控会停止执行端和管理中的任务。`ractl device remove <别名>` 只移除主控侧登记。

## 选用直连和中转

`device pair`、`device add` 和 `route set` 都接受 `--address`（直连）、`--relay`（双方共用的中转入口）或两者一起使用。配置中转需同时指定 `--token-env`。先在主控端的环境中提供令牌，再启动管理进程。如果进程已经在运行，执行 `ractl manager stop`，后续命令会重新启动它。

首次使用中转可在目标机用 `ra-host serve --controller <主控指纹>` 加所选中转参数，然后按前述方式配对。之后使用原数据目录，授权持续到撤销，启动和重连无需交互。只有一个已配对主控时可以省略 `--controller`。需要同时支持直连就加上 `--listen`。详见[网络通道与配置](network.md)。

```text
ractl route set build-box --via webapi --address 192.168.1.25:8942 --relay https://relay.example.com --token-env RA_BOX_API
ractl route status build-box --json
ractl device info build-box --json
```

`route status` 主动测试当前策略允许的所有路径。`active` 表示选中的路径。核对具体命令经过哪条路径时，看该次远端响应的 `route` 和 `mode`。选路变化不会更改设备别名、任务或会话编号。

## 独立任务

`task run` 等到进程退出。普通管道模式在启动时关闭标准输入，分别传回标准输出和标准错误。程序和参数按列表提交，不会自动调用 Shell。需要重定向、管道或变量展开时明确指定目标机的 Shell。

```text
ractl task run build-box --json -- hostname
ractl task run build-box --dir /srv/project --timeout 5m -- go version
ractl task run build-box -- /bin/sh -c "pwd && uname -s"
ractl task run win-box -- cmd.exe /D /C ver
```

`task start` 立即返回 `task_id`，并保留输入。适合长命令和需要在运行中回答问题的程序。下列示例在 Linux 目标机启动 `cat`，发送一行、结束输入，再读完整输出。输入和日志命令可以由不同的 CLI 调用完成。

```text
ractl task start build-box --json -- /bin/cat
ractl task input build-box <task_id> --line "hello"
ractl task eof build-box <task_id>
ractl task logs build-box <task_id> --follow --jsonl
ractl task status build-box <task_id> --json
```

- `--dir` 指定目标机工作目录。`--timeout 10m` 由目标机计时，默认不设运行时限。一次任务切换目录或设置变量不会改变下次任务。
- 需要伪终端时用 `task start build-box --pty -- <程序>`，之后 `task attach build-box <task_id>`。PTY 合并输出流，可能带颜色、光标控制和输入回显。
- `task interrupt` 请求中断。`task kill` 请求终止任务。两者的参数都是设备名和任务编号。请用 `task status` 核实结果。
- `task list` 和 `session list` 均列出当前主控在该机持有的任务和会话。根据 `task_id` 或 `session_id` 区分。

## 持久终端

以下 PowerShell 示例从主控机操作 Linux 目标机，保留目录和临时变量。`session open` 默认在 Linux 使用 `/bin/sh`，在 Windows 使用 `cmd.exe /D /Q`。也可以在 `--` 后指定已安装的 Shell。

```powershell
$s = ractl session open build-box --json | ConvertFrom-Json
if ($LASTEXITCODE -ne 0 -or $s.state -ne "running") { throw "终端未启动" }
$id = $s.session_id
ractl session input build-box $id --line 'cd /tmp && export DEMO=ready'
ractl session input build-box $id --line 'pwd && echo "$DEMO"'
ractl session read build-box $id --resume
ractl session attach build-box $id --resume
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

> 仅使用 ractl 操作 build-box。先用 device info 核对目标是 Linux，在 /srv/project 下执行 go build ./...，最长等待 10 分钟。保留任务编号，断线后按原编号恢复读取。报告实际退出码和出错位置。如果无法确认已有请求的结果，先查回执，不重新发起构建。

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

1. 只有请求编号时，运行 `ractl request lookup build-box <request_id> --json` 查询原回执。也可以先用 `ractl request list build-box --json` 找到最近的请求。回执中记录的是操作受理时的状态。
2. 已有任务编号时，运行 `ractl task status build-box <task_id> --json` 获取当前状态，再运行 `ractl task logs build-box <task_id> --resume --follow --jsonl`。会话用 `session status` 和 `session read`。
3. 若调用方保存了自己确实处理过的 `next_offset`，用 `--offset` 明确指定它。本机 `--resume` 使用管理进程已经读取的位置，可能领先于崩溃前业务程序实际处理的位置。若首次 `--resume` 就中断且没有可核实的偏移，保守做法是从 0 重新检查尚存缓存。

请求未确认时不要直接重新执行。目标端重启、回执过期或输出淘汰后，需用实际文件、进程或应用状态核对结果。更多说明见[网络通道与配置](network.md)。
