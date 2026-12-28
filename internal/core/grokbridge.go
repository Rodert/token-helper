// Grok Build desktop bridge: Connect-RPC/h2c simulated backend.
package core

// Grok Build（原 Cursor）桌面版本地桥的协议层。
//
// 背景（2026-12-27 用户定版）：桌面版免费/未登录套餐锁 BYOK，官方路径
// 走不通。方案是本地桥模拟后端 + 修补客户端 state.vscdb 把后端地址
// （cursorAuth/storedServerBackendUrl）指向本机桥（见 grokstate.go），
// 桥把 agent 请求翻译到用户所选节点的 OpenAI 兼容上游。桥默认开启、
// 可在设置里手动关；免费/未登录用户同样可用（本地账号应答不依赖
// Grok 登录）。参考项目只参考行为/协议事实，未复制代码。
//
// 协议面为内部 protobuf（Connect-RPC），无公开 schema：端点路径与
// 字段号基于公开事实与 P0 原型尽力实现，未知端点/字段脱敏记录到
// ~/.token-helper/logs/grok-bridge.jsonl 供真机日志迭代跟版。
// 日志永不记录 API Key / 实例令牌 / 本地令牌明文。

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// ---- Connect-RPC envelope + protobuf wire codec（未知 schema 容忍）----

const (
	connectFlagCompressed = 0x01
	connectFlagEndStream  = 0x02
	maxConnectFrameSize   = 64 << 20
)

type connectFrame struct {
	Flags   byte
	Payload []byte
}

func writeConnectFrame(w io.Writer, f connectFrame) error {
	var hdr [5]byte
	hdr[0] = f.Flags
	binary.BigEndian.PutUint32(hdr[1:], uint32(len(f.Payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(f.Payload)
	return err
}

func readConnectFrame(r io.Reader) (connectFrame, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return connectFrame{}, err
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > maxConnectFrameSize {
		return connectFrame{}, fmt.Errorf("connect frame too large: %d", n)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return connectFrame{}, err
	}
	return connectFrame{Flags: hdr[0], Payload: payload}, nil
}

type protoField struct {
	Num     int
	Wire    int // 0 varint, 1 64-bit, 2 length-delimited, 5 32-bit
	Varint  uint64
	Bytes   []byte
	Fixed64 uint64
	Fixed32 uint32
}

func appendProtoVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func readProtoVarint(b []byte) (uint64, int, error) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i] < 0x80 {
			return v, i + 1, nil
		}
	}
	return 0, 0, errors.New("bad varint")
}

func encodeProto(fields []protoField) []byte {
	var out []byte
	for _, f := range fields {
		out = appendProtoVarint(out, uint64(f.Num<<3|f.Wire))
		switch f.Wire {
		case 0:
			out = appendProtoVarint(out, f.Varint)
		case 1:
			var buf [8]byte
			binary.LittleEndian.PutUint64(buf[:], f.Fixed64)
			out = append(out, buf[:]...)
		case 2:
			out = appendProtoVarint(out, uint64(len(f.Bytes)))
			out = append(out, f.Bytes...)
		case 5:
			var buf [4]byte
			binary.LittleEndian.PutUint32(buf[:], f.Fixed32)
			out = append(out, buf[:]...)
		}
	}
	return out
}

func decodeProto(b []byte) ([]protoField, error) {
	var fields []protoField
	for len(b) > 0 {
		tag, n, err := readProtoVarint(b)
		if err != nil {
			return nil, err
		}
		b = b[n:]
		f := protoField{Num: int(tag >> 3), Wire: int(tag & 7)}
		if f.Num == 0 {
			return nil, errors.New("proto field number 0")
		}
		switch f.Wire {
		case 0:
			v, n, err := readProtoVarint(b)
			if err != nil {
				return nil, err
			}
			f.Varint, b = v, b[n:]
		case 1:
			if len(b) < 8 {
				return nil, io.ErrUnexpectedEOF
			}
			f.Fixed64, b = binary.LittleEndian.Uint64(b), b[8:]
		case 2:
			l, n, err := readProtoVarint(b)
			if err != nil {
				return nil, err
			}
			b = b[n:]
			if uint64(len(b)) < l {
				return nil, io.ErrUnexpectedEOF
			}
			f.Bytes = append([]byte(nil), b[:l]...)
			b = b[l:]
		case 5:
			if len(b) < 4 {
				return nil, io.ErrUnexpectedEOF
			}
			f.Fixed32, b = binary.LittleEndian.Uint32(b), b[4:]
		default:
			return nil, fmt.Errorf("unsupported wire type %d", f.Wire)
		}
		fields = append(fields, f)
	}
	return fields, nil
}

