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
//   GET  /api/status            → quota_per_unit + quota_display_type/币种（余额与累计已用换算）
//   GET  /api/user/self/groups  → 当前用户可用分组（含倍率/描述）
//   PUT  /api/token/            → 更新令牌（切换分组，须带完整字段）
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
	BalanceUSD   float64 `json:"balanceUsd"` // 兼容旧字段，数值=Balance
	Balance      float64 `json:"balance"`
	Used         float64 `json:"used"`
	// CurrencySymbol/DisplayType 按平台 /api/status 适配：人民币平台显示 ¥，不误标 $。
	CurrencySymbol string `json:"currencySymbol"`
	DisplayType    string `json:"displayType"`
}

// GroupInfo 是账号可用分组（Codex 等多分组场景切换用）。
type GroupInfo struct {
	Name        string  `json:"name"`
	Ratio       float64 `json:"ratio"`
	Description string  `json:"description"`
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
		info = &AccountInfo{UserID: data.ID, Username: data.Username, Quota: data.Quota, UsedQuota: data.UsedQuota, QuotaPerUnit: 500000, CurrencySymbol: "$", DisplayType: "USD"}
		info.Balance = float64(info.Quota) / 500000
		info.Used = float64(info.UsedQuota) / 500000
		info.BalanceUSD = info.Balance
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
	info := &AccountInfo{UserID: data.ID, Username: data.Username, Quota: data.Quota, UsedQuota: data.UsedQuota, QuotaPerUnit: 500000, CurrencySymbol: "$", DisplayType: "USD"}
	if env2, _, err := c.do(ctx, http.MethodGet, "/api/status", nil); err == nil && env2.Success {
		var st struct {
			QuotaPerUnit           int64   `json:"quota_per_unit"`
			QuotaDisplayType       string  `json:"quota_display_type"`
			CustomCurrencySymbol   string  `json:"custom_currency_symbol"`
			CustomCurrencyExchange float64 `json:"custom_currency_exchange_rate"`
			USDExchangeRate        float64 `json:"usd_exchange_rate"`
			Currency               string  `json:"currency"`
		}
		if json.Unmarshal(env2.Data, &st) == nil {
			if st.QuotaPerUnit > 0 {
				info.QuotaPerUnit = st.QuotaPerUnit
			}
			rate := 1.0
			switch strings.ToUpper(st.QuotaDisplayType) {
			case "CNY", "RMB":
				info.DisplayType, info.CurrencySymbol = "CNY", "¥"
				if st.USDExchangeRate > 0 {
					rate = st.USDExchangeRate
				}
			case "CUSTOM":
				info.DisplayType = "CUSTOM"
				if st.CustomCurrencySymbol != "" {
					info.CurrencySymbol = st.CustomCurrencySymbol
				}
				if st.CustomCurrencyExchange > 0 {
					rate = st.CustomCurrencyExchange
				}
			case "TOKENS":
				info.DisplayType, info.CurrencySymbol = "TOKENS", ""
			default:
				if strings.EqualFold(st.Currency, "CNY") || strings.EqualFold(st.Currency, "RMB") {
					info.DisplayType, info.CurrencySymbol = "CNY", "¥"
					if st.USDExchangeRate > 0 {
						rate = st.USDExchangeRate
					}
				}
			}
			info.Balance = float64(info.Quota) / float64(info.QuotaPerUnit) * rate
			info.Used = float64(info.UsedQuota) / float64(info.QuotaPerUnit) * rate
		}
	}
	if info.Balance == 0 && info.Quota != 0 {
		info.Balance = float64(info.Quota) / float64(info.QuotaPerUnit)
	}
	if info.Used == 0 && info.UsedQuota != 0 {
		info.Used = float64(info.UsedQuota) / float64(info.QuotaPerUnit)
	}
	info.BalanceUSD = info.Balance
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
	return e.CreateTokenInGroup(ctx, name, "")
}

