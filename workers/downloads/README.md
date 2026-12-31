# 目标端下载代理

此 Worker 只接受下表所列路径上的 HTTPS GET 和 HEAD 请求。它在边缘跟随 GitHub 的发布文件重定向，直接返回文件。请求参数、任意上游地址、Cookie 和授权头不会传给 GitHub。

| 路径 | 最新正式版的固定文件名 |
| --- | --- |
| `/dl/win.zip` | `ra-host-windows-amd64.zip` |
| `/dl/win` | `ra-host-windows-amd64.tgz` |
| `/dl/linux` | `ra-host-linux-amd64.tgz` |

Windows 目标端 ZIP 的根目录包含 `ra-host.exe` 和许可文件。PowerShell 直接解压到 `ra-bin`。两个 TGZ 包已包含 `ra-bin/` 路径。发布新版本时先上传上表中的全部文件，再设为 Latest。边缘节点会缓存成功的下载，更新可能需要几分钟。备用安装地址可直接访问 GitHub。

## 单独部署

下载代理与终端中转分别部署，无需中转令牌。在本目录安装依赖，用已登录的 Cloudflare CLI 发布。将示例域名替换为已由 Cloudflare 代理的主机名。

```sh
npm ci --ignore-scripts
export RA_DOWNLOAD_DOMAIN=download.example.com
npx cf deploy --dry-run
npx cf deploy
```

在 PowerShell 中用 `$env:RA_DOWNLOAD_DOMAIN = "download.example.com"` 替换 `export` 行。预览时核对 Worker 名称为 `remoteagent-downloads`，仅匹配指定主机的 `/dl/*`。同一主机可通过 [Workers 路由](https://developers.cloudflare.com/workers/configuration/routing/routes/) 在其他路径继续运行原有服务。
