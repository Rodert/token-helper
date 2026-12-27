// Cursor local bridge: OpenAI-compatible proxy on 127.0.0.1 with instance-token auth.
package core

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Cursor 本地 Bridge：127.0.0.1 上的 OpenAI 兼容代理。
// Cursor 的 BYOK（Override OpenAI Base URL）指向 http://127.0.0.1:<port>/v1，
// API Key 填 Bridge 实例令牌；Bridge 校验令牌后把请求转发到当前节点并
// 换成真实 Key，流式 SSE、工具调用、图片输入原样透传。
// 不修补 Cursor 客户端文件（其原生 Agent 协议为 Connect-RPC 私有格式，
// 修补 state.vscdb/客户端文件风险高且随版本失效，见 docs/调试指南.md）。

const DefaultBridgePort = 18969

// BridgeConfig 是 Bridge 的上游配置，可热更新。
type BridgeConfig struct {
	BaseURL string // 上游节点根地址
	APIKey  string // 上游真实 Key（不回传界面）
	Model   string // 默认模型（仅展示/配置摘要）
	Token   string // 实例令牌，Cursor 侧填写
	Port    int    // 首选端口，0=默认
}

// BridgeStatus 是 Bridge 运行状态（不含真实 Key；Token 供用户填入 Cursor）。
type BridgeStatus struct {
	Running  bool   `json:"running"`
	Port     int    `json:"port"`
	BaseURL  string `json:"baseUrl"`  // Cursor 填的地址 http://127.0.0.1:port/v1
	Upstream string `json:"upstream"` // 上游节点
	Model    string `json:"model"`
	Token    string `json:"token"`
	Message  string `json:"message"`
}

// Bridge 是本地代理服务。
type Bridge struct {
	mu     sync.Mutex
	cfg    BridgeConfig
	server *http.Server
	ln     net.Listener
	client *http.Client // 可注入 mock transport
}

func newBridge() *Bridge {
	return &Bridge{client: &http.Client{Timeout: 0}} // 流式长连接不设总超时
}

// GenerateBridgeToken 生成实例令牌。
func GenerateBridgeToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("th-%d", time.Now().UnixNano())
	}
	return "th-" + hex.EncodeToString(b)
}

// StartBridge 启动或热更新 Bridge。端口被占时自动避让（首选端口起逐个尝试）。
func (e *Engine) StartBridge(cfg BridgeConfig) (*BridgeStatus, error) {
	cfg.BaseURL = NormalizeBase(cfg.BaseURL)
	if cfg.BaseURL == "" || cfg.APIKey == "" {
		return nil, fmt.Errorf("请先选择节点并填写 API Key，再启动 Cursor Bridge")
	}
	if cfg.Token == "" {
		cfg.Token = GenerateBridgeToken()
	}
	if cfg.Port <= 0 {
		cfg.Port = DefaultBridgePort
	}
	if e.bridge == nil {
		e.bridge = newBridge()
	}
	return e.bridge.start(cfg)
}

func (b *Bridge) start(cfg BridgeConfig) (*BridgeStatus, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.server != nil {
		b.cfg = cfg // 热更新上游/令牌，端口不变
		return b.statusLocked("Bridge 已更新上游配置"), nil
	}
	var ln net.Listener
	var err error
	for p := cfg.Port; p < cfg.Port+50; p++ {
		ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil {
			cfg.Port = p
			break
		}
	}
	if ln == nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("Bridge 端口监听失败: %w", err)
		}
		cfg.Port = ln.Addr().(*net.TCPAddr).Port
	}
	b.cfg = cfg
	b.ln = ln
	srv := &http.Server{Handler: http.HandlerFunc(b.handle)}
	b.server = srv
	go func() { _ = srv.Serve(ln) }()
	return b.statusLocked("Bridge 已启动"), nil
}

