// token-helper:// deeplink parsing and one-time-code exchange; plain keys are rejected.
package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 浏览器授权登录与网页一键唤起：
//   授权：应用打开 {platform}/token-helper/authorize?state=...&app=token-helper，
//         浏览器在 New API 平台登录确认后跳 token-helper://auth?code=...&state=...
//   唤起：控制台生成一次性短码，打开 token-helper://configure?code=xxx&node=...
// 应用校验 state 后用短码向平台换会话/Key。明文 Key 永不进 deeplink：
// 收到 key 类参数直接拒绝。服务端实现见 server/token-helper-auth/，
// 规格见 docs/服务端对接.md。

// DefaultPlatformURL 是账号/浏览器授权的默认平台地址（用户 New API 平台，
// 界面平台地址可配置覆盖）。
const DefaultPlatformURL = "https://ai.silicogrove.com"

// DefaultAuthPath 是浏览器授权页默认路径（平台同域名反代到独立小服务）。
const DefaultAuthPath = "/token-helper/authorize"

// browserAuthTTL 是应用内待授权 state 的有效期。
const browserAuthTTL = 10 * time.Minute

type pendingBrowserAuth struct {
	state    string
	platform string
	expires  time.Time
	server   *http.Server
}

// BrowserLoginStatus 是本地回调轮询结果（界面等待授权时每秒查询）。
type BrowserLoginStatus struct {
	Done   bool            `json:"done"`
	Result *ExchangeResult `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// BrowserLoginStart 是发起浏览器授权后返回给界面的信息。
type BrowserLoginStart struct {
	URL      string `json:"url"`
	Platform string `json:"platform"`
}

// StartBrowserLogin 生成随机 state 并拼出平台授权页 URL。
// platform 为空用默认平台；authPath 为空用 DefaultAuthPath（可配置）。
// 平台须 https（本机调试允许 http://127.0.0.1 / localhost）。
func (e *Engine) StartBrowserLogin(platform, authPath string) (*BrowserLoginStart, error) {
	platform = NormalizeBase(platform)
	if platform == "" {
		platform = DefaultPlatformURL
	}
	pu, err := url.Parse(platform)
	if err != nil || pu.Host == "" || (pu.Scheme != "https" && !(pu.Scheme == "http" && isLoopbackHost(pu.Hostname()))) {
		return nil, fmt.Errorf("平台地址不合法（须为 https）: %s", platform)
	}
	authPath = strings.TrimSpace(authPath)
	if authPath == "" {
		authPath = DefaultAuthPath
	}
	if !strings.HasPrefix(authPath, "/") || strings.Contains(authPath, "://") {
		return nil, fmt.Errorf("授权路径不合法（须以 / 开头）: %s", authPath)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("生成授权随机值失败: %w", err)
	}
	state := base64.RawURLEncoding.EncodeToString(raw)
	// 可靠回跳：本地回环回调监听为主通道。macOS 未签名应用的
	// token-helper:// 协议唤起不可靠（真机授权成功但应用收不到），
	// 授权页改跳 http://127.0.0.1:<随机端口>/auth?code&state，
	// 应用在此完成兑换；deeplink 保留兼容。监听失败回退 deeplink。
	redirectURI := "token-helper://auth"
	pending := &pendingBrowserAuth{state: state, platform: platform, expires: time.Now().Add(browserAuthTTL)}
	if ln, err := net.Listen("tcp", "127.0.0.1:0"); err == nil {
		mux := http.NewServeMux()
		mux.HandleFunc("/auth", e.browserAuthCallback)
		pending.server = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		redirectURI = fmt.Sprintf("http://127.0.0.1:%d/auth", ln.Addr().(*net.TCPAddr).Port)
		go func() { _ = pending.server.Serve(ln) }()
		go func() {
			time.Sleep(browserAuthTTL)
			_ = pending.server.Close()
		}()
	}
	e.authMu.Lock()
	if e.pendingAuth != nil && e.pendingAuth.server != nil {
		_ = e.pendingAuth.server.Close()
	}
	e.pendingAuth = pending
	e.authResult, e.authErr = nil, ""
	e.authMu.Unlock()
	q := url.Values{}
	q.Set("state", state)
	q.Set("app", "token-helper")
	q.Set("version", Version)
	q.Set("redirect_uri", redirectURI)
	return &BrowserLoginStart{URL: platform + authPath + "?" + q.Encode(), Platform: platform}, nil
}

// browserAuthCallback 处理授权页跳回的本地回环回调：校验 state、
// 一次性短码兑换，结果存入 Engine 供界面轮询。明文 Key 不进链接。
func (e *Engine) browserAuthCallback(w http.ResponseWriter, r *http.Request) {
	e.authMu.Lock()
	var srv *http.Server
	if e.pendingAuth != nil {
		srv = e.pendingAuth.server
	}
	e.authMu.Unlock()
	q := r.URL.Query()
	raw := "token-helper://auth?code=" + url.QueryEscape(q.Get("code")) + "&state=" + url.QueryEscape(q.Get("state"))
	res, err := e.HandleDeeplink(r.Context(), raw, "")
	e.authMu.Lock()
	if err != nil {
		e.authErr = err.Error()
	} else {
		e.authResult = res
	}
	e.authMu.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, "<!doctype html><meta charset=utf-8><title>token-helper</title><p>授权失败，请回到 token-helper 重试。</p>")
	} else {
		fmt.Fprint(w, "<!doctype html><meta charset=utf-8><title>token-helper</title><p>授权成功，已回到 token-helper，可以关闭本页。</p>")
	}
	if srv != nil {
		go func() { time.Sleep(200 * time.Millisecond); _ = srv.Close() }()
	}
}

// PollBrowserLogin 返回本地回调兑换结果（done 后一次性消费）。
func (e *Engine) PollBrowserLogin() BrowserLoginStatus {
	e.authMu.Lock()
	defer e.authMu.Unlock()
	if e.authResult != nil {
		res := e.authResult
		e.authResult = nil
		return BrowserLoginStatus{Done: true, Result: res}
	}
	if e.authErr != "" {
		msg := e.authErr
		e.authErr = ""
		return BrowserLoginStatus{Done: true, Error: msg}
	}
	return BrowserLoginStatus{}
}

func isLoopbackHost(h string) bool {
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// consumePendingAuth 校验并一次性消费待授权 state（auth 动作专用）。
func (e *Engine) consumePendingAuth(state, node string) (string, error) {
	e.authMu.Lock()
	defer e.authMu.Unlock()
	p := e.pendingAuth
	e.pendingAuth = nil // 无论成败都消费，防重放/试探
	if p == nil {
		return "", fmt.Errorf("没有进行中的浏览器授权，请回到应用重新点「浏览器授权登录」")
	}
	if time.Now().After(p.expires) {
		return "", fmt.Errorf("浏览器授权已超时，请重新点「浏览器授权登录」")
	}
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(p.state)) != 1 {
		return "", fmt.Errorf("授权校验失败（state 不匹配），已拒绝")
	}
	if node != "" && NormalizeBase(node) != p.platform {
		return "", fmt.Errorf("授权平台与发起时不一致，已拒绝")
	}
	return p.platform, nil
}

// DeeplinkRequest 是解析后的唤起参数。
type DeeplinkRequest struct {
	Action string `json:"action"` // auth=浏览器授权回调，configure=网页一键唤起
	Code   string `json:"code"`
	State  string `json:"state,omitempty"` // auth 动作必填，须与发起时一致
	Node   string `json:"node,omitempty"`  // 可选节点地址（须 https，本机调试允许 http 回环）
}

// ParseDeeplink 严格解析 token-helper://configure 链接。
func ParseDeeplink(raw string) (*DeeplinkRequest, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("链接无法解析")
	}
	if u.Scheme != "token-helper" {
		return nil, fmt.Errorf("不是 token-helper 链接")
	}
	action := u.Host
	if action == "" {
		action = strings.Trim(u.Path, "/")
	}
	if action != "configure" && action != "auth" {
		return nil, fmt.Errorf("不支持的操作: %s", action)
	}
	q := u.Query()
	for _, bad := range []string{"key", "api_key", "apiKey", "token", "secret", "password"} {
		if q.Has(bad) {
			return nil, fmt.Errorf("链接中不允许携带明文密钥（%s），已拒绝；请使用一次性短码", bad)
		}
	}
	code := strings.TrimSpace(q.Get("code"))
	if code == "" || len(code) > 256 {
		return nil, fmt.Errorf("链接缺少有效的一次性短码")
	}
	req := &DeeplinkRequest{Action: action, Code: code, State: strings.TrimSpace(q.Get("state"))}
	if action == "auth" && (req.State == "" || len(req.State) > 256) {
		return nil, fmt.Errorf("授权链接缺少有效 state，已拒绝")
	}
	if node := strings.TrimSpace(q.Get("node")); node != "" {
		nu, err := url.Parse(node)
		if err != nil || nu.Host == "" || (nu.Scheme != "https" && !(nu.Scheme == "http" && isLoopbackHost(nu.Hostname()))) {
			return nil, fmt.Errorf("链接中的节点地址不合法（须为 https）")
		}
		req.Node = NormalizeBase(node)
	}
	return req, nil
}

// ExchangeResult 是短码换取结果。
type ExchangeResult struct {
	APIKey  string       `json:"apiKey"`
	BaseURL string       `json:"baseUrl"`
	Model   string       `json:"model,omitempty"`
	Account *AccountInfo `json:"account,omitempty"` // 浏览器授权登录成功后的账号摘要
}

// exchangeSession 是短码兑换返回的平台会话（只走 HTTPS 兑换接口，
// 永不进 deeplink）；应用存入钥匙串后复用账号接口查余额/令牌/分组。
type exchangeSession struct {
	UserID   int64             `json:"user_id"`
	Username string            `json:"username"`
	Access   string            `json:"access_token,omitempty"`
	Cookies  map[string]string `json:"cookies,omitempty"`
}

// ExchangeCode 用一次性短码向平台换 Key：
// POST {platform}/api/token-helper/exchange {"code":"..."}
// 期望返回 {"success":true,"data":{"api_key":"sk-...","base_url":"...","model":"..."}}
// 兼容顶层字段写法。平台未实现该端点时返回可读错误（待对接）。
func ExchangeCode(ctx context.Context, platformURL string, req *DeeplinkRequest) (*ExchangeResult, error) {
	res, _, err := exchangeCode(ctx, platformURL, req)
	return res, err
}

func exchangeCode(ctx context.Context, platformURL string, req *DeeplinkRequest) (*ExchangeResult, *exchangeSession, error) {
	platform := NormalizeBase(platformURL)
	if platform == "" {
		platform = DefaultPlatformURL
	}
	body, _ := json.Marshal(map[string]string{"code": req.Code, "state": req.State, "app": "token-helper"})
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		platform+"/api/token-helper/exchange", bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return nil, nil, fmt.Errorf("向平台换取配置失败: %s", friendlyNetError(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil, fmt.Errorf("平台尚未实现一键唤起接口（待对接），请先手动粘贴 API Key")
	}
	var parsed struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
		Data    *struct {
			APIKey  string           `json:"api_key"`
			BaseURL string           `json:"base_url"`
			Model   string           `json:"model"`
			Session *exchangeSession `json:"session"`
		} `json:"data"`
		APIKey  string `json:"api_key"`
		BaseURL string `json:"base_url"`
		Model   string `json:"model"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, nil, fmt.Errorf("平台返回格式无法识别（HTTP %d）", resp.StatusCode)
	}
	res := &ExchangeResult{APIKey: parsed.APIKey, BaseURL: parsed.BaseURL, Model: parsed.Model}
	if parsed.Data != nil {
		res = &ExchangeResult{APIKey: parsed.Data.APIKey, BaseURL: parsed.Data.BaseURL, Model: parsed.Data.Model}
	}
	if resp.StatusCode != http.StatusOK || (parsed.Success != nil && !*parsed.Success) || res.APIKey == "" {
		msg := parsed.Message
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, nil, fmt.Errorf("短码换取失败（可能已过期或已使用）: %s", msg)
	}
	if res.BaseURL == "" {
		res.BaseURL = req.Node
	}
	if res.BaseURL == "" {
		res.BaseURL = platform
	}
	res.BaseURL = NormalizeBase(res.BaseURL)
	var sess *exchangeSession
	if parsed.Data != nil {
		sess = parsed.Data.Session
	}
	return res, sess, nil
}

