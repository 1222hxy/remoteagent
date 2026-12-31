# RemoteAgent 下载代理

仅接受 HTTPS GET 和 HEAD 请求。边缘节点从官方 GitHub Releases 读取文件，不转发用户凭据。以下为公开路径。

| 路径 | 内容 |
| --- | --- |
| `/dl/RemoteAgent.exe` | Windows x64 主控和被控合并版 |
| `/dl/remoteagent` | Linux x86_64 主控和被控合并版 |
| `/dl/updates/latest` | 正式版元数据、更新说明及 SHA-256 摘要 |
| `/dl/updates/remoteagent-0.2.5-windows-amd64.zip` | 客户端更新使用的指定版本归档，平台可换为 linux |

## 单独部署

下载代理与终端中转分别部署，无需中转令牌。在本目录安装依赖，用已登录的 Cloudflare CLI 发布。将示例域名替换为已由 Cloudflare 代理的主机名。使用 `RA_DOWNLOAD_DOMAIN` 指定域名。修改脚本后需要重新构建并部署。

```sh
npm ci --ignore-scripts
export RA_DOWNLOAD_DOMAIN=download.example.com
npx cf deploy --dry-run
npx cf deploy
```

在 PowerShell 中用 `$env:RA_DOWNLOAD_DOMAIN = "download.example.com"` 替换 `export` 行。预览时核对 Worker 名称为 `remoteagent-downloads`，仅匹配指定主机的 `/dl/*`。同一主机可通过 [Workers 路由](https://developers.cloudflare.com/workers/configuration/routing/routes/) 在其他路径继续运行原有服务。
