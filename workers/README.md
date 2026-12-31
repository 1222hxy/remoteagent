# RemoteAgent 双端 WebSocket 入口

目标机和主控机都主动连接 `wss://<入口域名>/v2/ws`。目标端为选定的主控机打开等待连接。主控机加入后，两端在 WebSocket 内完成双向 TLS 身份验证。目标端核验设备身份和已保存的配对授权。

Worker 只在两条已经打开的连接间传递二进制消息。它不连接外部源站，不执行命令，也不缓存离线消息。Cloudflare 会看到握手元数据、传输时间和消息长度。

## 配置

| 绑定 | 配置方式 |
| --- | --- |
| `HOST_TOKEN` | Worker Secret，仅目标端和 Worker 持有。 |
| `ACCESS_TOKEN` | Worker Secret，仅主控端和 Worker 持有。 |
| `PAIRS` | `wrangler.jsonc` 中已绑定的 Durable Object 类 `AssistancePair`，按设备对隔离。 |

两个令牌必须不同，各自独立随机生成，长度为 32 到 4096 个字符。建议分别使用 32 字节随机数的十六进制编码。Secret 中只保存令牌本身，省略 `Bearer ` 前缀。不要把令牌写入 URL、版本库、Wrangler 配置或日志。诊断时对整个 Authorization 头脱敏。

配置文件已声明 [Durable Object 迁移](https://developers.cloudflare.com/durable-objects/reference/durable-objects-migrations/)，默认关闭 workers.dev、预览地址和可观测性，未配置公开路由。使用时需为入口配置可信的 HTTPS 域名和两个 Secret。两端连接同一个 Worker。

## 两端使用

主控进程需要一个值等于 `ACCESS_TOKEN` 的环境变量，例如 `RA_BOX_WS`。目标端只设置与 `HOST_TOKEN` 对应的 `RA_WORKERS_HOST_TOKEN`。先在主控运行 `ractl device id`，在目标端通过可信方式核验打印出的完整指纹。下例需要替换示例域名和指纹。

```text
ra-host serve --controller <主控指纹> --workers https://worker.example.com
```

首次配对时，在目标机另开终端运行 `ra-host pair-code`。主控端运行以下命令，按提示粘贴配对码。

```text
ractl device pair build-box --via workers --relay https://worker.example.com --token-env RA_BOX_WS
ractl device info build-box --json
```

配对记录保留到手动撤销。已配对唯一主控时，目标端重启只需 `ra-host serve --workers https://worker.example.com`，无需交互确认。

如需同时支持直连，在目标端启动参数中加入 `--listen 192.168.1.25:8942`，主控端在上述配对参数中加入 `--address 192.168.1.25:8942`。已登记设备用 `ractl route set build-box` 替代 `ractl device pair build-box`，保留同一组网络参数。主控优先使用直连，直连流量不经 Worker。

## 握手和限制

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

使用 Node.js 22.18 或更高版本，在本目录执行以下命令。

```sh
npm ci --ignore-scripts
npm run typecheck
npm test
```

单元测试使用虚构令牌，模拟 Worker 和 Durable Object 的 WebSocket 接口，不访问云账户或部署服务。
