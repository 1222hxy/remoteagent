# RemoteAgent Cloudflare Worker

目标机和主控机都主动连接 `wss://<入口域名>/v2/ws`。目标端为选定的主控机打开等待连接。主控机加入后，两端在 WebSocket 内完成双向 TLS 身份验证。目标端核验设备身份和已保存的配对授权。

在原有 `/v2/ws` 中转通道，Worker 只在两条已经打开的连接间传递二进制消息。Cloudflare 会看到握手元数据、传输时间和消息长度。可选的 ChatGPT MCP 入口使用独立的设备连接。启用后，Worker 和 ChatGPT 会处理所调用工具的返回数据。

## v0.3 设备登录与第二条中转

`/mcp` 通过 Access 校验用户。现有 `create_pairing_code` 生成一次性登录码，电脑通过 `/v2/pair` 兑换。每台电脑持有独立设备密钥，服务器保存摘要。主控端和被控端可复用同一台电脑已有的 MCP 登录记录。此部署使用单个私人空间，须限制 Access 登录范围。启动 MCP 才开放 ChatGPT 控制。

`/v3/pair/*` 校验双方的登录身份。目标机建立三分钟邀请，主控可以从待连接列表选择或输入目标机连接码。被控端核对校验串并确认后启用该设备对的中转。每个角色和入口的凭据独立。主控和被控端继续使用双向 TLS 验证端点。`list_devices` 的 `signed_in_devices` 包括所有已登录设备，`revoke_pairing` 同时撤销设备登录和关联中转。云端撤销不影响手动局域网配对。

`deployment.local.json` 可加 `"ownerOnly": true` 禁用共享角色令牌直接登录 WebSocket。内置域名自动启用此设置。以下旧版手动令牌说明适用于单独的自建入口。

选用第二条中转时，在本地部署配置增加 `"oracleURL": "https://relay.example.com/remoteagent"`，并增加独立的 Worker Secret `ORACLE_KEY`。用 32 个随机字节的十六进制编码。将同一值配置为中转服务器的 `RA_TICKET_KEY`，将 `RA_AUTH_ORIGIN` 设置为签发凭据的 Worker HTTPS 根地址，不带结尾斜杠。签名密钥只在服务器保存。

1. 为服务器架构构建 `./cmd/ra-relay`。在 Linux 将程序安装到 `/usr/local/lib/remoteagent/ra-relay`，将上述两个变量写入仅 root 可读的 `/etc/remoteagent-relay/relay.env`。可参考仓库 `examples/remoteagent-relay.service`。
2. 在自己的 HTTPS 站点包含 `examples/remoteagent-relay.nginx`。只代理 `POST /remoteagent/v2/link` 到回环地址。检查配置后重载服务。
3. 服务器每 10 秒向 `/v3/relay/rooms` 请求已授权连接编号，校验角色签名后仍要求编号有效。撤销时释放等待和活动连接，快照连续 90 秒未更新时停止放行。客户端通过 `route status` 检查三条路径。

## 配置

| 绑定 | 配置方式 |
| --- | --- |
| `HOST_TOKEN` | Worker Secret，仅目标端和 Worker 持有。 |
| `ACCESS_TOKEN` | Worker Secret，仅主控端和 Worker 持有。 |
| `PAIRS` | `cloudflare.config.ts` 中已绑定的 Durable Object 类 `AssistancePair`，按设备对隔离。 |
| `DEVICES` | 已绑定的 Durable Object 类 `DeviceHub`，管理个人部署的在线设备。 |
| `MCP_HOST_TOKEN` | 启用 MCP 时增加的独立 Worker Secret，设备端对应 `RA_MCP_HOST_TOKEN`。 |
| `ACCESS_TEAM`、`ACCESS_AUD` | 启用 MCP 时从部署配置读取的 Cloudflare Access 团队名和应用 AUD。 |

各个令牌必须不同，各自独立随机生成，长度为 32 到 4096 个字符。建议分别使用 32 字节随机数的十六进制编码。Secret 中只保存令牌本身，省略 `Bearer ` 前缀。不要把令牌写入 URL、版本库、项目配置或日志。诊断时对整个 Authorization 头脱敏。