// CreateTokenInGroup 在指定分组创建不限额令牌并返回明文 Key（group 空=默认分组）。
func (e *Engine) CreateTokenInGroup(ctx context.Context, name, group string) (string, error) {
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
		"model_limits": "", "allow_ips": "", "group": group,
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

// ListGroups 拉取当前用户可用分组。data 可能是 map{分组名:{ratio,desc}}
// 或数组 [{name/group,ratio,description}]，两种都适配；失败返回空列表不阻塞登录。
func (e *Engine) ListGroups(ctx context.Context) ([]GroupInfo, error) {
	c, err := e.accountClient()
	if err != nil {
		return nil, err
	}
	env, _, err := c.do(ctx, http.MethodGet, "/api/user/self/groups", nil)
	if err != nil {
		return nil, err
	}
	if !env.Success {
		return nil, fmt.Errorf("获取分组失败: %s", env.Message)
	}
	var asMap map[string]struct {
		Ratio float64 `json:"ratio"`
		Desc  string  `json:"desc"`
	}
	if json.Unmarshal(env.Data, &asMap) == nil && len(asMap) > 0 {
		out := make([]GroupInfo, 0, len(asMap))
		for name, g := range asMap {
			out = append(out, GroupInfo{Name: name, Ratio: g.Ratio, Description: g.Desc})
		}
		sortGroups(out)
		return out, nil
	}
	var asList []struct {
		Name        string  `json:"name"`
		Group       string  `json:"group"`
		Ratio       float64 `json:"ratio"`
		Desc        string  `json:"desc"`
		Description string  `json:"description"`
	}
	_ = json.Unmarshal(env.Data, &asList)
	out := make([]GroupInfo, 0, len(asList))
	for _, g := range asList {
		name := g.Name
		if name == "" {
			name = g.Group
		}
		desc := g.Description
		if desc == "" {
			desc = g.Desc
		}
		if name != "" {
			out = append(out, GroupInfo{Name: name, Ratio: g.Ratio, Description: desc})
		}
	}
	sortGroups(out)
	return out, nil
}

func sortGroups(gs []GroupInfo) {
	for i := 1; i < len(gs); i++ {
		for j := i; j > 0 && gs[j].Name < gs[j-1].Name; j-- {
			gs[j], gs[j-1] = gs[j-1], gs[j]
		}
	}
}

// SwitchTokenGroup 把令牌切换到指定分组。PUT /api/token/ 非局部更新，
// 先读令牌详情保留原有限制字段，只改 group；详情不可得时用列表字段兜底。
func (e *Engine) SwitchTokenGroup(ctx context.Context, tokenID int64, group string) error {
	c, err := e.accountClient()
	if err != nil {
		return err
	}
	payload := map[string]any{}
	if env, _, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/api/token/%d", tokenID), nil); err == nil && env.Success {
		_ = json.Unmarshal(env.Data, &payload)
	}
	if len(payload) == 0 {
		tokens, err := e.ListTokens(ctx)
		if err != nil {
			return err
		}
		for _, t := range tokens {
			if t.ID == tokenID {
				payload = map[string]any{
					"id": t.ID, "name": t.Name, "status": t.Status,
					"remain_quota": t.RemainQuota, "unlimited_quota": t.UnlimitedQuota,
					"expired_time": -1, "model_limits_enabled": false,
					"model_limits": "", "allow_ips": "",
				}
			}
		}
	}
	if len(payload) == 0 {
		return fmt.Errorf("未找到该令牌，请刷新令牌列表")
	}
	delete(payload, "key")
	payload["id"] = tokenID
	payload["group"] = group
	env, _, err := c.do(ctx, http.MethodPut, "/api/token/", payload)
	if err != nil {
		return err
	}
	if !env.Success {
		msg := env.Message
		if msg == "" {
			msg = "平台拒绝切换"
		}
		return fmt.Errorf("切换分组失败: %s", msg)
	}
	return nil
}

