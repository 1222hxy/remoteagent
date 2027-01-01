# RemoteAgent 接入 ChatGPT

## 连接自己的设备

单文件版已内置 `https://ra.cocoseek.xyz/mcp`。请仅在信任该服务、确认自己的账号已获授权时使用。ChatGPT 首次需连接 RemoteAgent 并完成 Cloudflare Access 登录。已连接但找不到新工具时刷新工具列表。

1. 在 ChatGPT 中发送「@RemoteAgent 生成配对码」，调用 `create_pairing_code`。授权码 3 分钟有效，仅可用一次，生成新码会替换旧码，输错 5 次后失效。
2. 打开 RemoteAgent，按 **5** 输入登录码。已有内置 MCP 登录的设备可以复用。按 **2 → 3** 开启 ChatGPT 完全控制，运行时保持窗口打开。只用电脑间连接时无需启动 MCP。
3. 需要撤销时告诉 ChatGPT「@RemoteAgent 撤销设备 pc-xxxxxxxx 的配对」，用实际设备名调用 `revoke_pairing`。用 `list_devices` 返回的 `signed_in_devices` 核对所有登录身份。撤销会断开该身份的 MCP 和两条自有中转。局域网授权另用 `host revoke` 撤销。需要恢复云端访问时按 **5** 重新登录并重新建立电脑间连接。

开启 MCP 后允许受信 Worker 以本机账户执行命令、截图和读写文件。Windows 用当前用户 DPAPI 保存凭据，Linux 使用权限为 `0600` 的明文文件。仅输入自己账号申请的码。使用自建 Worker 时选 **2 → 4 → 7**，手动输入地址、设备名和 `MCP_HOST_TOKEN`。

按 Worker 的 README 中「开启 ChatGPT MCP」配置域名、Cloudflare Access 和设备令牌。在目标机将 `RA_MCP_HOST_TOKEN` 设置为 Worker 的 `MCP_HOST_TOKEN`，从下载目录运行。以下示例使用 PowerShell，Linux 下把 `.\RemoteAgent.exe` 换成 `./remoteagent`。

```powershell
.\RemoteAgent.exe host serve --mcp https://worker.example.com --name home-pc
```

设备填 HTTPS 根地址，ChatGPT 添加服务器时填带 `/mcp` 的完整地址。设备别名区分大小写，使用 1 到 63 个英文字母、数字、点、下划线或短横线，开头为字母或数字。启动后看终端的连接提示，启动成功和连上云端是两个不同状态。

已有 Workers 中转的设备在原来的启动命令后追加 `--mcp https://worker.example.com --name home-pc`，保留原来的中转令牌与主控选择。启用 MCP 默认不监听 TCP，已有直连需求时显式保留 `--listen`。不想继续使用时，运行 `remoteagent host stop`，重新启动时去掉 `--mcp` 和 `--name`。停止执行端也会结束受管任务。

## 使用权限和升级

启动 MCP 即允许受信 Worker 以执行端账户运行任意命令、截图、管理和传输文件。个人部署下，通过 Access 的账号可以操作这个 Worker 下所有已开启控制的设备。仅连接自己信任的 Worker，限制 Access 登录账号，建议用普通用户启动。截图、命令、输出和文件内容会经过 Worker 和 MCP 客户端。

升级时请同步更新 Worker 和执行端，刷新 ChatGPT 的工具列表。原有配对、直连和中转不受影响。

### 在被控端查看实时活动

顶部显示 RemoteAgent 版本、系统和架构、设备、MCP 地址、连接状态和在线时长。地址默认可见，按 U 收起或显示。窗口变窄时地址自动换行，操作详情随窗口高度伸缩。延迟是被控端到 MCP 入口的 WebSocket 往返时间，连接后立即测量，每 5 秒更新，断开时显示 `--`。CPU 和内存为被控电脑整机占用率，约每秒更新。

面板保留最近 64 次调用。连续相同查询折叠为一行，按 Enter 展开。运行中显示旋转符号、动态提示词和用时，耗时达到 2 秒标黄。统计按原始请求数计算，折叠行显示最近一次耗时。

