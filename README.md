# RemoteAgent

源码公开（source-available），采用 [MIT + NO CLAUDE 许可证（MITNC-1.0）](LICENSE)。关于 Anthropic 及其关联方的使用限制和独立用户的权利，参见许可证第 2 节。

RemoteAgent 让你通过交互式终端、命令行或 ChatGPT 操作已授权的 Windows 和 Linux 设备。任务、交互式终端和最近的输出都保留在目标机上，主控端退出后可以凭编号继续操作。

[单文件版快速上手](#一个程序两种角色) · [接入 ChatGPT](#在-chatgpt-中使用) · [CLI 手册](docs/cli.md) · [自建云端入口](workers/README.md) · [从源码构建](#从源码构建)

| 所在位置 | 程序 | 用途 |
| --- | --- | --- |
| 主控机 | `RemoteAgent` → 主控端 | 配对、选路、执行命令、接入终端，提供交互式 TUI 和文本、JSON、JSONL 输出 |
| 目标机 | `RemoteAgent` → 被控端 | 检查已保存的授权，运行任务与 Windows ConPTY 或 Linux PTY，提供八项按需工具 |
| 可选的自托管网关 | `ra-relay` | 匹配两端主动建立的连接，支持 HTTPS 长轮询和受限 SSH 通道 |
| 可选的 Cloudflare 入口 | [workers/](workers/README.md) | 中转两端的 WebSocket，也可为 ChatGPT 提供远程 MCP 工具 |

**配对会授予目标端当前账户的完整 Shell 权限。** 请使用普通账户启动被控端，只授权可信的主控机和云端入口。程序不会自行提权或安装系统服务。

## 一个程序，两种角色

在两台电脑上分别打开同一个 `RemoteAgent.exe`。Linux 运行 `./remoteagent`。每次启动先选角色，默认不会开始监听。

### 使用自己的云端设备

1. 在已授权的 ChatGPT 中发送「@RemoteAgent 生成配对码」。第一台电脑按 **5**，在 3 分钟内输入六位登录码。第二台电脑再申请一个新码。每个码只能用一次，生成新码会替换旧码。此前已通过内置 MCP 短码绑定的电脑可以直接复用。
2. 被控电脑按 **2 → 1** 进入自动连接。主控电脑按 **1**，选择等待中的电脑。列表自动刷新，也可以选「输入连接码」，填写被控窗口显示的六位数字。
3. 核对两边的校验串。一致且信任这台主控时，在被控窗口按 **2** 授权。下次被控电脑按 **2 → 1**，主控按 **1** 选已配对设备。连接后用 `/route` 查看线路和延迟。

连接后的输入框执行远端 Shell 命令。可输入 `hostname` 验证，也可在全屏模式下空行回车打开操作菜单。顶部显示当前通道和延迟，断开后用 `/info` 重试。Ctrl+C 清空输入或停止本地等待，远端任务可能继续运行。空行按 Esc 返回设备列表。

同一台电脑可以开两个窗口测试。只需登录一次，在被控窗口按 **2 → 1**，另一个窗口按 **1** 选「本机测试」。同机授权也会保存为默认主控。

默认先走同网段局域网，无法直连时尝试自有 Worker 和甲骨文 HTTPS 中转。中转都要求设备登录。云端中转只转发加密连接，首次授权后按设备对保存凭据。每台被控电脑同时只为一台默认主控提供自动中转。更换主控请用 **2 → 4 → 1**，旧主控的本地授权需单独撤销。

### 只用局域网

无需登录。被控电脑按 **2 → 2**，选择局域网地址，生成一次性完整配对码。主控电脑按 **1**，选择「手动连接」→「局域网直连」，输入地址、别名和完整配对码，核对指纹后确认。只在本机测试时选择 `127.0.0.1`。

**2 → 3** 开启 ChatGPT MCP 完全控制。**2 → 4** 管理高级连接、自建入口和保存的连接。首页 **3** 切换语言，**4** 打开更新中心。停止被控端会结束受管任务和会话。详见[交互式控制台](docs/cli.md#交互式控制台)。

## 下载单文件版

[官网](https://ra.cocoseek.xyz/) · [Windows x64](https://ra.cocoseek.xyz/dl/RemoteAgent.exe) · [Linux x86_64](https://ra.cocoseek.xyz/dl/remoteagent) · [SHA256SUMS](https://github.com/1222hxy/remoteagent/releases/latest/download/SHA256SUMS)

每台电脑只需下载对应系统的一个程序。也可以在空目录运行以下命令。

**Windows PowerShell**

```powershell
Invoke-WebRequest https://ra.cocoseek.xyz/dl/RemoteAgent.exe -OutFile RemoteAgent.exe
```

**Windows CMD**

```bat
curl.exe -fLo RemoteAgent.exe https://ra.cocoseek.xyz/dl/RemoteAgent.exe
```

**Linux**

```sh
curl -fLo remoteagent https://ra.cocoseek.xyz/dl/remoteagent && chmod +x remoteagent
```

双击 `RemoteAgent.exe` 或运行 `./remoteagent`。命令行示例中的 `remoteagent` 代表同一个程序，主控命令直接运行，被控命令使用 `host` 子命令。可选的独立中转网关供自建服务使用，从源码构建即可。

## 客户端更新

单文件版启动时和每隔 6 小时在后台检查正式版。首页按 **4** 打开更新中心，查看当前版本、最新版本和更新日志，长日志用 PgUp / PgDn 翻页。按 **1** 下载并安装，按 **2** 切换自动安装，按 **3** 重新检查。自动安装默认关闭，选择会保存到本机。安装成功后重新打开程序生效，当前会话不会自动重启。

从 v0.2.7 起，关闭自动安装会取消正在进行的自动下载，并让排队中的自动安装改为仅检查。手动选择的安装仍会执行。

从 v0.2.3 起，版本信息、更新日志和安装包均经 [ra.cocoseek.xyz](https://ra.cocoseek.xyz/dl/updates/latest) 获取，客户端不直连 GitHub。`RemoteAgent update --check` 只检查更新，`RemoteAgent update` 校验包的 SHA-256、程序标识和架构后安装。环境变量 `RA_AUTO_UPDATE=1` 或 `0` 可强制开启或关闭自动安装。自动更新不会部署云端 Worker。

## 在 ChatGPT 中使用

单文件版内置 `https://ra.cocoseek.xyz/mcp`。如果你信任该入口且已获访问授权，可直接使用短码配对。

1. 在 ChatGPT 中连接 RemoteAgent，完成 Cloudflare Access 登录，发送「@RemoteAgent 生成配对码」。
2. 目标机打开 RemoteAgent，按 **2 → 3**。已登录设备直接连接，未登录时按提示输入六位码。
3. 在被控端面板查看连接状态和实时活动。按 `Tab` 切换详情，`C` 复制脱敏预览，`U` 切换地址显示，`H` 隐藏详情和地址。

使用自建 Worker 时，先配置 Cloudflare Access 和目标端环境变量 `RA_MCP_HOST_TOKEN`。在目标机运行以下命令，或在单文件版中按 **2 → 4 → 7** 手动配置。

```text
remoteagent host serve --mcp https://worker.example.com --name home-pc
```

在 ChatGPT 网页端添加并安装 `https://worker.example.com/mcp`，然后试试「@RemoteAgent 列出在线设备，看看 home-pc 的系统盘还剩多少空间」。启动 MCP 即允许通过 Access 的用户以执行端账户直接运行任意命令、查看截图、管理和传输文件。请只连接受信任的 Worker，并限制 Access 登录账号。离线设备仍显示上次在线时间。详见 [MCP 使用与验收说明](docs/mcp.md) 和 [Worker 部署说明](workers/README.md)。

## 三步跑通 CLI

在下载目录打开终端。以下以 PowerShell 为例，Linux 把 `.\RemoteAgent.exe` 换成 `./remoteagent`。首次可以在同一台电脑上试用。

**1. 在目标机启动执行端**，保持该窗口运行。默认只监听 `127.0.0.1:8942`。

```powershell
.\RemoteAgent.exe host serve
```

**2. 在目标机另开一个终端**，用同一账户生成一次性配对码。通过可信方式将完整码交给主控机操作者。码在 10 分钟内有效，生成新码会使旧码失效。

```powershell
.\RemoteAgent.exe host pair-code
```

**3. 在主控机配对并执行命令**。按提示粘贴完整配对码，输入时不回显。`build-box` 是本地别名。

```powershell
.\RemoteAgent.exe device pair build-box --address 127.0.0.1:8942
.\RemoteAgent.exe device info build-box --json
.\RemoteAgent.exe task run build-box -- hostname
.\RemoteAgent.exe tools capabilities build-box --json
```

核对 `device info` 返回的系统、主机名和指纹。最后两条命令分别返回目标机名称和它能提供的操作。配对持久保存，重启后沿用同一账户和数据目录即可。

配对后，运行 `remoteagent` 选择设备，也可以用 `remoteagent tui build-box` 直接进入。输入 `/` 打开命令菜单，试试 `/system` 查看资源用量。普通输入会作为远端 Shell 命令，按 Enter 直接执行。

**两台电脑在同一内网时**，把下面的示例地址替换为目标机实际的私网 IP。启动后按上面的第 2 步生成配对码。`--advertise` 只用于允许同网段发现，可省略。

```text
remoteagent host serve --listen 192.168.1.25:8942 --advertise
```

在主控机上运行以下命令。组播被拦截时可以直接按地址配对。已在同机配对过同一身份的设备，用 `route set` 更新地址即可。

```text
remoteagent device discover
remoteagent device pair build-box --address 192.168.1.25:8942
remoteagent route status build-box
```

## 直连优先，两端都没有公网 IP 也能用

给同一通道配置 `--address` 和 `--relay`。主控先尝试直接连接目标机，失败后改用双方都能访问的中转。目标机启动后主动连接中转并等待，只有中转需要公网入口。主控检测到直连恢复后自动切回。两条路径操作的是同一批任务和终端。

```text
直连可用      主控机 ──────────────→ 目标机
直连不可用    主控机 ──→ 中转服务器 ←── 目标机
```

内网、SSH、Web API 和 Cloudflare Workers 都支持这两种路径。只用中转时，目标机可完全不监听 TCP 端口。先看[四种通道的参数和两端配置示例](docs/network.md)，根据网络条件选一种即可。

**服务器只需配对一次。** `remoteagent host serve` 不需要交互终端，授权持续到手动撤销。已有唯一配对主控时，保留原数据目录和中转令牌，重启时直接运行 `remoteagent host serve --webapi https://relay.example.com:9845`。如果已配对多个主控，用 `--controller <主控指纹>` 选择一个。

## 给 Codex 使用

先让 Codex 从主控机运行 `remoteagent device info build-box --json` 核对目标。以下示例适用于已安装 Go 的 Linux 目标机，工作目录属于目标机。

```text
remoteagent task start build-box --dir /srv/project --timeout 10m --json -- go build ./...
remoteagent task logs build-box <task_id> --follow --jsonl
remoteagent task status build-box <task_id> --json
```

需要保留 Shell 中的目录和变量时，运行 `remoteagent session open build-box --json`，之后用返回的 `session_id` 调用 `session input`、`session read` 或 `session attach`。交互终端用 Ctrl+] 离开，Ctrl+C 发给目标端的前台程序。

- [CLI 与 Codex 使用手册](docs/cli.md) 包含三种配对方式、按键、续读、退出码和故障处理。
- [网络通道与配置](docs/network.md) 说明自动选路、锁定、弱网恢复与中转前提。
- [八项按需管理工具](docs/tools.md) 列出系统、硬件、磁盘、进程、软件、网络、维护和电源操作。
- [MCP 使用与验收](docs/mcp.md) 介绍设备授权、实时活动面板和排错方法。
- [0.2.1 验证记录](docs/validation.md) 记录此前版本的跨系统互通与部署验证范围。

## 停止与撤销

在主控机执行 `remoteagent manager stop` 只关闭本地连接管理进程。下一次调用会按需启动它。目标机上的任务继续运行。

在目标机用 `remoteagent host peers` 查看授权，用 `remoteagent host revoke <主控指纹>` 切断该主控的后续访问。在只开启直连的执行端上，已启动的任务可能继续运行。撤销当前中转主控时会同时停止执行端及受管任务。要结束整个执行端和它管理的任务，在目标机运行 `remoteagent host stop` 或在前台按 Ctrl+C。主控机的 `remoteagent device remove build-box` 只删除本地登记。

## 从源码构建

使用 Go 1.26，在仓库根目录执行以下命令。

```sh
git clone https://github.com/1222hxy/remoteagent.git
cd remoteagent
go build -o ./bin/ ./cmd/remoteagent
go test ./...
go test -tags smoke -count=1 -run 'TestCLI|TestUnifiedCLI' ./tests/integration
```

`go run ./scripts/release.go -out dist/0.3.0` 生成 Windows 和 Linux AMD64 单文件版、自动更新归档、更新清单、Workers 源码包及 `SHA256SUMS`。只有开发或部署 Worker 时需要 Node.js，参见 [Workers 说明](workers/README.md)。

## 自动构建与发布

推送到 `main` 后，[GitHub Actions](https://github.com/1222hxy/remoteagent/actions/workflows/release.yml) 自动测试 Windows、Linux 和 Worker，并保留构建包 7 天。发布新版本时，在 [version.go](internal/version/version.go) 中递增 `Current`（例如 `0.2.3`），可同时添加 `.github/release-notes/v0.2.3.md` 作为发布说明。未提供说明时由 GitHub 自动生成。

测试通过且版本高于最新正式版时，工作流会为当前 `main` 提交创建标签，上传安装包及校验文件，并设为 Latest。相同或更低的版本只构建。可在 Actions 页面选择 `main` 手动重跑。发布源码包不会部署 Cloudflare Worker。