// TokenUsageInfo 是只凭 API Key 查到的余额摘要（未登录路径）。
// 优先用 user_quota（账户余额，平台开启 allow_user_quota_query 时返回），
// 否则用令牌自身剩余额度。查不到时调用方静默不展示。
type TokenUsageInfo struct {
	Name           string  `json:"name"`
	Balance        float64 `json:"balance"`
	Used           float64 `json:"used"`
	Unlimited      bool    `json:"unlimited"`
	AccountScope   bool    `json:"accountScope"` // true=账户余额，false=令牌额度
	CurrencySymbol string  `json:"currencySymbol"`
	DisplayType    string  `json:"displayType"`
	QuotaPerUnit   int64   `json:"quotaPerUnit"`
}

// TokenUsage 用 API Key 查询令牌/账户余额（GET /api/usage/token/）。
// 失败返回 error，界面静默处理不阻塞主流程。
func TokenUsage(ctx context.Context, baseURL, apiKey string) (*TokenUsageInfo, error) {
	base := NormalizeBase(baseURL)
	if base == "" || strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("缺少节点地址或 API Key")
	}
	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/usage/token/", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("余额查询失败（HTTP %d）", resp.StatusCode)
	}
	var env struct {
		Code bool `json:"code"`
		Data struct {
			Name           string `json:"name"`
			TotalUsed      int64  `json:"total_used"`
			TotalAvailable int64  `json:"total_available"`
			UnlimitedQuota bool   `json:"unlimited_quota"`
			UserQuota      *struct {
				TotalUsed      int64 `json:"total_used"`
				TotalAvailable int64 `json:"total_available"`
			} `json:"user_quota"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil || !env.Code {
		return nil, fmt.Errorf("余额查询响应无法识别")
	}
	info := &TokenUsageInfo{Name: env.Data.Name, Unlimited: env.Data.UnlimitedQuota,
		QuotaPerUnit: 500000, CurrencySymbol: "$", DisplayType: "USD"}
	avail, used := env.Data.TotalAvailable, env.Data.TotalUsed
	if env.Data.UserQuota != nil {
		avail, used = env.Data.UserQuota.TotalAvailable, env.Data.UserQuota.TotalUsed
		info.AccountScope = true
		info.Unlimited = false
	}
	// 币种/换算与登录路径一致：读 /api/status，失败按 USD 默认。
	rate := 1.0
	if req2, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/status", nil); err == nil {
		if resp2, err := client.Do(req2); err == nil {
			body2, _ := io.ReadAll(io.LimitReader(resp2.Body, 1<<20))
			resp2.Body.Close()
			var env2 struct {
				Success bool `json:"success"`
				Data    struct {
					QuotaPerUnit           int64   `json:"quota_per_unit"`
					QuotaDisplayType       string  `json:"quota_display_type"`
					CustomCurrencySymbol   string  `json:"custom_currency_symbol"`
					CustomCurrencyExchange float64 `json:"custom_currency_exchange_rate"`
					USDExchangeRate        float64 `json:"usd_exchange_rate"`
					Currency               string  `json:"currency"`
				} `json:"data"`
			}
			if json.Unmarshal(body2, &env2) == nil && env2.Success {
				st := env2.Data
				if st.QuotaPerUnit > 0 {
					info.QuotaPerUnit = st.QuotaPerUnit
				}
				switch strings.ToUpper(st.QuotaDisplayType) {
				case "CNY", "RMB":
					info.DisplayType, info.CurrencySymbol = "CNY", "¥"
					if st.USDExchangeRate > 0 {
						rate = st.USDExchangeRate
					}
				case "CUSTOM":
					info.DisplayType = "CUSTOM"
					if st.CustomCurrencySymbol != "" {
						info.CurrencySymbol = st.CustomCurrencySymbol
					}
					if st.CustomCurrencyExchange > 0 {
						rate = st.CustomCurrencyExchange
					}
				case "TOKENS":
					info.DisplayType, info.CurrencySymbol = "TOKENS", ""
				default:
					if strings.EqualFold(st.Currency, "CNY") || strings.EqualFold(st.Currency, "RMB") {
						info.DisplayType, info.CurrencySymbol = "CNY", "¥"
						if st.USDExchangeRate > 0 {
							rate = st.USDExchangeRate
						}
					}
				}
			}
		}
	}
	if avail < 0 {
		avail = 0
	}
	info.Balance = float64(avail) / float64(info.QuotaPerUnit) * rate
	info.Used = float64(used) / float64(info.QuotaPerUnit) * rate
	return info, nil
}

// ToolGroupKeyResult 是「选分组自动建 Key」的结果（不含明文 Key，
// 明文只存钥匙串并由一键配置内部取用，界面只见脱敏标识）。
type ToolGroupKeyResult struct {
	Tool      string `json:"tool"`
	Group     string `json:"group"`
	TokenID   int64  `json:"tokenId"`
	TokenName string `json:"tokenName"`
	KeyMasked string `json:"keyMasked"`
	Created   bool   `json:"created"` // true=本次新建令牌，false=复用已有专属令牌
}

// toolTokenName 每工具专属令牌名，平台令牌列表里可辨认来源。
func toolTokenName(tool ToolID) string { return "token-helper-" + string(tool) }

// EnsureToolGroupKey 授权登录后选分组自动建 Key（2026-12-28 用户定版）：
// 每张工具卡选平台分组，自动为该工具创建/复用专属令牌并把 Key 存为
// 该工具专属 Key，用户不用自己填 Key。已有专属令牌时复用（分组不同
// 则切换分组），不重复创建；分组选择与令牌 ID 持久化，重启可追溯。
func (e *Engine) EnsureToolGroupKey(ctx context.Context, tool ToolID, group string) (*ToolGroupKeyResult, error) {
	valid := false
	for _, d := range toolDefs {
		if d.id == tool {
			valid = true
		}
	}
	if !valid {
		return nil, errUnknownTool(tool)
	}
	group = strings.TrimSpace(group)
	s, _ := e.LoadSettings()
	tokens, err := e.ListTokens(ctx)
	if err != nil {
		return nil, err
	}
	name := toolTokenName(tool)
	var found *TokenInfo
	for i := range tokens {
		t := &tokens[i]
		if t.Status != 1 {
			continue
		}
		if s.ToolTokenIDs[string(tool)] == t.ID || t.Name == name {
			if found == nil || t.ID > found.ID {
				found = t
			}
		}
	}
	created := false
	if found == nil {
		if _, err := e.CreateTokenInGroup(ctx, name, group); err != nil {
			return nil, err
		}
		created = true
		tokens, err = e.ListTokens(ctx)
		if err != nil {
			return nil, err
		}
		for i := range tokens {
			if tokens[i].Name == name && tokens[i].Status == 1 &&
				(found == nil || tokens[i].ID > found.ID) {
				found = &tokens[i]
			}
		}
		if found == nil {
			return nil, fmt.Errorf("令牌已创建但未在列表中找到，请刷新后重试")
		}
	} else if found.Group != group {
		if err := e.SwitchTokenGroup(ctx, found.ID, group); err != nil {
			return nil, err
		}
		found.Group = group
	}
	key, err := e.FetchTokenKey(ctx, found.ID)
	if err != nil {
		return nil, err
	}
	if err := e.SaveToolKey(tool, key); err != nil {
		return nil, err
	}
	s, _ = e.LoadSettings()
	if s.ToolGroups == nil {
		s.ToolGroups = map[string]string{}
	}
	if s.ToolTokenIDs == nil {
		s.ToolTokenIDs = map[string]int64{}
	}
	s.ToolGroups[string(tool)] = group
	s.ToolTokenIDs[string(tool)] = found.ID
	if err := e.SaveSettings(s); err != nil {
		return nil, err
	}
	return &ToolGroupKeyResult{
		Tool: string(tool), Group: group, TokenID: found.ID,
		TokenName: found.Name, KeyMasked: MaskAPIKey(key), Created: created,
	}, nil
}