用 ↑↓ 选择，Tab、Shift+Tab 或 ←→ 切换 Overview（概览和请求 ID）、Input（请求 JSON）、Output（结果和大小）、Logs（执行日志）、Error（错误详情）。PgUp / PgDn 翻页，End 恢复跟随，C 复制当前标签的脱敏预览，H 同时隐藏详情和地址并暂停复制，2 停止。命令日志合并标准输出和错误输出，最多显示最近 4 KiB。请求和结果为脱敏预览，每项最多 8 KiB，省略截图和文件正文。脱敏无法覆盖所有自定义格式，共享屏幕前请隐藏详情。英文逐行模式自动追加连接状态、活动变化和最新输出行。

## 在聊天中使用

* 「@RemoteAgent 列出设备，告诉我 home-pc 上次在线是什么时候。」
* 「@RemoteAgent 看一下 home-pc 的主屏截图，告诉我窗口里显示了什么错误。」
* 「@RemoteAgent 查看 home-pc 当前目录下的文件，把 notes.txt 的内容读出来。」
* 「@RemoteAgent 在 home-pc 运行 hostname，返回输出和退出码。」

### 设备与系统

`list_devices` 返回设备名、`status`、`last_seen`、`os`、可用时的系统版本 `platform`、架构、`agent_version` 和 `control`。在线设备的 `last_seen` 为查询时间，离线时为 Hub 记录的断开时间，均使用 UTC。`offline_seconds` 给出离线秒数。异常中断未触发关闭事件时保留上次登记时间。DeviceHub 的 SQLite 表最多保存 256 个设备别名，重连同名设备更新原记录。同时在线的设备不能重名，离线时不排队。

用 `set_device_note` 设置备注，例如 `{"device":"pc-12345678","note":"书房电脑"}`。离线时也能设置，空字符串清除备注。调用设备工具时仍使用原设备名。

执行端工具需要 `device`，先选 `status: "online"` 的设备。系统查询用 `get_system`、`get_hardware` 和 `get_disk`。进程与软件查询用 `list_processes` 和 `list_software`，可按 `query` 过滤，按 `offset` 和 `limit` 分页。

另有 `list_disks` 查询挂载的磁盘与分区。`get_system` 包含开机时长和结构化 NVIDIA GPU 指标。`get_hardware` 包含电量、充电状态和 CPU 温度。Windows CPU 温度依赖已运行的 LibreHardwareMonitor 或 OpenHardwareMonitor WMI 数据源。缺失数据返回 `null`，单独查看 `errors.temperature_c` 等字段。超时、访问受限、未支持、取消和目标不存在分别使用 `timeout`、`access_denied`、`unsupported`、`cancelled` 和 `not_found`。

### 后台任务与软件缓存

单次 MCP 调用只负责提交工作或短暂等待。长操作使用同一个执行端任务管理器，受并发上限、结果缓存和保留期约束。断线不会取消任务，执行端退出时停止。

1. `get_system` 和 `get_disk` 直接返回。硬件、分区、进程、目录和文件搜索、按行读取默认最多等待 1000 毫秒，软件首次查询默认等 500 毫秒。可用 `yield_time_ms` 设为 0 到 5000，0 表示直接提交。快速完成时仍返回原始结果。
2. 收到 `task_id` 时，调用 `get_task_status` 查询同一编号。状态为 `running` 时可以稍后再查，或用 `read_task_output` 的 `yield_time_ms` 短暂等待。状态为 `exited` 后，用 `read_task_output` 获取 `result` 中的结构化结果或 `chunks` 中的命令输出。后台工具失败时查看 `tool_error`。用 `stop_task` 取消。
3. `list_software` 缓存整份本地清单两分钟，先筛选再分页。过期后立即返回已有页面和 `refresh_task_id`，后台更新。同一时刻的扫描共享一次采集。使用 `refresh: true` 强制异步刷新。Windows 按卸载注册表列出桌面程序，无需等待 WinGet 软件源，便携软件或部分商店应用可能缺失。
4. 软件扫描最多运行一分钟，其他后台查询最多两分钟。命令和下载可选更长执行时限，不受单次请求等待时间限制。

### 等待多个任务

