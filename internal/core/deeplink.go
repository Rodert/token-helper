// token-helper:// deeplink parsing and one-time-code exchange; plain keys are rejected.
package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 网页一键唤起：控制台生成一次性短码，浏览器打开
// token-helper://configure?code=xxx&node=https://ai.chongplus.plus
// 应用用短码向平台换取 Key。明文 Key 永不进 deeplink：收到 key 类
// 参数直接拒绝。服务端规格见 docs/服务端对接.md（待平台实现前
// 此功能标记为待对接，客户端逻辑已就绪）。

// DefaultPlatformURL 是账号/短码对接的默认平台地址。
const DefaultPlatformURL = "https://ai.chongplus.plus"

// DeeplinkRequest 是解析后的唤起参数。
type DeeplinkRequest struct {
	Code string `json:"code"`
	Node string `json:"node,omitempty"` // 可选节点地址（须 https）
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
	if action != "configure" {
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
	req := &DeeplinkRequest{Code: code}
	if node := strings.TrimSpace(q.Get("node")); node != "" {
		nu, err := url.Parse(node)
		if err != nil || nu.Scheme != "https" || nu.Host == "" {
			return nil, fmt.Errorf("链接中的节点地址不合法（须为 https）")
		}
		req.Node = NormalizeBase(node)
	}
	return req, nil
}

// ExchangeResult 是短码换取结果。
type ExchangeResult struct {
	APIKey  string `json:"apiKey"`
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model,omitempty"`
}

// ExchangeCode 用一次性短码向平台换 Key：
// POST {platform}/api/token-helper/exchange {"code":"..."}
// 期望返回 {"success":true,"data":{"api_key":"sk-...","base_url":"...","model":"..."}}
// 兼容顶层字段写法。平台未实现该端点时返回可读错误（待对接）。
func ExchangeCode(ctx context.Context, platformURL string, req *DeeplinkRequest) (*ExchangeResult, error) {
	platform := NormalizeBase(platformURL)
	if platform == "" {
		platform = DefaultPlatformURL
	}
	body, _ := json.Marshal(map[string]string{"code": req.Code})
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		platform+"/api/token-helper/exchange", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("向平台换取配置失败: %s", friendlyNetError(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("平台尚未实现一键唤起接口（待对接），请先手动粘贴 API Key")
	}
	var parsed struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
		Data    *struct {
			APIKey  string `json:"api_key"`
			BaseURL string `json:"base_url"`
			Model   string `json:"model"`
		} `json:"data"`
		APIKey  string `json:"api_key"`
		BaseURL string `json:"base_url"`
		Model   string `json:"model"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("平台返回格式无法识别（HTTP %d）", resp.StatusCode)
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
		return nil, fmt.Errorf("短码换取失败（可能已过期或已使用）: %s", msg)
	}
	if res.BaseURL == "" {
		res.BaseURL = req.Node
	}
	if res.BaseURL == "" {
		res.BaseURL = platform
	}
	res.BaseURL = NormalizeBase(res.BaseURL)
	return res, nil
}
