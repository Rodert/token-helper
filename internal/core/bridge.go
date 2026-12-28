// Grok Build local bridge: simulated backend + OpenAI-compatible proxy.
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
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

// Grok Build（原 Cursor）本地桥：127.0.0.1 固定端口 18969（客户端
// state.vscdb 的 storedServerBackendUrl 指向此处，端口必须固定，
// 见 grokstate.go；联调原型用的 8969 不采用）。
// 两条协议面共用同一监听：
//  1. Connect-RPC/h2c 模拟后端（GetMe/AvailableModels/agent Run，
//     见 grokbridge.go），桌面版免费/未登录套餐同样可用；
//  2. OpenAI 兼容代理端点（/v1/*，实例令牌校验），兼容旧直连填法。
// 桥默认开启（应用启动/一键配置时自动启动），设置里可手动关。

const DefaultBridgePort = 18969

// BridgeConfig 是 Bridge 的上游配置，可热更新。
type BridgeConfig struct {
	BaseURL string   // 上游节点根地址
	APIKey  string   // 上游真实 Key（不回传界面）
	Model   string   // 默认模型
	Models  []string // 注入客户端选择器的模型列表（空则只用 Model）
	Token   string   // 实例令牌（注入客户端的本地令牌签名段）
	Port    int      // 固定端口，0=DefaultBridgePort
}

// BridgeStatus 是 Bridge 运行状态（不含真实 Key；Token 供用户填入 Cursor）。
type BridgeStatus struct {
	Running  bool   `json:"running"`
	Port     int    `json:"port"`
	BaseURL  string `json:"baseUrl"`  // OpenAI 兼容地址 http://127.0.0.1:port/v1
	Upstream string `json:"upstream"` // 上游节点
	Model    string `json:"model"`
	Token    string `json:"token"`
	Message  string `json:"message"`
}

// Bridge 是本地代理服务。
type Bridge struct {
	mu       sync.Mutex
	cfg      BridgeConfig
	server   *http.Server
	ln       net.Listener
	client   *http.Client // 可注入 mock transport
	logPath  string
	log      *bridgeLogger
	lastReq  int64 // unix nano，桥最近一次收到客户端请求
	sessMu   sync.Mutex
	sessions map[string]*bridgeSession // BidiAppend 会话（RunSSE 取用）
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
		return nil, fmt.Errorf("请先选择节点并填写 API Key，再启动本地桥")
	}
	if cfg.Token == "" {
		cfg.Token = GenerateBridgeToken()
	}
	if cfg.Port <= 0 {
		cfg.Port = DefaultBridgePort
	}
	if e.bridge == nil {
		e.bridge = newBridge()
		e.bridge.logPath = filepath.Join(e.AppDir, "logs", "grok-bridge.jsonl")
	}
	return e.bridge.start(cfg)
}

func (b *Bridge) start(cfg BridgeConfig) (*BridgeStatus, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	// 桥日志文件启动即创建：零请求也可查（文件不存在=桥从未启动，
	// 与「已启动但客户端零请求=本地拦截」可区分，2026-12-28 真机）。
	b.ensureLogFile()
	if b.server != nil {
		b.cfg = cfg // 热更新上游/令牌，端口不变
		b.log.log("bridge-config-updated", map[string]any{"port": cfg.Port}, cfg.APIKey, cfg.Token)
		return b.statusLocked("本地桥已更新上游配置"), nil
	}
	// 固定端口：客户端状态库指向 127.0.0.1:18969，被占时明确报错，
	// 不自动避让（避让后客户端会连错端口）。
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.Port))
	if err != nil {
		b.log.log("bridge-start-failed", map[string]any{"port": cfg.Port, "err": err.Error()}, cfg.APIKey, cfg.Token)
		return nil, fmt.Errorf("本地桥端口 %d 被占用，请关闭占用该端口的程序后重试: %w", cfg.Port, err)
	}
	b.cfg = cfg
	b.ln = ln
	// h2c：Connect-RPC 客户端走 HTTP/2 明文；HTTP/1.1 请求同样兼容。
	srv := &http.Server{Handler: h2c.NewHandler(http.HandlerFunc(b.handle), &http2.Server{})}
	b.server = srv
	go func() { _ = srv.Serve(ln) }()
	b.log.log("bridge-start", map[string]any{"port": cfg.Port, "upstream": cfg.BaseURL}, cfg.APIKey, cfg.Token)
	return b.statusLocked("本地桥已启动"), nil
}

// ensureLogFile 创建桥日志文件（目录 0700、文件 0600），启动即
// 落盘，零请求时也能确认桥启动过。
func (b *Bridge) ensureLogFile() {
	if b.logPath == "" {
		return
	}
	if b.log == nil {
		b.log = &bridgeLogger{path: b.logPath}
	}
	b.log.ensureFile()
}

// StopBridge 停止 Bridge。
func (e *Engine) StopBridge() *BridgeStatus {
	if e.bridge == nil {
		return &BridgeStatus{Message: "本地桥未运行"}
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
	return &BridgeStatus{Message: "本地桥已停止"}
}

// BridgeStatus 返回当前状态。
func (e *Engine) BridgeStatus() *BridgeStatus {
	if e.bridge == nil {
		return &BridgeStatus{Message: "本地桥未运行"}
	}
	b := e.bridge
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.server == nil {
		return &BridgeStatus{Message: "本地桥未运行"}
	}
	return b.statusLocked("本地桥运行中")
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
	"/v1/messages":         true, // Anthropic Messages（Claude 桌面映射）
}

func (b *Bridge) handle(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	b.lastReq = time.Now().UnixNano()
	b.mu.Unlock()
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
		if b.handleConnect(w, r, cfg) {
			return
		}
		http.Error(w, `{"error":{"message":"not found"}}`, http.StatusNotFound)
		return
	}
	if !validBridgeToken(r, cfg.Token) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid bridge token"}}`))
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
	if r.URL.Path == "/v1/messages" && cfg.Model != "" {
		body = rewriteMessagesModel(body, cfg.Model)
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

func (b *Bridge) lastRequestAt() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lastReq == 0 {
		return time.Time{}
	}
	return time.Unix(0, b.lastReq)
}