`wait_tasks` 同时等候同一设备的 1 到 32 个不重复的任务编号，适用于命令、下载和异步查询。例如同时等待两项工作，最多等 3 秒。

```json
{"device":"pc-12345678","task_ids":["11111111111111111111111111111111","22222222222222222222222222222222"],"mode":"any","yield_time_ms":3000}
```

- `any`（默认）在任一任务结束时返回，`all` 等到全部结束。等待默认 1000 毫秒，可设为 0 到 5000，0 立即查询。
- `tasks` 按输入顺序列出状态，`completed` 是结束的任务数。失败、取消和执行超时也算结束，请检查各自的状态和退出码。`ready` 表示等待条件已满足。下一次用 `any` 时只传还在运行的编号。
- `timed_out: true` 只表示本次等待到期，任务仍会运行。编号不存在或已过期会返回 `not_found`，可用 `get_task_status` 重新查询有效编号。结果仍通过 `read_task_output` 单独获取。

### 截图与文件

以下功能需要 `control: true`。文件相对路径从启动执行端的工作目录算起，也可使用目标机的绝对路径。

| 工具 | 参数及行为 |
| --- | --- |
| `take_screenshot` | Windows 桌面或 Linux X11 图形会话。默认 `display: 0` 为主屏，返回 JPEG 图片、像素尺寸和显示器总数。大图自动缩小，无可用桌面或 Wayland 会话返回不支持。 |
| `list_files` | 可选 `path`、`offset` 和 `limit`。按名称排序，每页默认 50 项，最多 100 项。返回大小、修改时间和目录标记。 |
| `directory_tree` | 从 `path` 开始按相对路径展示树，目录以 `/` 结尾，不跟随符号链接。深度 `depth` 默认 3，最大 12。默认跳过点开头的文件和目录，传 `hidden: true` 可包含。用 `exclude` 按名称排除目录或文件，例如 `["node_modules","dist"]`。按 `next_offset` 翻页，每页默认 200 项，最多 500 项。 |
| `read_multiple_files` | `paths` 接受 1 到 16 个文件，按顺序返回 `files`。每个文件最多读取 `max_bytes_per_file` 字节（默认 4096，范围 4 到 16384）。每项独立返回 UTF-8 内容或错误。若 `has_more` 为真，用 `paths.slice(next_index)` 请求剩余文件。单个文件未读完时用 `read_file` 从该项的 `next_offset` 继续。 |
| `edit_file` | 在同一个 UTF-8 文件内依次应用 1 到 16 处替换，文件上限 2 MiB。每项 `old_text` 在上一步结果中必须且只能出现一次，`new_text` 可为空。任一项不匹配时原文件不变。 |
| `search_files` | 在 `path` 目录树内按文件名通配符 `pattern` 查找，例如 `*.log`。默认忽略大小写和点开头的目录或文件，可用 `case_sensitive` 和 `hidden` 调整。 |
| `grep_files` | 使用 Go 正则表达式 `query` 搜索 UTF-8 内容，返回相对路径、行号和预览，可用 `pattern` 过滤文件名。跳过二进制和大于 2 MiB 的文件。 |
| `get_file_info` | 返回文件或目录类型、字节大小、修改时间、模式，链接显示目标。 |
| `read_lines` | 按 `start_line`（从 1 开始）和 `limit` 读取文本，按 `next_line` 续读。长行仅显示约 512 字节预览，精确内容请使用 `read_file`。 |
| `download_file` | 将 HTTPS `url` 异步下载到设备的新文件 `path`，可传 `sha256` 校验。默认 3600 秒，`timeout_seconds` 上限 86400。通过任务的 `progress` 查已下载字节和已知总长度。校验成功后才写入目标路径，不覆盖旧文件。 |
| `read_file` | 指定 `path`，可指定字节起点 `offset` 和长度 `length`。默认 `encoding: "utf8"`，每次最多 16 KiB。二进制文件用 `"base64"`，每次最多 64 KiB。按 `next_offset` 续读到 `eof`。 |
| `write_file` | 指定 `path`、`data` 和可选的 `encoding`。每块解码后最多 64 KiB。首块默认新建文件，替换已有文件需要显式传 `overwrite: true`。后续块的 `offset` 必须等于当前文件长度，按响应的 `next_offset` 续传。 |
| `manage_file` | 指定 `path` 和 `action`。用 `mkdir` 新建目录，用 `move` 和 `destination` 在同一文件系统中移动或改名，目标不能已存在。用 `delete` 删除文件或空目录，不递归。 |

