// token-helper-auth: browser authorization bridge for a New API platform.
//
// It does NOT modify New API. Deploy it behind the SAME domain as the
// New API site (reverse-proxy /token-helper/* and /api/token-helper/*
// to this service) so the browser sends the New API session cookie.
//
// Flow: the desktop app opens /token-helper/authorize?state=...&app=token-helper,
// this page confirms the signed-in New API user. Current New API keeps the
// dashboard access token in browser memory (15-min Bearer) with an HttpOnly
// refresh cookie scoped to /api/user/auth, so the page first calls
// POST /api/user/auth/refresh (same origin) to obtain a fresh access token
// and sends it to /confirm; the server re-validates via /api/user/self.
// Legacy cookie + New-Api-User sessions remain supported. Then it mints a
// one-time code (5 min, hash-only storage)
// and redirects to token-helper://auth?code=...&state=... . The app then
// exchanges the code at POST /api/token-helper/exchange for the session
// and an API key. Plain keys never appear in the deeplink.
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type config struct {
	listen       string // LISTEN_ADDR, default :8090
	newAPI       string // NEWAPI_INTERNAL_URL, e.g. http://127.0.0.1:3000
	publicBase   string // PUBLIC_BASE_URL, e.g. https://ai.silicogrove.com
	defaultModel string // DEFAULT_MODEL (optional)
	loginPath    string // LOGIN_PATH, default /login
	codeTTL      time.Duration
}

func loadConfig() config {
	c := config{
		listen:       envOr("LISTEN_ADDR", ":8090"),
		newAPI:       strings.TrimRight(os.Getenv("NEWAPI_INTERNAL_URL"), "/"),
		publicBase:   strings.TrimRight(os.Getenv("PUBLIC_BASE_URL"), "/"),
		defaultModel: os.Getenv("DEFAULT_MODEL"),
		loginPath:    envOr("LOGIN_PATH", "/login"),
		codeTTL:      5 * time.Minute,
	}
	if c.newAPI == "" {
		c.newAPI = c.publicBase
	}
	return c
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// ---- one-time code store (hash only, single use, short TTL) ----

type grant struct {
	stateHash string
	expires   time.Time
	payload   exchangePayload
}

type exchangePayload struct {
	APIKey  string         `json:"api_key"`
	BaseURL string         `json:"base_url"`
	Model   string         `json:"model,omitempty"`
	Session sessionPayload `json:"session"`
}

type sessionPayload struct {
	UserID      int64             `json:"user_id"`
	Username    string            `json:"username"`
	AccessToken string            `json:"access_token,omitempty"`
	Cookies     map[string]string `json:"cookies,omitempty"`
}

type codeStore struct {
	mu     sync.Mutex
	grants map[string]*grant // sha256(code) hex -> grant
	now    func() time.Time
}

func newCodeStore() *codeStore {
	return &codeStore{grants: map[string]*grant{}, now: time.Now}
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (s *codeStore) mint(state string, ttl time.Duration, payload exchangePayload) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	code := base64.RawURLEncoding.EncodeToString(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, g := range s.grants { // opportunistic cleanup
		if s.now().After(g.expires) {
			delete(s.grants, k)
		}
	}
	s.grants[hashOf(code)] = &grant{stateHash: hashOf(state), expires: s.now().Add(ttl), payload: payload}
	return code, nil
}

// consume validates and deletes the grant on ANY attempt (success or
// failure), so a code can never be replayed or probed twice.
func (s *codeStore) consume(code, state string) (*exchangePayload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := hashOf(code)
	g, ok := s.grants[key]
	if ok {
		delete(s.grants, key)
	}
	if !ok {
		return nil, fmt.Errorf("短码无效或已使用")
	}
	if s.now().After(g.expires) {
		return nil, fmt.Errorf("短码已过期，请回到应用重新授权")
	}
	if subtle.ConstantTimeCompare([]byte(hashOf(state)), []byte(g.stateHash)) != 1 {
		return nil, fmt.Errorf("state 校验失败")
	}
	return &g.payload, nil
}

// ---- simple per-IP rate limit for exchange/confirm ----

type limiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	limit  int
	window time.Duration
	now    func() time.Time
}

func (l *limiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := l.now().Add(-l.window)
	kept := l.hits[ip][:0]
	for _, t := range l.hits[ip] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.hits[ip] = kept
		return false
	}
	l.hits[ip] = append(kept, l.now())
	return true
}

