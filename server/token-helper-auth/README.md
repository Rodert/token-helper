# token-helper-auth（浏览器授权登录小服务）

给 token-helper 桌面应用提供「浏览器授权登录」：用户点应用里的登录按钮 →
跳到平台网页登录确认 → 自动跳回应用，余额/累计/令牌分组/Key 全部就绪。

**不改 New API 官方源码**，独立小服务跟官方升级互不影响。它只调用 New API
现有接口（`/api/user/self`、`/api/token/`），借浏览器已有的登录态签发
一次性短码（5 分钟、只存哈希、尝试即失效），明文 Key 永不进跳转链接。

## 部署（3 步）

前提：与 New API **同域名**（如 `https://ai.silicogrove.com`），这样浏览器
才会把 New API 的 session cookie 带到授权页。

1. **启动服务**（与 New API 同机/同 Docker 网络）：

   ```bash
   cd server/token-helper-auth
   cp docker-compose.example.yml docker-compose.yml  # 改 NEWAPI_INTERNAL_URL
   docker compose up -d --build
   curl http://127.0.0.1:8090/healthz   # {"ok":true}
   ```

   不用 Docker 也可：`go build -o token-helper-auth .` 后以环境变量运行。

2. **反代同域名两条路径**到本服务 8090 端口（其余路径仍走 New API）。
   Nginx 示例：

   ```nginx
   location /token-helper/ {
       proxy_pass http://127.0.0.1:8090;
       proxy_set_header Host $host;
       proxy_set_header X-Forwarded-For $remote_addr;
   }
   location = /api/token-helper/exchange {
       proxy_pass http://127.0.0.1:8090;
       proxy_set_header Host $host;
       proxy_set_header X-Forwarded-For $remote_addr;
   }
   ```

   Caddy 示例：

   ```caddyfile
   ai.silicogrove.com {
       handle /token-helper/* { reverse_proxy 127.0.0.1:8090 }
       handle /api/token-helper/* { reverse_proxy 127.0.0.1:8090 }
       handle { reverse_proxy 127.0.0.1:3000 }  # New API
   }
   ```

3. **验证**：浏览器打开
   `https://ai.silicogrove.com/token-helper/authorize?state=test-state-0123456789&app=token-helper`
   应看到授权页；然后在 token-helper 应用账号区点「浏览器授权登录」走完整流程。

## 环境变量

| 变量 | 必填 | 说明 |
|---|---|---|
| `PUBLIC_BASE_URL` | 是 | 平台公网地址，如 `https://ai.silicogrove.com`（不带 `/v1`） |
| `NEWAPI_INTERNAL_URL` | 否 | New API 内网地址，如 `http://new-api:3000`；缺省用 `PUBLIC_BASE_URL` |
| `LISTEN_ADDR` | 否 | 监听地址，默认 `:8090` |
| `DEFAULT_MODEL` | 否 | 授权后应用默认模型 |
| `LOGIN_PATH` | 否 | 未登录时引导的登录页路径，默认 `/login` |

## 流程与安全

1. 应用生成随机 `state`，打开 `{PUBLIC_BASE_URL}/token-helper/authorize?state=...&app=token-helper&redirect_uri=token-helper://auth`。
2. 授权页读同源 localStorage 的用户 id，连同 session cookie 提交确认；
   服务端用 cookie 调 New API `/api/user/self` 复核身份（伪造 id 无效），
   取/建 `token-helper` 令牌，签发一次性短码。
3. 页面跳 `token-helper://auth?code=<短码>&state=<state>`；应用校验 state
   与发起时一致后，`POST /api/token-helper/exchange {code,state,app}`
   换会话 + Key（只走 HTTPS 兑换接口，短码尝试即失效、5 分钟过期）。
4. 确认/兑换接口按 IP 限流；短码 ≥256 bit 熵、服务端只存 SHA-256 哈希；
   日志不记录 Key/会话。

注意：服务内存存短码，重启后未兑换短码失效（用户重新授权即可）；
多实例部署需粘性会话或改共享存储（当前单实例足够）。