目录树、批量读取和精确编辑均支持 `yield_time_ms`。返回 `task_id` 时按后台任务处理。例如预览一次编辑。

```json
{"device":"pc-12345678","path":"settings.txt","dry_run":true,"edits":[{"old_text":"theme=dark","new_text":"theme=light"},{"old_text":"size=12","new_text":"size=14"}]}
```

预览返回行号、替换前后片段和文件摘要。将 `before_sha256` 作为 `expected_sha256`，改为 `dry_run: false` 即可按预览版本写入。默认直接应用。换行符也按原文匹配。写入采用同目录临时文件替换，避免同时用外部编辑器写入同一文件。若回执丢失，先检查文件内容或任务状态。

搜索用 `offset` 和 `limit` 分页，单次最多遍历 10 万项、读取 64 MiB 内容或搜索 10 秒。`partial` 或 `skipped` 表示结果可能不全，请缩小目录重查。

`read_file` 返回 `progress_percent`。`write_file` 每块附上 `total_bytes` 时也会返回进度及 `complete`。分块传输使用原始文件的字节偏移量，每块单独编码和解码。已写入的块立即可见。传大文件时建议先写到新路径，确认内容后再移动。读写仅接受普通文件，末级路径不能是符号链接。若写入回执丢失，先核对文件大小和内容再继续。

### 请求本机管理员协助（Windows）

`request_admin_pwsh` 接收 `device` 和自定义 `command` 文本，要求设备已授权控制且正在使用 Windows 被控端交互界面。请求会显示在实时活动中。返回 `local_action_required` 和 `executed: false` 仅表示提示已送达。请明确提醒用户在被控电脑上手动处理 UAC。

1. 在被控端的「实时活动」选中「管理员请求」，切到「概览」，在两分钟内按 **A**。逐行模式不支持快捷审核。
2. 阅读本机确认框中的完整命令。只有明确选择「是」并通过系统的 UAC 验证后才会自动执行一次。拒绝、取消、超时后不会重试。每条命令最多 1500 字符、16 行，无法完整显示或需要脱敏的命令将被拒绝。
3. 优先使用全机安装的 PowerShell 7，否则使用系统 Windows PowerShell。窗口独立运行，不开放远程输入，不回传输出。提交成功不代表执行成功，请在本机核实结果。

### 压缩命令输出

`read_task_output` 省略 `mode` 默认沿用 `raw`，可读取原始分流输出或结构化任务的 `result`。以下四个视图仅适用于命令输出，合并标准输出和错误流，移除 ANSI 控制序列，折叠相邻重复行。用 `lines` 控制最大行组数，默认 40，范围 1 到 200。

| 模式 | 用途 |
| --- | --- |
| `summary` | 统计日志并优先返回疑似错误及上下文，未发现错误时显示末尾最多 5 组。 |
| `errors` | 只返回疑似错误及前后各 `context_lines` 行，默认 2，可设 0 到 5。 |
| `tail` | 查看最近输出，同时统计整个读取范围内的行数、匹配数及疑似错误等。 |
| `fast_tail` | 快速查看最近输出。先从末尾 32 KiB 向前查找，需要时再读取完整范围。省略 `total_lines`、`matched_lines`、`error_lines`、`pass_lines`。需要 v0.2.7 或更高版本的被控端和支持该模式的 Worker。 |

```json
{"device":"pc-12345678","task_id":"11111111111111111111111111111111","mode":"fast_tail","filter":"(?i)epoch|loss","lines":10}
```

`filter` 是 Go 正则，先过滤再压缩。只传过滤条件时自动用 `tail`。压缩模式的读取范围从 `offset` 到当前保留日志末尾，`next_offset` 用于增量读取。每条 `lines` 记录含原始字节偏移 `offset`、文本 `text` 和可选重复次数 `repeat`。可将某行的偏移传给 `raw` 回读原文。每行预览最多 1024 字节，文本总量受 `max_bytes` 限制。`truncated` 表示有截断，`gap` 表示原始缓存已有部分被覆盖。