func protoString(num int, s string) protoField {
	return protoField{Num: num, Wire: 2, Bytes: []byte(s)}
}

func protoNested(num int, inner []protoField) protoField {
	return protoField{Num: num, Wire: 2, Bytes: encodeProto(inner)}
}

// ---- 脱敏日志 ----

var (
	reBearer    = regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._\-]+`)
	reAPIKey    = regexp.MustCompile(`sk-[A-Za-z0-9_\-]{8,}`)
	reBridgeTok = regexp.MustCompile(`th-[0-9a-f]{16,}`)
	reJWT       = regexp.MustCompile(`eyJ[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+`)
)

// sanitizeBridgeLog 抹除日志文本中的凭据形态（Key/令牌/JWT）。
func sanitizeBridgeLog(s string, secrets ...string) string {
	for _, sec := range secrets {
		if sec != "" {
			s = strings.ReplaceAll(s, sec, "***")
		}
	}
	s = reBearer.ReplaceAllString(s, "Bearer ***")
	s = reAPIKey.ReplaceAllString(s, "sk-***")
	s = reBridgeTok.ReplaceAllString(s, "th-***")
	s = reJWT.ReplaceAllString(s, "***jwt***")
	return s
}

type bridgeLogger struct {
	mu   sync.Mutex
	path string
}

// ensureFile 创建日志文件本体（不写记录），供桥启动即落盘。
func (l *bridgeLogger) ensureFile() {
	if l == nil || l.path == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		f.Close()
	}
}

func (l *bridgeLogger) log(event string, kv map[string]any, secrets ...string) {
	if l == nil || l.path == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return
	}
	// 简单轮转：超过 5MB 截断重写，避免无限增长。
	if st, err := os.Stat(l.path); err == nil && st.Size() > 5<<20 {
		_ = os.Truncate(l.path, 0)
	}
	rec := map[string]any{"ts": time.Now().Format(time.RFC3339Nano), "event": event}
	for k, v := range kv {
		if s, ok := v.(string); ok {
			v = sanitizeBridgeLog(s, secrets...)
		}
		rec[k] = v
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func redactBridgeHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for k, vs := range h {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "auth") || strings.Contains(lk, "token") ||
			strings.Contains(lk, "key") || strings.Contains(lk, "cookie") {
			out[k] = "<redacted>"
			continue
		}
		out[k] = strings.Join(vs, ",")
	}
	return out
}

// protoShape 汇总帧的字段结构（号/类型/长度）供跟版对照，不落原始字节。
func protoShape(payload []byte) []string {
	fields, err := decodeProto(payload)
	if err != nil {
		return []string{fmt.Sprintf("undecodable:%dB", len(payload))}
	}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f.Wire == 2 {
			out = append(out, fmt.Sprintf("%d:bytes(%d)", f.Num, len(f.Bytes)))
		} else {
			out = append(out, fmt.Sprintf("%d:wire%d", f.Num, f.Wire))
		}
	}
	return out
}

// ---- 本地账号令牌（注入客户端，兼作桥实例令牌校验）----

// localAccountToken 构造 JWT 形态的本地令牌：签名段即桥实例令牌，
// 桥据此校验请求来自被修补的客户端；不含真实 Key。
func localAccountToken(instanceToken, typ string) string {
	enc := func(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
	header := enc([]byte(`{"alg":"none","typ":"JWT"}`))
	payload, _ := json.Marshal(map[string]any{
		"iss": "cursor-client", "sub": "local-user", "typ": typ,
		"email": "local@example.invalid", "exp": 4102444800, // 2100-01-01
	})
	return header + "." + enc(payload) + "." + instanceToken
}

// validLocalAccountToken 校验 bearer 是本机签发的本地令牌或实例令牌本身。
func validLocalAccountToken(bearer, instanceToken string) bool {
	if bearer == "" || instanceToken == "" {
		return false
	}
	if bearer == instanceToken {
		return true
	}
	parts := strings.Split(bearer, ".")
	return len(parts) == 3 && parts[2] == instanceToken
}

func bearerOf(r *http.Request) string {
	return strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
}

// ---- Connect 端点应答 ----

// bridgeModels 返回要注入客户端选择器的模型列表。
func (cfg BridgeConfig) bridgeModels() []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range append([]string{cfg.Model}, cfg.Models...) {
		m = strings.TrimSpace(m)
		if m != "" && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

func isConnectJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Content-Type"), "json")
}

func writeConnectStream(w http.ResponseWriter, msgs ...[]byte) {
	w.Header().Set("Content-Type", "application/connect+proto")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	for _, m := range msgs {
		_ = writeConnectFrame(w, connectFrame{Payload: m})
		if fl != nil {
			fl.Flush()
		}
	}
	_ = writeConnectFrame(w, connectFrame{Flags: connectFlagEndStream, Payload: []byte("{}")})
	if fl != nil {
		fl.Flush()
	}
}

// handleConnect 路由模拟后端端点；返回 false 表示不是 Connect 路径。
func (b *Bridge) handleConnect(w http.ResponseWriter, r *http.Request, cfg BridgeConfig) bool {
	path := r.URL.Path
	switch {
	case strings.HasSuffix(path, "/GetMe"):
		b.handleGetMe(w, r, cfg)
	case strings.HasSuffix(path, "/AvailableModels"):
		b.handleAvailableModels(w, r, cfg)
	case strings.HasSuffix(path, "/Run"):
		b.handleAgentRun(w, r, cfg)
	default:
		// 形似 Connect-RPC 的未知端点：脱敏记录 + 空流应答，不硬失败，
		// 日志供真机迭代补齐端点面。非 RPC 路径交回上层 404。
		if !strings.Contains(path, ".v1.") && !strings.Contains(path, "Service/") {
			return false
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		b.logger().log("unknown-endpoint", map[string]any{
			"method": r.Method, "path": path, "proto": r.Proto,
			"headers": redactBridgeHeaders(r.Header), "bodyBytes": len(body),
		}, cfg.APIKey, cfg.Token)
		if isConnectJSON(r) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}"))
			return true
		}
		writeConnectStream(w)
	}
	return true
}

func (b *Bridge) logger() *bridgeLogger {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.log == nil {
		b.log = &bridgeLogger{path: b.logPath}
	}
	return b.log
}

// handleGetMe 给出可用账号状态：免费/未登录用户不依赖 Grok 登录，
// 本地账号一律可用。字段号为基于公开事实的尽力猜测，真机日志迭代。
func (b *Bridge) handleGetMe(w http.ResponseWriter, r *http.Request, cfg BridgeConfig) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	b.logger().log("getme", map[string]any{
		"path": r.URL.Path, "proto": r.Proto, "bodyBytes": len(body),
		"headers": redactBridgeHeaders(r.Header),
	}, cfg.APIKey, cfg.Token)
	if isConnectJSON(r) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"userId": "local-user", "email": "local@example.invalid",
			"name": "Local (token-helper)", "membershipType": "pro",
			"isTeamMember": false,
		})
		return
	}
	msg := encodeProto([]protoField{
		protoString(1, "local-user"),            // user id（猜测）
		protoString(2, "local@example.invalid"), // email（猜测）
		protoString(3, "Local (token-helper)"),  // name（猜测）
		protoString(4, "pro"),                   // membership type（猜测）
	})
	writeConnectStream(w, msg)
}

// handleAvailableModels 把用户模型注入客户端模型选择器。
func (b *Bridge) handleAvailableModels(w http.ResponseWriter, r *http.Request, cfg BridgeConfig) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	models := cfg.bridgeModels()
	b.logger().log("available-models", map[string]any{
		"path": r.URL.Path, "proto": r.Proto, "bodyBytes": len(body),
		"models": models, "headers": redactBridgeHeaders(r.Header),
	}, cfg.APIKey, cfg.Token)
	if isConnectJSON(r) {
		list := make([]map[string]any, 0, len(models))
		for _, m := range models {
			list = append(list, map[string]any{"name": m, "displayName": m})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"models": list})
		return
	}
	fields := make([]protoField, 0, len(models))
	for _, m := range models {
		fields = append(fields, protoNested(1, []protoField{
			protoString(1, m), // model name（猜测）
			protoString(2, m), // display name（猜测）
		}))
	}
	writeConnectStream(w, encodeProto(fields))
}

// ---- Agent Run 双向流翻译 ----

// extractPromptStrings 递归提取帧内可打印字符串（未知 schema 下的
// 尽力提示提取）：去重、过滤过短与凭据形态、按长度降序取前若干。
func extractPromptStrings(payload []byte, depth int, seen map[string]bool, out *[]string) {
	if depth > 6 {
		return
	}
	fields, err := decodeProto(payload)
	if err != nil {
		return
	}
	for _, f := range fields {
		if f.Wire != 2 || len(f.Bytes) == 0 {
			continue
		}
		if isPrintableText(f.Bytes) {
			s := strings.TrimSpace(string(f.Bytes))
			if len([]rune(s)) >= 2 && !seen[s] &&
				!strings.HasPrefix(s, "th-") && !strings.HasPrefix(s, "sk-") {
				seen[s] = true
				*out = append(*out, s)
			}
			continue
		}
		extractPromptStrings(f.Bytes, depth+1, seen, out)
	}
}

func isPrintableText(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, c := range string(b) {
		if c < 0x20 && c != '\n' && c != '\t' && c != '\r' {
			return false
		}
	}
	return true
}

// promptFromFrames 把客户端帧拼成上游 user 消息（尽力而为）。
func promptFromFrames(frames []connectFrame) string {
	seen := map[string]bool{}
	var parts []string
	for _, f := range frames {
		if f.Flags&connectFlagEndStream != 0 {
			continue
		}
		extractPromptStrings(f.Payload, 0, seen, &parts)
	}
	// 长文本更可能是真实提示/上下文；短标识符排后并截断总量。
	sort.SliceStable(parts, func(i, j int) bool { return len(parts[i]) > len(parts[j]) })
	joined := strings.Join(parts, "\n")
	if len(joined) > 200_000 {
		joined = joined[:200_000]
	}
	return strings.TrimSpace(joined)
}

type upstreamChunk struct {
	Text      string
	Reasoning string
	ToolID    string
	ToolName  string
	ToolArgs  string
	Done      bool
}

// streamUpstreamChat 调上游 OpenAI 兼容 chat/completions 流式接口，
// 逐块回调文本/推理/工具调用。真实 Key 只发往用户所选节点。
func (b *Bridge) streamUpstreamChat(ctx context.Context, cfg BridgeConfig, model, prompt string, yield func(upstreamChunk) error) error {
	reqBody, _ := json.Marshal(map[string]any{
		"model": model, "stream": true,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	})
	url := cfg.BaseURL + "/v1/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(reqBody)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	resp, err := b.client.Do(req)
	if err != nil {
		return errors.New(sanitizeBridgeLog(friendlyNetError(err), cfg.APIKey, cfg.Token))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("upstream status %d: %s", resp.StatusCode,
			sanitizeBridgeLog(strings.TrimSpace(string(snippet)), cfg.APIKey, cfg.Token))
	}
	type sseDelta struct {
		Choices []struct {
			Delta struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			return yield(upstreamChunk{Done: true})
		}
		var d sseDelta
		if err := json.Unmarshal([]byte(data), &d); err != nil {
			continue // 跳过无法识别的块，不中断流
		}
		for _, c := range d.Choices {
			if c.Delta.ReasoningContent != "" {
				if err := yield(upstreamChunk{Reasoning: c.Delta.ReasoningContent}); err != nil {
					return err
				}
			}
			if c.Delta.Content != "" {
				if err := yield(upstreamChunk{Text: c.Delta.Content}); err != nil {
					return err
				}
			}
			for _, tc := range c.Delta.ToolCalls {
				if err := yield(upstreamChunk{ToolID: tc.ID, ToolName: tc.Function.Name, ToolArgs: tc.Function.Arguments}); err != nil {
					return err
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return yield(upstreamChunk{Done: true})
}

// runChunkFrame 把上游块编码为客户端帧（字段号猜测，真机迭代）。
func runChunkFrame(c upstreamChunk) []byte {
	switch {
	case c.Text != "":
		return encodeProto([]protoField{protoNested(1, []protoField{protoString(1, c.Text)})})
	case c.Reasoning != "":
		return encodeProto([]protoField{protoNested(3, []protoField{protoString(1, c.Reasoning)})})
	case c.ToolName != "" || c.ToolArgs != "":
		return encodeProto([]protoField{protoNested(2, []protoField{
			protoString(1, c.ToolID), protoString(2, c.ToolName), protoString(3, c.ToolArgs),
		})})
	}
	return nil
}

// handleAgentRun 处理 agent.v1.AgentService/Run 双向流：读客户端帧、
// 翻译到上游、流式回帧。Run 消耗上游额度，强制实例令牌校验。
func (b *Bridge) handleAgentRun(w http.ResponseWriter, r *http.Request, cfg BridgeConfig) {
	if !validLocalAccountToken(bearerOf(r), cfg.Token) &&
		!validBridgeToken(r, cfg.Token) {
		b.logger().log("run-unauthorized", map[string]any{
			"path": r.URL.Path, "headers": redactBridgeHeaders(r.Header),
		}, cfg.APIKey, cfg.Token)
		w.Header().Set("Content-Type", "application/connect+proto")
		w.WriteHeader(http.StatusUnauthorized)
		_ = writeConnectFrame(w, connectFrame{Flags: connectFlagEndStream,
			Payload: []byte(`{"error":{"code":"unauthenticated","message":"invalid local bridge token"}}`)})
		return
	}
	var frames []connectFrame
	for {
		f, err := readConnectFrame(r.Body)
		if err != nil {
			break
		}
		frames = append(frames, f)
		if f.Flags&connectFlagEndStream != 0 {
			break
		}
	}
	shapes := make([][]string, 0, len(frames))
	for _, f := range frames {
		shapes = append(shapes, protoShape(f.Payload))
	}
	prompt := promptFromFrames(frames)
	model := cfg.Model
	if models := cfg.bridgeModels(); len(models) > 0 && model == "" {
		model = models[0]
	}
	b.logger().log("run", map[string]any{
		"path": r.URL.Path, "proto": r.Proto, "frames": len(frames),
		"shapes": shapes, "model": model, "promptChars": len([]rune(prompt)),
		"headers": redactBridgeHeaders(r.Header),
	}, cfg.APIKey, cfg.Token)
	if prompt == "" {
		prompt = "Hello"
	}
	w.Header().Set("Content-Type", "application/connect+proto")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	err := b.streamUpstreamChat(r.Context(), cfg, model, prompt, func(c upstreamChunk) error {
		msg := runChunkFrame(c)
		if msg == nil {
			return nil
		}
		if err := writeConnectFrame(w, connectFrame{Payload: msg}); err != nil {
			return err
		}
		if fl != nil {
			fl.Flush()
		}
		return nil
	})
	if err != nil {
		b.logger().log("run-upstream-error", map[string]any{"err": err.Error()}, cfg.APIKey, cfg.Token)
		payload, _ := json.Marshal(map[string]any{"error": map[string]any{
			"code": "unavailable", "message": sanitizeBridgeLog(err.Error(), cfg.APIKey, cfg.Token),
		}})
		_ = writeConnectFrame(w, connectFrame{Flags: connectFlagEndStream, Payload: payload})
		return
	}
	_ = writeConnectFrame(w, connectFrame{Flags: connectFlagEndStream, Payload: []byte("{}")})
	if fl != nil {
		fl.Flush()
	}
}

// ---- 默认开启 / 手动关状态机 ----

// BridgeEnabledOrDefault 桥默认开启；只有用户手动关过（显式 false）才关。
func (s *Settings) BridgeEnabledOrDefault() bool {
	return s.BridgeEnabled == nil || *s.BridgeEnabled
}

// AutoStartBridge 应用启动时调用：桥开启（默认）且已有节点+Key 配置
// 时自动启动；未配置或用户手动关过则静默不启动。
func (e *Engine) AutoStartBridge() (*BridgeStatus, error) {
	s, err := e.LoadSettings()
	if err != nil || !s.BridgeEnabledOrDefault() {
		return nil, err
	}
	if NormalizeBase(s.BaseURL) == "" || strings.TrimSpace(s.APIKey) == "" {
		return nil, nil
	}
	st, err := e.startBridgeFromSettings(s, s.BaseURL, s.APIKey, s.Model)
	if err == nil && st != nil {
		// 客户端更新覆盖修补后自愈（曾修补且未生效、客户端未运行）。
		if s2, lerr := e.LoadSettings(); lerr == nil {
			e.HealGrokDesktopIfNeeded(s2)
		}
	}
	return st, err
}

func (e *Engine) startBridgeFromSettings(s *Settings, baseURL, apiKey, model string) (*BridgeStatus, error) {
	token := s.BridgeToken
	if token == "" {
		token = GenerateBridgeToken()
	}
	st, err := e.StartBridge(BridgeConfig{
		BaseURL: baseURL, APIKey: apiKey, Model: model, Token: token, Port: DefaultBridgePort,
	})
	if err != nil {
		return nil, err
	}
	s.BridgeToken = st.Token
	s.BridgePort = st.Port
	_ = e.SaveSettings(s)
	return st, nil
}

// ConfigureGrokBridge 一键配置 Grok Build 时调用：确保桥开启并启动、
// 修补桌面客户端指向本地桥。桌面端未安装/未找到状态库时返回 warning
// （终端版配置已由 Apply 写好，不阻塞）；客户端运行中返回明确错误
// 提示先退出后重新一键配置。
func (e *Engine) ConfigureGrokBridge(baseURL, apiKey, model string) (st *BridgeStatus, warning string, err error) {
	s, err := e.LoadSettings()
	if err != nil {
		return nil, "", err
	}
	enabled := true
	s.BridgeEnabled = &enabled
	st, err = e.startBridgeFromSettings(s, baseURL, apiKey, model)
	if err != nil {
		return nil, "", err
	}
	if perr := e.PatchGrokDesktop(st.Token, st.Port, model); perr != nil {
		if errors.Is(perr, ErrGrokDesktopNotFound) {
			return st, "未找到 Grok Build 桌面版状态库，已写好终端版配置；安装桌面版后重新一键配置即可", nil
		}
		return st, "", perr
	}
	return st, "", nil
}

// SetGrokBridgeEnabled 设置开关：默认开，用户可手动关。
// 关：先还原客户端指向官方（逐字恢复快照键），再停桥并持久化关闭；
// 客户端运行中无法还原时报错且状态不变（桥保持运行），提示先退出。
// 开：按已保存节点+Key 启动桥并修补客户端；未配置时只持久化开关。
func (e *Engine) SetGrokBridgeEnabled(enabled bool) (*BridgeStatus, error) {
	s, err := e.LoadSettings()
	if err != nil {
		return nil, err
	}
	if !enabled {
		if rerr := e.RestoreGrokDesktop(); rerr != nil && !errors.Is(rerr, ErrGrokDesktopNotFound) {
			return e.BridgeStatus(), rerr
		}
		st := e.StopBridge()
		off := false
		s.BridgeEnabled = &off
		if err := e.SaveSettings(s); err != nil {
			return st, err
		}
		st.Message = "本地桥已关闭，Grok Build 已还原指向官方"
		return st, nil
	}
	on := true
	s.BridgeEnabled = &on
	if NormalizeBase(s.BaseURL) == "" || strings.TrimSpace(s.APIKey) == "" {
		if err := e.SaveSettings(s); err != nil {
			return nil, err
		}
		return &BridgeStatus{Message: "本地桥已开启，填好节点与 Key 并一键配置 Grok Build 后自动启动"}, nil
	}
	st, warning, err := e.ConfigureGrokBridge(s.BaseURL, s.APIKey, s.Model)
	if err != nil {
		return st, err
	}
	if warning != "" {
		st.Message = warning
	}
	return st, nil
}

// rewriteMessagesModel 把 Anthropic Messages 请求的 model 改写为用户
// 模型（Claude 桌面端只认角色名，经本地桥映射到真实模型）。
func rewriteMessagesModel(body []byte, model string) []byte {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return body
	}
	if _, ok := m["model"]; !ok {
		return body
	}
	m["model"] = model
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// EnsureBridge 确保本地桥已启动（Claude 桌面映射等场景复用）。
func (e *Engine) EnsureBridge(baseURL, apiKey, model string) (*BridgeStatus, error) {
	s, err := e.LoadSettings()
	if err != nil {
		return nil, err
	}
	return e.startBridgeFromSettings(s, baseURL, apiKey, model)
}