// HandleDeeplink 处理 deeplink：auth 动作先校验一次性 state 再兑换并
// 建立账号会话（余额/令牌/分组随后走现有账号接口）；configure 动作
// 为网页一键唤起（无 state，兼容旧流程）。
func (e *Engine) HandleDeeplink(ctx context.Context, raw, fallbackPlatform string) (*ExchangeResult, error) {
	req, err := ParseDeeplink(raw)
	if err != nil {
		return nil, err
	}
	platform := NormalizeBase(fallbackPlatform)
	if req.Action == "auth" {
		p, err := e.consumePendingAuth(req.State, req.Node)
		if err != nil {
			return nil, err
		}
		platform = p
	} else if req.Node != "" {
		platform = req.Node
	}
	if platform == "" {
		platform = DefaultPlatformURL
	}
	res, sess, err := exchangeCode(ctx, platform, req)
	if err != nil {
		return nil, err
	}
	if sess != nil && (sess.UserID > 0 || sess.Access != "" || len(sess.Cookies) > 0) {
		c := newAccountClient(platform)
		c.userID = sess.UserID
		c.access = sess.Access
		if u, err := url.Parse(platform); err == nil && c.client.Jar != nil {
			var cookies []*http.Cookie
			for name, value := range sess.Cookies {
				cookies = append(cookies, &http.Cookie{Name: name, Value: value, Path: "/"})
			}
			c.client.Jar.SetCookies(u, cookies)
		}
		info, err := c.self(ctx)
		if err != nil {
			return nil, fmt.Errorf("授权兑换成功但读取账号信息失败，请重新登录: %s", err)
		}
		if info.Username == "" {
			info.Username = sess.Username
		}
		s, _ := e.LoadSettings()
		s.PlatformURL = platform
		s.Username = info.Username
		s.Session = c.exportSession(info.Username)
		_ = e.SaveSettings(s)
		e.account = c
		res.Account = info
	}
	return res, nil
}
