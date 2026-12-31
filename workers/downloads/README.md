# 目标端下载代理

此 Worker 只接受下表所列路径上的 HTTPS GET 和 HEAD 请求。脚本在构建时读取并随 Worker 一起发布，响应为纯文本，不缓存。安装包由边缘节点跟随 GitHub 的发布文件重定向后直接返回。请求参数、任意上游地址、Cookie 和授权头不会传给 GitHub。

| 路径 | 脚本或最新正式版的文件名 |
| --- | --- |
| `/dl/ps` | [install.ps1](install.ps1) · Windows PowerShell 和 pwsh，CMD 调用 PowerShell |
| `/dl/sh` | [install.sh](install.sh) · Linux sh |
| `/dl/win.zip` | `ra-host-windows-amd64.zip` |
| `/dl/win` | `ra-host-windows-amd64.tgz` |
| `/dl/linux` | `ra-host-linux-amd64.tgz` |
| `/dl/updates/latest` | 最新正式版的 `update.json`，含版本、中英文更新说明、包大小与 SHA-256，缓存 60 秒 |
| `/dl/updates/remoteagent-0.2.3-windows-amd64.zip` | 按文件名指定版本和平台，也支持 Linux 与 `remoteagent-cli-` 包，缓存一天 |

Windows 目标端 ZIP 的根目录包含 `ra-host.exe` 和许可文件。两个 TGZ 包已包含 `ra-bin/` 路径。发布新版本时先上传三个压缩包，再设为 Latest。边缘节点会缓存成功的下载，更新可能需要几分钟。

安装脚本将文件解压到临时目录，成功后安装为 `ra-bin`，仅在本机回环地址启动。已存在的安装目录会保留。脚本下载包失败时会尝试 GitHub。脚本本身不可用时，使用[主说明里的备用命令](../../README.md#一行安装并运行目标端)直接从 GitHub 下载。

## 单独部署

下载代理与终端中转分别部署，无需中转令牌。在本目录安装依赖，用已登录的 Cloudflare CLI 发布。将示例域名替换为已由 Cloudflare 代理的主机名。构建时 `RA_DOWNLOAD_DOMAIN` 同时决定下载路由和脚本中的主下载地址。修改脚本后需要重新构建并部署。

```sh
npm ci --ignore-scripts
export RA_DOWNLOAD_DOMAIN=download.example.com
npx cf deploy --dry-run
npx cf deploy
```

在 PowerShell 中用 `$env:RA_DOWNLOAD_DOMAIN = "download.example.com"` 替换 `export` 行。预览时核对 Worker 名称为 `remoteagent-downloads`，仅匹配指定主机的 `/dl/*`。同一主机可通过 [Workers 路由](https://developers.cloudflare.com/workers/configuration/routing/routes/) 在其他路径继续运行原有服务。