// StopBridge 停止 Bridge。
func (e *Engine) StopBridge() *BridgeStatus {
	if e.bridge == nil {
		return &BridgeStatus{Message: "Bridge 未运行"}
	}
	return e.bridge.stop()
}

func (b *Bridge) stop() *BridgeStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = b.server.Shutdown(ctx)
		cancel()
		b.server = nil
		b.ln = nil
	}
	return &BridgeStatus{Message: "Bridge 已停止"}
}

// BridgeStatus 返回当前状态。
func (e *Engine) BridgeStatus() *BridgeStatus {
	if e.bridge == nil {
		return &BridgeStatus{Message: "Bridge 未运行"}
	}
	b := e.bridge
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.server == nil {
		return &BridgeStatus{Message: "Bridge 未运行"}
	}
	return b.statusLocked("Bridge 运行中")
}

func (b *Bridge) statusLocked(msg string) *BridgeStatus {
	return &BridgeStatus{
		Running: true, Port: b.cfg.Port,
		BaseURL:  fmt.Sprintf("http://127.0.0.1:%d/v1", b.cfg.Port),
		Upstream: b.cfg.BaseURL, Model: b.cfg.Model, Token: b.cfg.Token,
		Message: msg,
	}
}

func (b *Bridge) config() BridgeConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

var bridgePaths = map[string]bool{
	"/v1/chat/completions": true,
	"/v1/models":           true,
	"/v1/responses":        true,
	"/v1/embeddings":       true,
}

func (b *Bridge) handle(w http.ResponseWriter, r *http.Request) {
	cfg := b.config()
	if !validBridgeHost(r.Host) {
		http.Error(w, `{"error":{"message":"invalid host"}}`, http.StatusForbidden)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && !validBridgeOrigin(origin) {
		http.Error(w, `{"error":{"message":"invalid origin"}}`, http.StatusForbidden)
		return
	}
	if r.URL.Path == "/healthz" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"service":"token-helper-bridge"}`))
		return
	}
	if !bridgePaths[r.URL.Path] {
		http.Error(w, `{"error":{"message":"not found"}}`, http.StatusNotFound)
		return
	}
	if !validBridgeToken(r, cfg.Token) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid bridge token: use the token shown in token-helper as the API key in Cursor"}}`))
		return
	}
	b.proxy(w, r, cfg)
}

func validBridgeHost(host string) bool {
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		h = host
	}
	switch strings.ToLower(strings.Trim(h, "[]")) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

func validBridgeOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return validBridgeHost(u.Host)
}

func validBridgeToken(r *http.Request, token string) bool {
	if token == "" {
		return false
	}
	got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if got == "" {
		got = strings.TrimSpace(r.Header.Get("x-api-key"))
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

func (b *Bridge) proxy(w http.ResponseWriter, r *http.Request, cfg BridgeConfig) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		http.Error(w, `{"error":{"message":"read body failed"}}`, http.StatusBadRequest)
		return
	}
	upstream := cfg.BaseURL + r.URL.Path
	if r.URL.RawQuery != "" {
		upstream += "?" + r.URL.RawQuery
	}
	ctx := r.Context()
	req, err := http.NewRequestWithContext(ctx, r.Method, upstream, strings.NewReader(string(body)))
	if err != nil {
		http.Error(w, `{"error":{"message":"bad upstream"}}`, http.StatusBadGateway)
		return
	}
	// 透传内容相关请求头，凭据换成上游真实 Key。
	for _, h := range []string{"Content-Type", "Accept", "OpenAI-Beta", "OpenAI-Organization", "OpenAI-Project"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	resp, err := b.client.Do(req)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":{"message":"` + strings.ReplaceAll(friendlyNetError(err), cfg.APIKey, "***") + `"}}`))
		return
	}
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		if strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Transfer-Encoding") {
			continue
		}
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 8192)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush() // SSE 流式逐块下发
			}
		}
		if rerr != nil {
			return
		}
	}
}
