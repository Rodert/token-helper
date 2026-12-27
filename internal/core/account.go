// Account login against New API-style endpoints: balance, token list and creation.
package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

// 账号登录（New API 风格接口，用户平台 ai.chongplus.plus）：
//   POST /api/user/login        {username,password} → data{id,username,quota,used_quota} + 会话 Cookie
//   GET  /api/user/self         → 当前用户信息/余额
//   GET  /api/status            → quota_per_unit（额度换算，默认 500000=$1）
//   GET  /api/token/?p=0&size=100 → 令牌列表（key 可能脱敏）
//   POST /api/token/:id/key     → 取令牌明文 Key（新版）
//   POST /api/token/            → 创建令牌
// 验证码/2FA 场景返回可读提示并回退粘贴 Key。会话凭据存钥匙串。
// 开发与自动化测试一律 mock，禁止真实账号登录尝试。

// AccountInfo 是登录后的账号摘要（不含密码）。
type AccountInfo struct {
	UserID       int64   `json:"userId"`
	Username     string  `json:"username"`
	Quota        int64   `json:"quota"`
	UsedQuota    int64   `json:"usedQuota"`
	QuotaPerUnit int64   `json:"quotaPerUnit"`
	BalanceUSD   float64 `json:"balanceUsd"`
}

// TokenInfo 是平台令牌摘要（Key 脱敏展示，明文单独取）。
type TokenInfo struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Status         int    `json:"status"` // 1=启用
	Group          string `json:"group"`
	UnlimitedQuota bool   `json:"unlimitedQuota"`
	RemainQuota    int64  `json:"remainQuota"`
	KeyMasked      string `json:"keyMasked"`
}

// AccountClient 持有平台地址与会话。
type AccountClient struct {
	Platform string
	client   *http.Client
	userID   int64
	access   string // 若平台返回 access_token 则用 Bearer
}

// sessionState 序列化存入钥匙串的会话。
type sessionState struct {
	Platform string            `json:"platform"`
	UserID   int64             `json:"userId"`
	Username string            `json:"username"`
	Access   string            `json:"access,omitempty"`
	Cookies  map[string]string `json:"cookies,omitempty"`
}

func newAccountClient(platform string) *AccountClient {
	jar, _ := cookiejar.New(nil)
	return &AccountClient{
		Platform: NormalizeBase(platform),
		client:   &http.Client{Timeout: 20 * time.Second, Jar: jar},
	}
}

type apiEnvelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (c *AccountClient) do(ctx context.Context, method, path string, payload any) (*apiEnvelope, int, error) {
	var body io.Reader
	if payload != nil {
		raw, _ := json.Marshal(payload)
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Platform+path, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.access != "" {
		req.Header.Set("Authorization", "Bearer "+c.access)
	}
	if c.userID > 0 {
		req.Header.Set("New-Api-User", fmt.Sprintf("%d", c.userID))
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("请求平台失败: %s", friendlyNetError(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var env apiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("平台返回格式无法识别（HTTP %d）", resp.StatusCode)
	}
	return &env, resp.StatusCode, nil
}

// Login 登录平台并返回账号摘要；会话由调用方存钥匙串。
func (e *Engine) Login(ctx context.Context, platform, username, password string) (*AccountInfo, error) {
	if strings.TrimSpace(username) == "" || password == "" {
		return nil, fmt.Errorf("请填写用户名和密码")
	}
	if platform == "" {
		platform = DefaultPlatformURL
	}
	c := newAccountClient(platform)
	env, status, err := c.do(ctx, http.MethodPost, "/api/user/login",
		map[string]string{"username": username, "password": password})
	if err != nil {
		return nil, err
	}
	if !env.Success {
		msg := env.Message
		lower := strings.ToLower(msg)
		switch {
		case strings.Contains(lower, "captcha") || strings.Contains(msg, "验证码") || strings.Contains(msg, "人机"):
			return nil, fmt.Errorf("平台要求验证码，助手内暂不支持，请在网页登录后粘贴 API Key，或用网页一键唤起")
		case strings.Contains(lower, "2fa") || strings.Contains(lower, "two") || strings.Contains(msg, "两步") || strings.Contains(msg, "双因素"):
			return nil, fmt.Errorf("账号开启了两步验证，助手内暂不支持，请粘贴 API Key 或用网页一键唤起")
		case status == http.StatusUnauthorized || strings.Contains(msg, "密码"):
			return nil, fmt.Errorf("登录失败：用户名或密码不正确")
		default:
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", status)
			}
			return nil, fmt.Errorf("登录失败: %s", msg)
		}
	}
	var data struct {
		ID          int64  `json:"id"`
		Username    string `json:"username"`
		Quota       int64  `json:"quota"`
		UsedQuota   int64  `json:"used_quota"`
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(env.Data, &data)
	c.userID = data.ID
	c.access = data.AccessToken
	info, err := c.self(ctx)
	if err != nil {
		// self 失败时用登录返回数据兜底。
		info = &AccountInfo{UserID: data.ID, Username: data.Username, Quota: data.Quota, UsedQuota: data.UsedQuota}
	}
	if info.Username == "" {
		info.Username = username
	}
	// 保存会话到钥匙串。
	s, _ := e.LoadSettings()
	s.PlatformURL = c.Platform
	s.Username = info.Username
	s.Session = c.exportSession(info.Username)
	_ = e.SaveSettings(s)
	e.account = c
	return info, nil
}

func (c *AccountClient) self(ctx context.Context) (*AccountInfo, error) {
	env, _, err := c.do(ctx, http.MethodGet, "/api/user/self", nil)
	if err != nil {
		return nil, err
	}
	if !env.Success {
		return nil, fmt.Errorf("%s", env.Message)
	}
	var data struct {
		ID        int64  `json:"id"`
		Username  string `json:"username"`
		Quota     int64  `json:"quota"`
		UsedQuota int64  `json:"used_quota"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, err
	}
	if data.ID > 0 {
		c.userID = data.ID
	}
	info := &AccountInfo{UserID: data.ID, Username: data.Username, Quota: data.Quota, UsedQuota: data.UsedQuota, QuotaPerUnit: 500000}
	if env2, _, err := c.do(ctx, http.MethodGet, "/api/status", nil); err == nil && env2.Success {
		var st struct {
			QuotaPerUnit int64 `json:"quota_per_unit"`
		}
		if json.Unmarshal(env2.Data, &st) == nil && st.QuotaPerUnit > 0 {
			info.QuotaPerUnit = st.QuotaPerUnit
		}
	}
	info.BalanceUSD = float64(info.Quota) / float64(info.QuotaPerUnit)
	return info, nil
}

func (c *AccountClient) exportSession(username string) string {
	st := sessionState{Platform: c.Platform, UserID: c.userID, Username: username, Access: c.access, Cookies: map[string]string{}}
	if c.client.Jar != nil {
		if u, err := url.Parse(c.Platform); err == nil {
			for _, ck := range c.client.Jar.Cookies(u) {
				st.Cookies[ck.Name] = ck.Value
			}
		}
	}
	raw, _ := json.Marshal(st)
	return string(raw)
}

func (e *Engine) accountClient() (*AccountClient, error) {
	if e.account != nil {
		return e.account, nil
	}
	s, _ := e.LoadSettings()
	if s.Session == "" {
		return nil, fmt.Errorf("尚未登录账号")
	}
	var st sessionState
	if err := json.Unmarshal([]byte(s.Session), &st); err != nil || st.Platform == "" {
		return nil, fmt.Errorf("登录会话已失效，请重新登录")
	}
	c := newAccountClient(st.Platform)
	c.userID = st.UserID
	c.access = st.Access
	if u, err := url.Parse(st.Platform); err == nil && c.client.Jar != nil {
		var cookies []*http.Cookie
		for name, value := range st.Cookies {
			cookies = append(cookies, &http.Cookie{Name: name, Value: value, Path: "/"})
		}
		c.client.Jar.SetCookies(u, cookies)
	}
	e.account = c
	return c, nil
}

// AccountSelf 返回当前登录账号信息（恢复会话后可用）。
func (e *Engine) AccountSelf(ctx context.Context) (*AccountInfo, error) {
	c, err := e.accountClient()
	if err != nil {
		return nil, err
	}
	info, err := c.self(ctx)
	if err != nil {
		return nil, fmt.Errorf("会话可能已过期，请重新登录")
	}
	return info, nil
}

// Logout 退出登录并清除会话。
func (e *Engine) Logout() {
	e.account = nil
	e.ClearSession()
	s, _ := e.LoadSettings()
	s.Username = ""
	_ = e.SaveSettings(s)
}

// ListTokens 列出账号令牌（脱敏）。
func (e *Engine) ListTokens(ctx context.Context) ([]TokenInfo, error) {
	c, err := e.accountClient()
	if err != nil {
		return nil, err
	}
	env, _, err := c.do(ctx, http.MethodGet, "/api/token/?p=0&size=100", nil)
	if err != nil {
		return nil, err
	}
	if !env.Success {
		return nil, fmt.Errorf("获取令牌列表失败: %s", env.Message)
	}
	// data 可能是数组，或 {items:[...]} / {records:[...]}。
	var items []struct {
		ID             int64  `json:"id"`
		Name           string `json:"name"`
		Key            string `json:"key"`
		Status         int    `json:"status"`
		Group          string `json:"group"`
		UnlimitedQuota bool   `json:"unlimited_quota"`
		RemainQuota    int64  `json:"remain_quota"`
	}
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
	out := make([]TokenInfo, 0, len(items))
	for _, it := range items {
		out = append(out, TokenInfo{
			ID: it.ID, Name: it.Name, Status: it.Status, Group: it.Group,
			UnlimitedQuota: it.UnlimitedQuota, RemainQuota: it.RemainQuota,
			KeyMasked: maskTokenKey(it.Key),
		})
	}
	return out, nil
}

func maskTokenKey(k string) string {
	k = strings.TrimSpace(k)
	if len(k) <= 8 {
		if k == "" {
			return ""
		}
		return "sk-****"
	}
	if strings.Contains(k, "*") {
		return k // 平台已脱敏
	}
	return k[:5] + "****" + k[len(k)-4:]
}

// FetchTokenKey 取某令牌明文 Key（优先 POST /api/token/:id/key，
// 旧版列表已含明文时由调用方直接使用）。返回后由界面填入配置。
func (e *Engine) FetchTokenKey(ctx context.Context, tokenID int64) (string, error) {
	c, err := e.accountClient()
	if err != nil {
		return "", err
	}
	env, _, err := c.do(ctx, http.MethodPost, fmt.Sprintf("/api/token/%d/key", tokenID), map[string]any{})
	if err != nil {
		return "", err
	}
	if !env.Success {
		return "", fmt.Errorf("读取令牌 Key 失败: %s", env.Message)
	}
	var data struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(env.Data, &data)
	if data.Key == "" {
		var s string
		_ = json.Unmarshal(env.Data, &s)
		data.Key = s
	}
	if data.Key == "" {
		return "", fmt.Errorf("平台未返回令牌 Key")
	}
	if !strings.HasPrefix(data.Key, "sk-") {
		data.Key = "sk-" + data.Key
	}
	return data.Key, nil
}

// CreateToken 创建一个不限额令牌并返回其明文 Key。
func (e *Engine) CreateToken(ctx context.Context, name string) (string, error) {
	c, err := e.accountClient()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(name) == "" {
		name = "token-helper"
	}
	env, _, err := c.do(ctx, http.MethodPost, "/api/token/", map[string]any{
		"name": name, "remain_quota": 0, "expired_time": -1,
		"unlimited_quota": true, "model_limits_enabled": false,
		"model_limits": "", "allow_ips": "", "group": "",
	})
	if err != nil {
		return "", err
	}
	if !env.Success {
		return "", fmt.Errorf("创建令牌失败: %s", env.Message)
	}
	// 创建后从列表找同名最新令牌取明文。
	tokens, err := e.ListTokens(ctx)
	if err != nil {
		return "", err
	}
	var best *TokenInfo
	for i := range tokens {
		if tokens[i].Name == name && (best == nil || tokens[i].ID > best.ID) {
			best = &tokens[i]
		}
	}
	if best == nil {
		return "", fmt.Errorf("令牌已创建但未在列表中找到，请在网页查看")
	}
	return e.FetchTokenKey(ctx, best.ID)
}