## 使用 Cloudflare 官方 CLI 部署

在本目录安装依赖并完成文末的本地验证。项目使用 [Cloudflare CLI](https://developers.cloudflare.com/cf/get-started/) 和 [cloudflare.config.ts](https://developers.cloudflare.com/cf/projects/cloudflare-config/)，构建时由 `cf` 调用项目锁定的 Wrangler。配置声明了 SQLite Durable Object，并关闭了 workers.dev、预览地址和可观测性。

先用 `npx cf auth list` 核对账号。在本目录新建 `deployment.local.json`，填入该账号下可用的[自定义域名](https://developers.cloudflare.com/workers/configuration/routing/custom-domains/)。只写主机名，省略协议和路径。

```json
{"domain":"worker.example.com"}
```

环境变量 `RA_WORKER_DOMAIN` 优先于本地文件。仓库和发布包都不包含本地文件。每次从新目录部署前请核对域名，未配置域名时项目没有公开入口。

首次发布时，在仓库外创建仅当前用户可读的临时 JSON 文件，顶层的 `ACCESS_TOKEN` 和 `HOST_TOKEN` 分别填入两个令牌。把下方的 `PROFILE` 换成实际配置名并替换文件路径。先预览变更，确认目标账号、Worker 名称和域名正确后再发布。

```sh
npx cf deploy --dry-run --profile PROFILE
npx cf deploy --profile PROFILE --secrets-file PATH_TO_PRIVATE_JSON
npx cf workers secrets list --worker remoteagent-ws-entry --profile PROFILE
```

确认两个 Secret 已生效后，分别保管两端所需的令牌，删除临时合并文件。两端都填写同一个 HTTPS 根地址，程序会自动连接 `/v2/ws`。浏览器直接访问根路径显示项目介绍和单文件下载入口，普通 HTTPS 请求访问 `/v2/ws` 返回 426。

## 开启 ChatGPT MCP

仅使用原有中转时保持原配置即可。个人使用的 MCP 和中转可以共用一个域名。以下设置使用与 Worker 相同 Cloudflare 账号下的 Zero Trust 组织。

1. 在 Cloudflare Access 为 `worker.example.com/mcp` 创建自托管应用，允许自己的登录邮箱，按 [Managed OAuth 指南](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/managed-oauth/) 开启 Managed OAuth 和动态客户端注册。应用路径只选 `/mcp`，否则设备和原有主控的 WebSocket 握手可能被登录页面拦截。
2. 在注册设置允许 ChatGPT 的回调，按 [OpenAI 的认证说明](https://developers.openai.com/plugins/build/auth) 使用实际显示的回调地址。可能是 `https://chatgpt.com/connector_platform_oauth_redirect` 或 `https://chatgpt.com/connector/oauth/<callback_id>`。后者填实际编号。
3. 将应用的 Audience (AUD) 和团队名加入 `deployment.local.json`。如果团队域名为 `my-team.cloudflareaccess.com`，只填写 `my-team`。环境变量 `RA_ACCESS_TEAM` 和 `RA_ACCESS_AUD` 优先。

```json
{"domain":"worker.example.com","accessTeam":"my-team","accessAud":"替换为应用 AUD"}
```

4. 将 `MCP_HOST_TOKEN` 加入上述临时 Secrets JSON，保留原有两个令牌，重新构建、预览并部署。确认保留 `AssistancePair` 并添加了 SQLite 类 `DeviceHub`。MCP 两项配置缺失或令牌无效时，新入口返回 503。
5. 目标机设置 `RA_MCP_HOST_TOKEN` 后运行 `remoteagent host serve --mcp https://worker.example.com --name home-pc`。看到「MCP 设备 home-pc 已连接」后，在 [ChatGPT 插件](https://chatgpt.com/plugins) 里选择添加自定义 MCP 服务器，填写 `https://worker.example.com/mcp`，选择 OAuth，使用动态客户端注册，授权并安装。参考 [官方接入说明](https://developers.openai.com/api/docs/guides/custom-mcp-server)。
6. 在新聊天用 `@RemoteAgent` 查询设备。若跳出登录页或无法发现工具，先检查 Access 对未登录的 MCP 请求是否返回带 `WWW-Authenticate` 的 401，以及应用 AUD 与团队名是否正确。设备 401 表示设备令牌不匹配，409 表示设备名已占用。

启动 MCP 即启用完全控制，请先限制 Access 仅允许可信账号。该模式允许直接执行任意命令、截图、读写和传输文件，权限与目标机的执行端账户相同。升级时同步更新 Worker 和执行端，并刷新 MCP 工具列表。`DeviceHub` 在 SQLite 中保留最多 256 个设备别名的状态信息，断线后可查看最后在线时间。截图、文件和命令输出会经 Worker 返回，设备表不保存这些内容。完整使用说明见源码仓库或 Worker 压缩包中的 `docs/mcp.md`。

## 原有中转的两端使用

主控进程需要一个值等于 `ACCESS_TOKEN` 的环境变量，例如 `RA_BOX_WS`。目标端只设置与 `HOST_TOKEN` 对应的 `RA_WORKERS_HOST_TOKEN`。先在主控运行 `remoteagent device id`，在目标端通过可信方式核验打印出的完整指纹。下例需要替换示例域名和指纹。

```text
remoteagent host serve --controller <主控指纹> --workers https://worker.example.com
```

首次配对时，在目标机另开终端运行 `remoteagent host pair-code`。主控端运行以下命令，按提示粘贴配对码。

```text
remoteagent device pair build-box --via workers --relay https://worker.example.com --token-env RA_BOX_WS
remoteagent device info build-box --json
```

配对记录保留到手动撤销。已配对唯一主控时，目标端重启只需 `remoteagent host serve --workers https://worker.example.com`，无需交互确认。

如需同时支持直连，在目标端启动参数中加入 `--listen 192.168.1.25:8942`，主控端在上述配对参数中加入 `--address 192.168.1.25:8942`。已登记设备用 `remoteagent route set build-box` 替代 `remoteagent device pair build-box`，保留同一组网络参数。主控优先使用直连，直连流量不经 Worker。

## 原有中转的握手和限制

仅接受 HTTPS 上的 `GET /v2/ws` 和 `Upgrade: websocket`，不允许查询参数。两端均发送以下请求头。

| 请求头 | 目标端 | 主控端 |
| --- | --- | --- |
| `X-RA-Role` | `host` | `controller` |
| `Authorization` | `Bearer <HOST_TOKEN>` | `Bearer <ACCESS_TOKEN>` |
| `X-RA-Pair` | 两台设备的公开指纹共同生成的索引 | 与目标端相同的 64 个小写十六进制字符 |

索引用于选择同一个对象，不能替代设备认证。入口用 [timingSafeEqual](https://developers.cloudflare.com/workers/examples/protect-against-timing-attacks/) 验证角色令牌。角色或索引格式错误返回 400，令牌不匹配返回 401。没有空闲的目标端连接、容量已满或配置不完整时返回 503。

每个设备对最多有 16 条目标端连接，包含等待中的连接。每条只匹配一次。匹配成功后，Worker 向目标端发送一条文本消息 `ready`。此后只允许双向二进制消息，每条最多 64 KiB。文字消息、消息过大、严重积压或一端断开都会关闭这组连接，其他组仍可继续使用。

Worker 使用 [WebSocket 休眠 API](https://developers.cloudflare.com/durable-objects/best-practices/websockets/) 将匹配状态附在连接上。连接断开后不能恢复原有字节流，后续配对需要目标端重新提供等待连接。

## 本地验证

使用 Node.js 22.19 或更高版本，在本目录执行以下命令。

```sh
npm ci --ignore-scripts
npm run typecheck
npm test
npm run build
```

测试在回环地址运行 workerd，使用临时签名和模拟的 Access 公钥端点，不访问云账户。设置环境变量 `RA_MCP_TEST_HOST` 为本机 `RemoteAgent` 单文件程序的绝对路径，再执行 `npm test`，可同时验证真实设备进程、系统指标、命令输出和分块文件传输。未设置时仅跳过该项。