// ---- New API client (existing session cookie, no source changes) ----

type newAPIClient struct {
	base        string
	cookies     []*http.Cookie
	userID      int64
	accessToken string // current New API dashboard Bearer (from refresh)
	client      *http.Client
}

type envelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (c *newAPIClient) do(method, path string, payload any) (*envelope, int, error) {
	var body io.Reader
	if payload != nil {
		raw, _ := json.Marshal(payload)
		body = strings.NewReader(string(raw))
	}
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.accessToken)
	} else if c.userID > 0 {
		// Legacy session-cookie auth; current New API rejects the
		// obsolete New-Api-User header alongside a Bearer token.
		req.Header.Set("New-Api-User", strconv.FormatInt(c.userID, 10))
	}
	for _, ck := range c.cookies {
		req.AddCookie(ck)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("New API 返回格式无法识别（HTTP %d）", resp.StatusCode)
	}
	return &env, resp.StatusCode, nil
}

type userInfo struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

// self validates the browser session against New API.
func (c *newAPIClient) self() (*userInfo, error) {
	env, status, err := c.do(http.MethodGet, "/api/user/self", nil)
	if err != nil {
		return nil, err
	}
	if !env.Success {
		return nil, fmt.Errorf("未登录或会话已过期（HTTP %d）", status)
	}
	var u userInfo
	if err := json.Unmarshal(env.Data, &u); err != nil || u.ID == 0 {
		return nil, fmt.Errorf("无法识别当前登录用户")
	}
	c.userID = u.ID
	return &u, nil
}

// pickOrCreateKey returns an enabled token key, creating a token-helper
// token when the user has none. Mirrors the desktop account flow.
func (c *newAPIClient) pickOrCreateKey() (string, error) {
	key, err := c.firstEnabledKey()
	if err != nil {
		return "", err
	}
	if key != "" {
		return key, nil
	}
	env, _, err := c.do(http.MethodPost, "/api/token/", map[string]any{
		"name": "token-helper", "remain_quota": 0, "expired_time": -1,
		"unlimited_quota": true, "model_limits_enabled": false,
		"model_limits": "", "allow_ips": "", "group": "",
	})
	if err != nil {
		return "", err
	}
	if !env.Success {
		return "", fmt.Errorf("创建令牌失败: %s", env.Message)
	}
	key, err = c.firstEnabledKey()
	if err != nil {
		return "", err
	}
	if key == "" {
		return "", fmt.Errorf("令牌已创建但未能读取 Key，请在控制台查看")
	}
	return key, nil
}

func (c *newAPIClient) firstEnabledKey() (string, error) {
	env, _, err := c.do(http.MethodGet, "/api/token/?p=0&size=100", nil)
	if err != nil {
		return "", err
	}
	if !env.Success {
		return "", fmt.Errorf("获取令牌列表失败: %s", env.Message)
	}
	type token struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Key    string `json:"key"`
		Status int    `json:"status"`
	}
	var items []token
	if err := json.Unmarshal(env.Data, &items); err != nil {
		var wrap struct {
			Items   json.RawMessage `json:"items"`
			Records json.RawMessage `json:"records"`
		}
		_ = json.Unmarshal(env.Data, &wrap)
		raw := wrap.Items
		if raw == nil {
			raw = wrap.Records
		}
		_ = json.Unmarshal(raw, &items)
	}
	// Prefer a token-helper token, then any enabled token.
	var chosen *token
	for i := range items {
		if items[i].Status != 1 {
			continue
		}
		if items[i].Name == "token-helper" {
			chosen = &items[i]
			break
		}
		if chosen == nil {
			chosen = &items[i]
		}
	}
	if chosen == nil {
		return "", nil
	}
	if k := strings.TrimSpace(chosen.Key); k != "" && !strings.Contains(k, "*") {
		return ensureSK(k), nil
	}
	env2, _, err := c.do(http.MethodPost, fmt.Sprintf("/api/token/%d/key", chosen.ID), map[string]any{})
	if err != nil {
		return "", err
	}
	if !env2.Success {
		return "", fmt.Errorf("读取令牌 Key 失败: %s", env2.Message)
	}
	var data struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(env2.Data, &data)
	if data.Key == "" {
		var s string
		_ = json.Unmarshal(env2.Data, &s)
		data.Key = s
	}
	if data.Key == "" {
		return "", fmt.Errorf("平台未返回令牌 Key")
	}
	return ensureSK(data.Key), nil
}

