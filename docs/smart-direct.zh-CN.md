# 在公开网站上测试智能直连

[English](smart-direct.md) · [发布应用](publish-apps.zh-CN.md) · [安全模型](security.zh-CN.md)

**实验性功能，默认关闭。** 首屏经普通 HTTP 代理返回。页面加载后，访客浏览器可以尝试与设备建立 WebRTC 数据通道，再通过 Service Worker 接管后续公开文件下载。访客无需安装软件。**协商直连可能暴露源站的网络地址。** 无法接受这一点时，请保持关闭。

## 已验证范围

一次 Chrome 真网测试连接到远程设备并进入 `direct+worker` 状态。一个 1 MiB 文件和两次各 1,024 字节的范围请求通过摘要校验。设备上报直连流量 1,050,624 字节。断开通道后，HTTP 回退返回 200，整文件 SHA-256 保持一致。首屏与信令通过 SSH 端口转发使用 localhost 安全上下文。公网 HTTPS 和其他浏览器仍需单独验证。

## 准备测试源站

1. 同步升级服务端和提供网站的客户端。信令格式已有变更，升级后请重新加载测试页面。请使用独立、公开、只读的测试站点，提供一个 HTML 页面和一个小于 32 MiB 的普通 `/check.bin` 文件。在源站记录文件的 SHA-256。依赖登录、IP 过滤或公网代理鉴权的网站请勿启用。
2. 先确认[普通 HTTP 路由](publish-apps.zh-CN.md)正常，保留可用的 HTTP 回退路径。公网访客需要受信任的 HTTPS 证书。本机测试可将独立虚拟主机绑定到 `app.localhost`，按需把 HTTP 入口转发到回环地址，并检查 `window.isSecureContext`。带有证书警告的连接无法证明站点可信。
3. 通过 `punch_port` 配置可达的自托管 STUN。若服务器通过公网地址映射，在 `public_ip` 中填写外部可达的地址，确认 UDP 监听正常。浏览器加速由应用选项控制，与设备间直连使用的 `p2p` 设置相互独立。
4. 编辑 HTTP 应用并开启「智能直连」。`p2p_hide_origin = true` 的优先级高于 `p2p_enabled`。如果站点已有根路径 Service Worker，请保留原有工作线程。不要为此测试降低站点的内容安全策略。

使用 GET 返回状态码 200、未经压缩且不超过 4 MiB 的 `text/html` 页面，需包含 head 结束标签或 body 起始标签。响应带有 Content-Security-Policy 头时，服务端跳过脚本注入。确保请求到达 FRP.HK 时仍保留原始 Host 与 HTTP 或 HTTPS 协议。若代理终止 TLS 后用明文 HTTP 转发，信令的 Origin 检查可能失败。请为 FRP.HK 保留 `/.frphk/` 路径前缀。

## 分阶段验证

在新的浏览器配置文件中打开测试站点，在开发者工具的网络面板中关闭缓存。

| 阶段 | 验证依据 |
| --- | --- |
| 首屏 | 代理返回 HTML，页面加载 `/.frphk/boot.js` |
| 信令 | `/.frphk/api/` 下的 `session`、`offer` 和 `answer` 请求成功。分享日志时请移除令牌和 SDP |
| 直连路径 | 数据通道已打开，`/.frphk/sw.js` 已接管页面，`window.__frphkState.mode` 变为 `direct+worker` |
| 数据 | 后续静态资源响应包含 `X-FRPHK-Direct: 1`。将响应体摘要与源文件和 `X-FRPHK-SHA256` 比对 |
| 统计 | 在已登录的控制台中，对照传输前后 `GET /api/stats/direct` → `web` → 应用 ID 的数据。等待设备上报 |

在测试页的开发者控制台执行下方代码。仅看 HTTP 成功状态无法判断文件的实际传输路径。

```js
const r = await fetch('/check.bin', { cache: 'no-store', credentials: 'omit' })
const bytes = await r.arrayBuffer()
const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes))
console.table({
  status: r.status,
  bytes: bytes.byteLength,
  direct: r.headers.get('X-FRPHK-Direct'),
  advertised: r.headers.get('X-FRPHK-SHA256'),
  received: Array.from(digest, b => b.toString(16).padStart(2, '0')).join('')
})
```

如果源站支持字节范围，在 fetch 选项中加入 `headers: { Range: 'bytes=0-1023' }` 再试，检查状态码 206、Content-Range 和前 1024 字节内容。随后关闭测试通道或停用智能直连，在禁用缓存的情况下重试。普通 HTTP 路径应返回同一份内容，且不带直连标记。重新测试时可关闭测试用浏览器配置文件并新建一个。

## 运行可选的浏览器测试

准备 Node.js、能被 `test/e2e/browser.cjs` 解析的 Playwright 模块和已安装的 Chromium，在仓库根目录执行以下命令。若使用独立的浏览器可执行文件，请设置 `CHROME_BIN`。普通的 `go test ./...` 会跳过此测试。

```sh
FRPHK_BROWSER=1 go test ./test/e2e -run '^TestBrowserDirect$' -count=1 -v -timeout 120s
```

测试会启动本地源站，检查完整下载与并发范围请求，关闭通道以验证 HTTP 回退，最后检查设备上报。公网 NAT 穿透和证书签发仍需单独验证。

## 适用范围与限制

- 适用于同源、公开、扩展名受支持的静态文件 GET 请求，如 `.bin`、`.zip`、`.png` 和 `.mp4`。单次最多指定一个字节范围。含查询参数的请求、认证或私有内容、登录、支付、WebSocket、页面导航和 API 流量应走普通 HTTP 路径。
- 源站客户端会检查目标应用、令牌摘要、相对路径与响应。HTML、重定向、带内容编码、设置 Cookie 以及标记为 `private` 或 `no-store` 的响应不参与加速。直连路径过慢或不可用时应回退 HTTP。
- 会话自签发起最长 90 秒，包含通道建立和传输时间，绑定应用、主机名和服务端观察到的来源 IP。传输超过期限时可能回退 HTTP。服务端最多保留 1024 个协商会话。单台设备最多处理 128 个活动会话，每个通道最多 6 个并发请求，每次传输响应上限 32 MiB。服务端随 offer 向指定设备发送的验证信息仅包括令牌的 SHA-256 摘要、主机名和到期时间。HMAC 密钥保留在服务端。浏览器在交付响应前校验文件摘要。
- 直连字节数统计源站设备的传输量，不涵盖重试、回退下载、控制开销和缓存可能省去的流量。计算节省比例时还需单独测量服务端出站流量。
