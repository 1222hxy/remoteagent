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

1. **被控电脑按 2 → 1**，选择局域网地址，再选「生成一次性配对码」。记下界面中的地址和端口，保持窗口打开。只在同机测试时选择 `127.0.0.1`。
2. **主控电脑按 1**，输入 `/pair`，选择「局域网直连」，依次填写被控端地址、设备别名和完整配对码。核对指纹后确认。之后直接从列表选择设备。
3. 主控端输入 `/back` 可切换角色。被控端选择「停止被控端并返回」会结束受管任务和会话。首页按 `3` 可选 English 或旧版 Windows 兼容模式，语言偏好会自动保存。

跨网络使用时先准备好[云端入口](workers/README.md)。被控电脑按 **2 → 2** 选 Cloudflare Workers 中转，按 **2 → 3** 输入 ChatGPT 生成的 6 位授权码并[自动连接 MCP](docs/mcp.md)，按 **2 → 4** 配置直连优先和中转备用。保存连接后下次按 **2 → 6** 复用。主控端输入 `/` 可以从菜单选取指纹、配对与通道设置。详见[交互式控制台](docs/cli.md#交互式控制台)。

命令行示例沿用兼容包 `remoteagent-cli-*.zip` 中的命令名。使用单文件版时，将 `ractl` 换成 `RemoteAgent`，将 `ra-host` 换成 `RemoteAgent host`。

## 一行安装并运行目标端

在目标机上用普通账户打开一个空目录，复制对应的一行。命令会下载并执行安装脚本，可先查看 [Windows 脚本](workers/downloads/install.ps1) 或 [Linux 脚本](workers/downloads/install.sh)。

**Windows x64 · PowerShell 5.1 或 7（pwsh）**

```powershell
Invoke-RestMethod https://ra.cocoseek.xyz/dl/ps | Invoke-Expression
```

**Windows x64 · CMD**

```bat
powershell.exe -Command "Invoke-RestMethod https://ra.cocoseek.xyz/dl/ps | Invoke-Expression"
```

**Linux x86_64 · 使用 curl**

```sh
curl -fsS https://ra.cocoseek.xyz/dl/sh | sh
```

**Linux x86_64 · 没有 curl 时使用 wget**

```sh
wget -O- https://ra.cocoseek.xyz/dl/sh | sh
```

程序安装到当前目录的 `ra-bin`，随即在前台运行，仅监听 `127.0.0.1:8942`。按 Ctrl+C 停止。不会自动配对或设置开机自启，也不会覆盖已有的 `ra-bin`。再次启动时，进入 `ra-bin` 并运行 `.\ra-host.exe serve` 或 `./ra-host serve`。

Windows 无需 curl 或 tar。Linux 需要 tar、gzip 和上述任一下载工具。脚本优先从 `ra.cocoseek.xyz` 下载安装包，下载失败时会尝试 GitHub Releases。

<details>
<summary>备用安装命令 · 直接从 GitHub Releases 下载</summary>

**Windows x64 · CMD**

```bat
powershell.exe -NoProfile -Command "$ErrorActionPreference='Stop'; Invoke-WebRequest https://github.com/1222hxy/remoteagent/releases/latest/download/ra-host-windows-amd64.zip -UseBasicParsing -OutFile ra-host.zip; Import-Module $PSHOME\Modules\Microsoft.PowerShell.Archive; Expand-Archive ra-host.zip ra-bin; .\ra-bin\ra-host.exe serve"
```

**Windows x64 · PowerShell 5.1 或 7（pwsh）**

```powershell
& { $ErrorActionPreference='Stop'; Invoke-WebRequest https://github.com/1222hxy/remoteagent/releases/latest/download/ra-host-windows-amd64.zip -UseBasicParsing -OutFile ra-host.zip; Import-Module $PSHOME\Modules\Microsoft.PowerShell.Archive; Expand-Archive ra-host.zip ra-bin; .\ra-bin\ra-host.exe serve }
```

**Linux x86_64 · sh / Bash**

```sh
(u=https://github.com/1222hxy/remoteagent/releases/latest/download/ra-host-linux-amd64.tgz; command -v curl >/dev/null && curl -fLo ra-host.tgz "$u" || wget -O ra-host.tgz "$u") && tar -xzf ra-host.tgz && ./ra-bin/ra-host serve
```

</details>

不能使用命令行下载时，可用浏览器下载 [Windows ZIP](https://ra.cocoseek.xyz/dl/win.zip) 或 [Linux TGZ](https://ra.cocoseek.xyz/dl/linux)，复制到目标机后解压，在程序所在目录启动。

安装完成后可直接从下面第 2 步开始，在 `ra-bin` 目录生成配对码。跨机器连接需要另行[配置内网地址或中转](docs/network.md)。主控端可使用单文件版或 [GitHub Releases](https://github.com/1222hxy/remoteagent/releases/latest) 的 CLI 兼容包。

## 客户端更新

单文件版启动时和每隔 6 小时在后台检查正式版。首页按 **4** 打开更新中心，查看当前版本、最新版本和更新日志，长日志用 PgUp / PgDn 翻页。按 **1** 下载并安装，按 **2** 切换自动安装，按 **3** 重新检查。自动安装默认关闭，选择会保存到本机。安装成功后重新打开程序生效，当前会话不会自动重启。

从 v0.2.3 起，版本信息、更新日志和安装包均经 [ra.cocoseek.xyz](https://ra.cocoseek.xyz/dl/updates/latest) 获取，客户端不直连 GitHub。`RemoteAgent update --check` 只检查更新，`RemoteAgent update` 校验包的 SHA-256、程序标识和架构后安装。`ra-host` 和 `ractl` 也支持这两个命令。环境变量 `RA_AUTO_UPDATE=1` 或 `0` 可强制开启或关闭自动安装。自动更新不会部署云端 Worker。

## 在 ChatGPT 中使用

单文件版内置 `https://ra.cocoseek.xyz/mcp`。如果你信任该入口且已获访问授权，可直接使用短码配对。

1. 在 ChatGPT 中连接 RemoteAgent，完成 Cloudflare Access 登录，发送「@RemoteAgent 生成配对码」。
2. 目标机打开 RemoteAgent，按 **2 → 3**，在 3 分钟内输入一次性 6 位码。再次进入时会自动重连。
3. 在被控端面板查看连接状态和实时活动。按 `Tab` 切换详情，`C` 复制脱敏预览，`U` 切换地址显示，`H` 隐藏详情和地址。

使用自建 Worker 时，先配置 Cloudflare Access 和目标端环境变量 `RA_MCP_HOST_TOKEN`。在目标机运行以下命令，或在单文件版中按 **2 → 7** 手动配置。

```text
ra-host serve --mcp https://worker.example.com --name home-pc
```

在 ChatGPT 网页端添加并安装 `https://worker.example.com/mcp`，然后试试「@RemoteAgent 列出在线设备，看看 home-pc 的系统盘还剩多少空间」。启动 MCP 即允许通过 Access 的用户以执行端账户直接运行任意命令、查看截图、管理和传输文件。请只连接受信任的 Worker，并限制 Access 登录账号。离线设备仍显示上次在线时间。详见 [MCP 使用与验收说明](docs/mcp.md) 和 [Worker 部署说明](workers/README.md)。

## 三步跑通 CLI

解压与系统匹配的压缩包，在解压目录打开终端。第一次可以在同一台电脑上试用。以下以 PowerShell 为例，Linux 把 `.\ra-host.exe` 和 `.\ractl.exe` 分别换成 `./ra-host` 和 `./ractl`。程序已加入 PATH 时可直接用命令名。

**1. 在目标机启动执行端**，保持该窗口运行。默认只监听 `127.0.0.1:8942`。

```powershell
.\ra-host.exe serve
```

**2. 在目标机另开一个终端**，用同一账户生成一次性配对码。通过可信方式将完整码交给主控机操作者。码在 10 分钟内有效，生成新码会使旧码失效。

```powershell
.\ra-host.exe pair-code
```

**3. 在主控机配对并执行命令**。按提示粘贴完整配对码，输入时不回显。`build-box` 是本地别名。

```powershell
.\ractl.exe device pair build-box --address 127.0.0.1:8942
.\ractl.exe device info build-box --json
.\ractl.exe task run build-box -- hostname
.\ractl.exe tools capabilities build-box --json
```

核对 `device info` 返回的系统、主机名和指纹。最后两条命令分别返回目标机名称和它能提供的操作。配对持久保存，重启后沿用同一账户和数据目录即可。

配对后，运行 `ractl` 选择设备，也可以用 `ractl tui build-box` 直接进入。输入 `/` 打开命令菜单，试试 `/system` 查看资源用量。普通输入会作为远端 Shell 命令，按 Enter 直接执行。

**两台电脑在同一内网时**，把下面的示例地址替换为目标机实际的私网 IP。启动后按上面的第 2 步生成配对码。`--advertise` 只用于允许同网段发现，可省略。

```text
ra-host serve --listen 192.168.1.25:8942 --advertise
```

在主控机上运行以下命令。组播被拦截时可以直接按地址配对。已在同机配对过同一身份的设备，用 `route set` 更新地址即可。

```text
ractl device discover
ractl device pair build-box --address 192.168.1.25:8942
ractl route status build-box
```

## 直连优先，两端都没有公网 IP 也能用

给同一通道配置 `--address` 和 `--relay`。主控先尝试直接连接目标机，失败后改用双方都能访问的中转。目标机启动后主动连接中转并等待，只有中转需要公网入口。主控检测到直连恢复后自动切回。两条路径操作的是同一批任务和终端。

```text
直连可用      主控机 ──────────────→ 目标机
直连不可用    主控机 ──→ 中转服务器 ←── 目标机
```

内网、SSH、Web API 和 Cloudflare Workers 都支持这两种路径。只用中转时，目标机可完全不监听 TCP 端口。先看[四种通道的参数和两端配置示例](docs/network.md)，根据网络条件选一种即可。

**服务器只需配对一次。** `ra-host serve` 不需要交互终端，授权持续到手动撤销。已有唯一配对主控时，保留原数据目录和中转令牌，重启时直接运行 `ra-host serve --webapi https://relay.example.com:9845`。如果已配对多个主控，用 `--controller <主控指纹>` 选择一个。

## 给 Codex 使用

先让 Codex 从主控机运行 `ractl device info build-box --json` 核对目标。以下示例适用于已安装 Go 的 Linux 目标机，工作目录属于目标机。

```text
ractl task start build-box --dir /srv/project --timeout 10m --json -- go build ./...
ractl task logs build-box <task_id> --follow --jsonl
ractl task status build-box <task_id> --json
```

需要保留 Shell 中的目录和变量时，运行 `ractl session open build-box --json`，之后用返回的 `session_id` 调用 `session input`、`session read` 或 `session attach`。交互终端用 Ctrl+] 离开，Ctrl+C 发给目标端的前台程序。

- [CLI 与 Codex 使用手册](docs/cli.md) 包含三种配对方式、按键、续读、退出码和故障处理。
- [网络通道与配置](docs/network.md) 说明自动选路、锁定、弱网恢复与中转前提。
- [八项按需管理工具](docs/tools.md) 列出系统、硬件、磁盘、进程、软件、网络、维护和电源操作。
- [MCP 使用与验收](docs/mcp.md) 介绍设备授权、实时活动面板和排错方法。
- [0.2.1 验证记录](docs/validation.md) 记录此前版本的跨系统互通与部署验证范围。

## 停止与撤销

在主控机执行 `ractl manager stop` 只关闭本地连接管理进程。下一次调用会按需启动它。目标机上的任务继续运行。

在目标机用 `ra-host peers` 查看授权，用 `ra-host revoke <主控指纹>` 切断该主控的后续访问。在只开启直连的执行端上，已启动的任务可能继续运行。撤销当前中转主控时会同时停止执行端及受管任务。要结束整个执行端和它管理的任务，在目标机运行 `ra-host stop` 或在前台按 Ctrl+C。主控机的 `ractl device remove build-box` 只删除本地登记。

## 从源码构建

使用 Go 1.26。只需单文件版时，在仓库根目录运行 `go build -o ./bin/ ./cmd/remoteagent`。下面的命令会同时构建单文件版和独立 CLI，并运行测试。

```sh
git clone https://github.com/1222hxy/remoteagent.git
cd remoteagent
go build -o ./bin/ ./cmd/...
go test ./...
go test -tags smoke -count=1 -run 'TestCLI|TestUnifiedCLI' ./tests/integration
```

`go run ./scripts/release.go -out dist/0.2.2` 生成 Windows 和 Linux AMD64 单文件版、CLI 兼容包、独立目标端安装包、Workers 源码包及 `SHA256SUMS`。只有开发或部署 Worker 时需要 Node.js，参见 [Workers 说明](workers/README.md)。

## 自动构建与发布

推送到 `main` 后，[GitHub Actions](https://github.com/1222hxy/remoteagent/actions/workflows/release.yml) 自动测试 Windows、Linux 和 Worker，并保留构建包 7 天。发布新版本时，在 [version.go](internal/version/version.go) 中递增 `Current`（例如 `0.2.3`），可同时添加 `.github/release-notes/v0.2.3.md` 作为发布说明。未提供说明时由 GitHub 自动生成。

测试通过且版本高于最新正式版时，工作流会为当前 `main` 提交创建标签，上传安装包及校验文件，并设为 Latest。相同或更低的版本只构建。可在 Actions 页面选择 `main` 手动重跑。发布源码包不会部署 Cloudflare Worker。