func ensureSK(k string) string {
	k = strings.TrimSpace(k)
	if !strings.HasPrefix(k, "sk-") {
		return "sk-" + k
	}
	return k
}

// ---- HTTP handlers ----

type server struct {
	cfg     config
	store   *codeStore
	limiter *limiter
	client  *http.Client
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /token-helper/authorize", s.authorizePage)
	mux.HandleFunc("POST /token-helper/authorize/confirm", s.confirm)
	mux.HandleFunc("POST /api/token-helper/exchange", s.exchange)
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"success": false, "message": msg})
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i]
	}
	return host
}

func validState(state string) bool {
	if len(state) < 16 || len(state) > 256 {
		return false
	}
	for _, ch := range state {
		ok := ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_'
		if !ok {
			return false
		}
	}
	return true
}

// authorizePage renders the confirmation page. The page script reads the
// New API frontend's localStorage user id (same origin) and posts it with
// the session cookie to /confirm; the server re-validates via /api/user/self,
// so a forged user id gains nothing.
func (s *server) authorizePage(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	app := r.URL.Query().Get("app")
	redirectURI := r.URL.Query().Get("redirect_uri")
	if redirectURI == "" {
		redirectURI = "token-helper://auth"
	}
	if app != "token-helper" || !validState(state) || !validRedirectURI(redirectURI) {
		http.Error(w, "授权链接不合法，请回到 token-helper 重新发起登录。", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	fmt.Fprintf(w, authorizeHTML, html.EscapeString(state), html.EscapeString(s.cfg.loginPath), html.EscapeString(redirectURI))
}

const authorizeHTML = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>授权登录 token-helper</title>
<style>body{font-family:system-ui,sans-serif;background:#0f172a;color:#e2e8f0;display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0}
.card{background:#1e293b;border-radius:16px;padding:32px;max-width:420px;width:90%%;text-align:center;box-shadow:0 10px 40px rgba(0,0,0,.4)}
button{background:#2563eb;color:#fff;border:0;border-radius:10px;padding:12px 28px;font-size:16px;cursor:pointer}
button:disabled{opacity:.5}.hint{color:#94a3b8;font-size:14px;line-height:1.6}a{color:#60a5fa}</style></head>
<body><div class="card">
<h2>授权登录 token-helper</h2>
<p class="hint" id="msg">正在确认你的平台登录状态…</p>
<button id="go" disabled>确认授权并回到应用</button>
<p class="hint">授权后应用将自动获取你的 API Key、余额与分组。<br>明文 Key 不会出现在跳转链接中。</p>
</div>
<script>
const state = %q, loginPath = %q, redirectURI = %q;
const msg = document.getElementById('msg'), go = document.getElementById('go');
function legacyUserId(){ try { const u = JSON.parse(localStorage.getItem('user') || '{}'); return u.id || 0; } catch(e){ return 0; } }
// Current New API: access token lives in page memory only; the refresh
// credential is an HttpOnly cookie scoped to /api/user/auth. Same-origin
// refresh exchanges it for a fresh Bearer (and rotates the cookie).
async function refreshToken(){
  try {
    const res = await fetch('/api/user/auth/refresh', {method:'POST', credentials:'same-origin',
      headers:{'Content-Type':'application/json'}, body:'{}'});
    const data = await res.json().catch(()=>({}));
    const bundle = data && data.data ? data.data : data;
    if (res.ok && bundle && bundle.access_token) return bundle.access_token;
  } catch(e){}
  return '';
}
async function confirm(){
  go.disabled = true; msg.textContent = '正在授权…';
  const access_token = await refreshToken();
  const res = await fetch('/token-helper/authorize/confirm', {method:'POST', credentials:'same-origin',
    headers:{'Content-Type':'application/json'},
    body: JSON.stringify({state, app:'token-helper', user_id:legacyUserId(), access_token, redirect_uri:redirectURI})});
  const data = await res.json().catch(()=>({}));
  if (res.ok && data.redirect) { msg.textContent = '授权成功，正在回到 token-helper…'; location.href = data.redirect; return; }
  if (res.status === 401) {
    msg.innerHTML = '你还没有登录平台。<a href="' + loginPath + '">先去登录</a>，登录后回到本页点确认。';
  } else {
    msg.textContent = data.message || '授权失败，请回到应用重试。';
  }
  go.disabled = false;
}
go.onclick = confirm;
(async () => {
  const token = await refreshToken();
  if (token || legacyUserId()) { msg.textContent = '已检测到平台登录，点击确认完成授权。'; go.disabled = false; }
  else { msg.innerHTML = '你还没有登录平台。<a href="' + loginPath + '">先去登录</a>，登录后回到本页点确认。'; go.disabled = false; }
})();
</script></body></html>`

type confirmRequest struct {
	State       string `json:"state"`
	App         string `json:"app"`
	UserID      int64  `json:"user_id"`
	AccessToken string `json:"access_token"`
	RedirectURI string `json:"redirect_uri"`
}

// validRedirectURI 只允许应用 deeplink 或本机回环回调（随机端口 /auth），
// 防授权短码被跳到任意外部地址。明文 Key 永不进跳转链接。
func validRedirectURI(raw string) bool {
	if raw == "token-helper://auth" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Path != "/auth" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := u.Hostname()
	return (host == "127.0.0.1" || host == "localhost" || host == "::1") && u.Port() != ""
}

func (s *server) confirm(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow(clientIP(r)) {
		fail(w, http.StatusTooManyRequests, "请求过于频繁，请稍后再试")
		return
	}
	var in confirmRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil ||
		in.App != "token-helper" || !validState(in.State) ||
		(in.RedirectURI != "" && !validRedirectURI(in.RedirectURI)) {
		fail(w, http.StatusBadRequest, "授权请求不合法")
		return
	}
	cookies := r.Cookies()
	accessToken := strings.TrimSpace(in.AccessToken)
	if accessToken == "" && len(cookies) == 0 {
		fail(w, http.StatusUnauthorized, "未登录平台")
		return
	}
	api := &newAPIClient{base: s.cfg.newAPI, cookies: cookies, userID: in.UserID, accessToken: accessToken, client: s.client}
	user, err := api.self()
	if err != nil {
		fail(w, http.StatusUnauthorized, "未登录或会话已过期，请先登录平台")
		return
	}
	key, err := api.pickOrCreateKey()
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	cookieMap := map[string]string{}
	for _, ck := range cookies {
		cookieMap[ck.Name] = ck.Value
	}
	payload := exchangePayload{
		APIKey:  key,
		BaseURL: s.cfg.publicBase,
		Model:   s.cfg.defaultModel,
		Session: sessionPayload{UserID: user.ID, Username: user.Username, AccessToken: accessToken, Cookies: cookieMap},
	}
	code, err := s.store.mint(in.State, s.cfg.codeTTL, payload)
	if err != nil {
		fail(w, http.StatusInternalServerError, "生成授权短码失败")
		return
	}
	base := in.RedirectURI
	if base == "" {
		base = "token-helper://auth"
	}
	redirect := base + "?code=" + url.QueryEscape(code) + "&state=" + url.QueryEscape(in.State)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "redirect": redirect})
}

type exchangeRequest struct {
	Code  string `json:"code"`
	State string `json:"state"`
	App   string `json:"app"`
}

func (s *server) exchange(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow(clientIP(r)) {
		fail(w, http.StatusTooManyRequests, "请求过于频繁，请稍后再试")
		return
	}
	var in exchangeRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil || in.Code == "" {
		fail(w, http.StatusBadRequest, "缺少短码")
		return
	}
	payload, err := s.store.consume(in.Code, in.State)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": payload})
}

func main() {
	cfg := loadConfig()
	if cfg.publicBase == "" {
		log.Fatal("PUBLIC_BASE_URL 未设置（如 https://ai.silicogrove.com）")
	}
	s := &server{
		cfg:     cfg,
		store:   newCodeStore(),
		limiter: &limiter{hits: map[string][]time.Time{}, limit: 30, window: time.Minute, now: time.Now},
		client:  &http.Client{Timeout: 15 * time.Second},
	}
	log.Printf("token-helper-auth listening on %s (newapi=%s public=%s)", cfg.listen, cfg.newAPI, cfg.publicBase)
	srv := &http.Server{Addr: cfg.listen, Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
