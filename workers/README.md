# RemoteAgent WebSocket 入口

客户端通过 `wss://<入口域名>/v1/ws` 连接，在握手时发送 `Authorization: Bearer <ACCESS_TOKEN>`。入口只接受 HTTPS 上的 GET 和 WebSocket 升级请求，拒绝其他路径及查询字符串。Wrangler 配置默认关闭 workers.dev 和预览地址，未配置公开路由。

## 配置

| 绑定 | 用途 |
| --- | --- |
| `ORIGIN_URL` | 管理员配置的 HTTPS 源站，如 `https://origin.example.com:8443`。只填协议、主机和可选端口，不带尾部斜杠、用户信息、路径、查询或片段。 |
| `ACCESS_TOKEN` | 客户端与入口共享的 Secret。 |
| `ORIGIN_TOKEN` | 入口与 Go 上游共享的另一个 Secret。客户端无须持有这个值。 |

两个令牌各自独立随机生成，至少 32 个字符，建议用 32 字节随机数的十六进制编码。只保存令牌本身，省略 `Bearer ` 前缀。不要把令牌放进 URL、Wrangler 配置、版本库或日志。诊断时也应对整个 Authorization 头脱敏。

入口使用 [Workers 的 timingSafeEqual](https://developers.cloudflare.com/workers/examples/protect-against-timing-attacks/) 验证客户端令牌，重新构造请求头，用上游令牌访问固定的 `/v1/ws`。仅保留标准握手字段，丢弃 Cookie、Set-Cookie 和自定义头。上游必须独立验证上游令牌和设备身份。入口处终止 TLS，请仅使用受信任的 Cloudflare 账户和上游。

请求使用 [手动重定向模式](https://developers.cloudflare.com/workers/runtime-apis/request/#redirect-handling)，只接受带有 [WebSocket](https://developers.cloudflare.com/workers/runtime-apis/websockets/) 的 101 响应。入口令牌错误返回 401，配置无效返回 503，上游跳转、握手失败或连接异常返回 502。错误响应不含上游正文、地址或异常详情。

## 本地验证

使用 Node.js 22.18 以上版本，在本目录执行

```sh
npm ci --ignore-scripts
npm run typecheck
npm test
```

测试使用虚构令牌和模拟的 fetch、101 响应，不连接真实上游，也不部署 Worker。