`error_lines` 和 `pass_lines` 根据日志关键词统计行数，测试结果请以原始报告和退出码为准。

### 直接执行命令

`run_command` 需要 `control: true`，接收 `command`、可选工作目录 `dir` 和 `timeout_seconds`（默认 600 秒，可设 1 到 86400 秒）。Windows 默认使用非交互式 Windows PowerShell，Linux 使用 `/bin/sh`。命令不需要本地预配置。启动后返回 `task_id`，任务在设备上继续运行。

运行交互程序时设置 `interactive: true` 保持标准输入打开。需要伪终端时用 `tty: true`，输出合并到终端流。`write_stdin` 传入 `task_id`、`input_seq`（上次 `last_input` 加 1）和 `chars`，换行需显式传入。也可用 `action: "interrupt"` 发送中断，普通管道用 `action: "eof"` 关闭输入。只等待输出时用 `read_task_output`。启动命令默认立即返回，传正数 `yield_time_ms` 可同时等候首批输出。

`get_task_status` 用任务编号查状态和退出码，省略编号即可查看最近 100 个 MCP 任务。`read_task_output` 区分标准输出和错误，`max_bytes` 可指定每次读取 4 到 8192 字节，按 `next_offset` 续读，`gap` 表示早期输出已被缓存覆盖。`stop_task` 可停止指定的 MCP 任务。任务输出只在本次执行端进程中保留，默认完成后保留约 30 分钟。

`get_task_history` 按最近事件倒序查询跨重启的任务摘要，支持 `offset` 和 `limit`。审计文件位于执行端数据目录的 `mcp-audit.jsonl`，达到 2 MiB 时轮换并保留一个旧文件。仅记录时间、工具名、请求与任务编号、结果状态、错误码、耗时或退出码，不持久化原始参数和输出。异常退出且无完成事件的记录标为 `unknown`。

同一请求编号重复送达不重复执行。写操作在回执丢失时返回 `result_unknown`，不会自动重试。命令启动回执丢失时，先用 `get_task_status` 比对 `request_id`。重新调用会产生新的请求编号。

## 传输约定

ChatGPT 使用 `/mcp`，设备使用带独立令牌的 `/v2/device` WebSocket。设备以 `X-RA-Name`、`X-RA-OS`、`X-RA-Platform`、`X-RA-Arch`、`X-RA-Version` 和 `X-RA-Control: true` 登记。设备请求为 JSON 文本 `{id,tool,arguments}`，回复为 `{id,result}` 或 `{id,error:{code,message}}`。请求和普通响应上限 128 KiB，截图响应上限 2 MiB。单次设备请求处理预算 20 秒，Hub 等待回执 25 秒。命令执行时限独立计算。

## 本地复测

在仓库根目录用 PowerShell 执行。Windows 和 WSL Ubuntu 应分别构建本系统的可执行文件，Linux 下将测试环境变量指向 Linux 二进制文件的绝对路径。

```powershell
go test ./...
go build -o ./.tmp/mcp-test/RemoteAgent.exe ./cmd/remoteagent
$env:RA_MCP_TEST_HOST = (Resolve-Path ./.tmp/mcp-test/RemoteAgent.exe).Path
Set-Location workers
npm ci --ignore-scripts
npm run typecheck
npm test
npm run build
```

测试使用临时目录、测试令牌及本地签发的测试断言。真实进程用例在回环地址运行，查询系统、硬件、磁盘及进程，在两端都验证软件缓存和异步刷新，并直接执行 `hostname`、校验二进制分块传输和文件管理。测试不会改动日常配对目录。默认用模拟图片验证 MCP 图片响应，额外设置 `RA_MCP_TEST_SCREEN=1` 后会在本机回环测试中捕获一次真实桌面，检查 JPEG 格式和尺寸。设置 `RA_LONG_TEST=1` 后运行 `go test -count=1 ./internal/cloud`，可实测 28 秒命令在断线重连后的输出恢复。
