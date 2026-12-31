# RemoteAgent

源码公开（source-available），采用 [MIT + NO CLAUDE 许可证（MITNC-1.0）](LICENSE)。关于 Anthropic 及其关联方的使用限制和独立用户的权利，参见许可证第 2 节。

让主控机上的 Codex 或用户，直接在自己已授权的 Windows 和 Linux 设备上运行命令。目标设备运行一个 Go 程序，选用 SSH 时还需要本机 OpenSSH。命令、交互式终端和最近的输出都由目标端持有，主控 CLI 退出后可以凭编号继续操作。

| 所在位置 | 程序 | 用途 |
| --- | --- | --- |
| 主控机 | `ractl` | 配对、选路、执行命令、接入终端，支持文本、JSON 和 JSONL |
| 目标机 | `ra-host` | 检查已保存的授权，运行任务与 Windows ConPTY 或 Linux PTY，提供八项按需工具 |
| 可选的自托管网关 | `ra-relay` | 匹配两端主动建立的连接，支持 HTTPS 长轮询和受限 SSH 通道 |
| 可选的 Cloudflare 入口 | [workers/](workers/README.md) | 用 TypeScript 和 Durable Objects 匹配两端的 WebSocket |

**配对会授予目标端当前账户的完整 Shell 权限。** 请使用合适的普通账户启动 `ra-host`，只授权可信主控机。程序不会自行提权或安装系统服务。当前版本提供 CLI，不包含 Web 面板、自动巡检和告警。

## 一行安装并运行目标端

在目标机上用普通账户打开空目录，复制对应的一行。默认从 `ra.cocoseek.xyz` 下载，无需直接访问 GitHub，也无需 Go 或管理员权限。

Windows 使用 PowerShell 自带的下载和 ZIP 解压功能，CMD 会调用 Windows PowerShell。无需 `curl.exe` 或 `tar.exe`。Linux 需要 `tar` 和 gzip，下载先用 `curl`，缺少它或下载失败时自动改用 `wget`。

**Windows x64 · CMD**

```bat
powershell.exe -NoProfile -Command "$ErrorActionPreference='Stop'; Invoke-WebRequest https://ra.cocoseek.xyz/dl/win.zip -UseBasicParsing -OutFile ra-host.zip; Import-Module $PSHOME\Modules\Microsoft.PowerShell.Archive; Expand-Archive ra-host.zip ra-bin; .\ra-bin\ra-host.exe serve"
```

**Windows x64 · PowerShell 5.1 或 7（pwsh）**

```powershell
& { $ErrorActionPreference='Stop'; Invoke-WebRequest https://ra.cocoseek.xyz/dl/win.zip -UseBasicParsing -OutFile ra-host.zip; Import-Module $PSHOME\Modules\Microsoft.PowerShell.Archive; Expand-Archive ra-host.zip ra-bin; .\ra-bin\ra-host.exe serve }
```

**Linux x86_64 · sh / Bash**

```sh
(u=https://ra.cocoseek.xyz/dl/linux; command -v curl >/dev/null && curl -fLo ra-host.tgz "$u" || wget -O ra-host.tgz "$u") && tar -xzf ra-host.tgz && ./ra-bin/ra-host serve
```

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

命令下载 `ra-host.zip`（Windows）或 `ra-host.tgz`（Linux），解压到当前目录下的 `ra-bin`，随后在前台启动。首次运行默认监听 `127.0.0.1:8942`，不自动配对，不设置开机自启。按 Ctrl+C 停止。下次进入 `ra-bin`，运行 `.\ra-host.exe serve` 或 `./ra-host serve` 即可。

不能使用命令行下载时，可用浏览器下载 [Windows ZIP](https://ra.cocoseek.xyz/dl/win.zip) 或 [Linux TGZ](https://ra.cocoseek.xyz/dl/linux)，复制到目标机后解压，在程序所在目录启动。

安装完成后可直接从下面第 2 步开始，在 `ra-bin` 目录生成配对码。跨机器连接需要另行[配置内网地址或中转](docs/network.md)。主控端的 `ractl` 在 [GitHub Releases](https://github.com/1222hxy/remoteagent/releases/latest) 的完整 ZIP 包中。

## 三步跑通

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
- [验证记录](docs/validation.md) 区分本机实测、跨系统互通、未验证的部署与系统操作。

## 停止与撤销

在主控机执行 `ractl manager stop` 只关闭本地连接管理进程。下一次调用会按需启动它。目标机上的任务继续运行。

在目标机用 `ra-host peers` 查看授权，用 `ra-host revoke <主控指纹>` 切断该主控的后续访问。在只开启直连的执行端上，已启动的任务可能继续运行。撤销当前中转主控时会同时停止执行端及受管任务。要结束整个执行端和它管理的任务，在目标机运行 `ra-host stop` 或在前台按 Ctrl+C。主控机的 `ractl device remove build-box` 只删除本地登记。

## 从源码构建

使用 Go 1.26。三个 Go 程序独立运行，无需 Node.js 或 Python。已有源码时，直接从仓库根目录执行构建和测试命令。

```sh
git clone https://github.com/1222hxy/remoteagent.git
cd remoteagent
go build -o ./bin/ ./cmd/...
go test ./...
go test -tags smoke -count=1 -run TestCLI ./tests/integration
```

`go run ./scripts/release.go -out dist/0.2.1` 生成 Windows 和 Linux 的 AMD64 目标端 TGZ 包、Windows 目标端 ZIP 包、完整 ZIP 包、独立的 Workers 源码包及 `dist/0.2.1/SHA256SUMS`。只在开发或部署 Worker 时需要它的工具链，参见 [Workers 说明](workers/README.md)。
