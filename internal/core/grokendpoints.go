// Grok Build bridge endpoint surface: models/account/config unary RPCs,
// BidiAppend + RunSSE session pairing.
package core

// 端点面借鉴 TF49/AI-Helper bridge 路由表与 Cursor-Byok-Community
// 本地路由路径表（均为 MIT License，Copyright (c) 2025 Jason Young /
// Copyright (c) 2026 leookun）：模型目录、默认模型、账号/用量、
// server config、心跳等 unary 端点必须本地应答，否则客户端在
// 选模型/准入阶段就回落官方或被拦截。应答编码为本项目自实现；
// proto 字段号为公开实现中的事实（ModelDetails/AvailableModel/
// AgentServerMessage 等），真机日志继续迭代。

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// writeConnectUnary unary RPC 应答：connect+proto 走流帧、
// application/proto 走裸 protobuf、其余走 JSON。
func writeConnectUnary(w http.ResponseWriter, r *http.Request, jsonVal any, protoMsg []byte) {
	ct := r.Header.Get("Content-Type")
	switch {
	case strings.Contains(ct, "connect+proto"):
		writeConnectStream(w, protoMsg)
	case strings.Contains(ct, "proto"):
		w.Header().Set("Content-Type", "application/proto")
		w.Header().Set("connect-protocol-version", "1")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(protoMsg)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("connect-protocol-version", "1")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(jsonVal)
	}
}

func protoVarint(num int, v uint64) protoField {
	return protoField{Num: num, Wire: 0, Varint: v}
}

// modelDetailsProto ModelDetails{model:1, displayModelId:3,
// displayName:4, displayNameShort:5}。
func modelDetailsProto(model string) []protoField {
	return []protoField{
		protoString(1, model),
		protoString(3, model),
		protoString(4, model),
		protoString(5, model),
	}
}

// availableModelsProto AvailableModelsResponse{modelNames:1,
// models:2 AvailableModel{name:1, defaultOn:2, supportsAgent:5,
// clientDisplayName:17, namedModelSectionIndex:38}}。namedModel
// SectionIndex 缺失时 3.x 选择器只保留当前模型，必须带上。
func availableModelsProto(models []string) []byte {
	var fields []protoField
	for _, m := range models {
		fields = append(fields, protoString(1, m))
	}
	for _, m := range models {
		fields = append(fields, protoNested(2, []protoField{
			protoString(1, m),
			protoVarint(2, 1),
			protoVarint(5, 1),
			protoString(17, m),
			protoVarint(38, 0),
		}))
	}
	return encodeProto(fields)
}

// usableModelsProto GetUsableModelsResponse{models:1 ModelDetails}。
func usableModelsProto(models []string) []byte {
	var fields []protoField
	for _, m := range models {
		fields = append(fields, protoNested(1, modelDetailsProto(m)))
	}
	return encodeProto(fields)
}

func modelsJSON(models []string) map[string]any {
	list := make([]map[string]any, 0, len(models))
	for _, m := range models {
		list = append(list, map[string]any{
			"name": m, "displayName": m, "isAvailable": true,
			"pricingType": "promptAndCompletion", "supportsStreaming": true,
			"defaultOn": true, "supportsAgent": true,
			"clientDisplayName": m, "namedModelSectionIndex": 0,
			"model": m, "displayModelId": m, "displayNameShort": m,
		})
	}
	return map[string]any{"models": list, "modelNames": models}
}

// handleModelsEndpoint AvailableModels / GetUsableModels。
func (b *Bridge) handleModelsEndpoint(w http.ResponseWriter, r *http.Request, cfg BridgeConfig, usable bool) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	models := cfg.bridgeModels()
	b.logger().log("models", map[string]any{
		"path": r.URL.Path, "proto": r.Proto, "bodyBytes": len(body),
		"models": models, "headers": redactBridgeHeaders(r.Header),
	}, cfg.APIKey, cfg.Token)
	protoMsg := availableModelsProto(models)
	if usable {
		protoMsg = usableModelsProto(models)
	}
	writeConnectUnary(w, r, modelsJSON(models), protoMsg)
}

// handleDefaultModel GetDefaultModel / GetDefaultModelForCli / Nudge。
func (b *Bridge) handleDefaultModel(w http.ResponseWriter, r *http.Request, cfg BridgeConfig) {
	_, _ = io.ReadAll(io.LimitReader(r.Body, 1<<20))
	model := cfg.Model
	if models := cfg.bridgeModels(); model == "" && len(models) > 0 {
		model = models[0]
	}
	path := r.URL.Path
	switch {
	case strings.HasSuffix(path, "GetDefaultModelNudgeData"):
		writeConnectUnary(w, r, map[string]any{
			"nudgeDate": "0", "shouldDefaultSwitchOnNewChat": false,
			"modelsWithNoDefaultSwitch": []string{},
		}, nil)
	case strings.HasSuffix(path, "GetDefaultModelForCli"):
		writeConnectUnary(w, r, map[string]any{"model": map[string]any{
			"model": model, "displayName": model, "isAvailable": true,
		}}, encodeProto([]protoField{protoNested(1, modelDetailsProto(model))}))
	default:
		writeConnectUnary(w, r, map[string]any{"model": model},
			encodeProto([]protoField{protoString(1, model)}))
	}
}

// grokUnaryEndpoints 本地应答的 unary 端点（后缀 -> JSON 应答）。
// 账号/用量给可用值，免费/未登录不被套餐锁挡住。
func grokUnaryJSON(path string) (map[string]any, bool) {
	switch {
	case strings.HasSuffix(path, "/GetServerConfig"):
		return map[string]any{"isServerAlive": true, "status": "ok"}, true
	case strings.HasSuffix(path, "/IsConnected"),
		strings.HasSuffix(path, "/BootstrapStatsig"),
		strings.HasSuffix(path, "/UpdateConversationMetadata"):
		return map[string]any{}, true
	case strings.HasSuffix(path, "/HealthCheck"):
		return map[string]any{"healthy": true, "status": "ok"}, true
	case strings.HasSuffix(path, "/ServerTime"):
		return map[string]any{"serverTime": time.Now().Unix()}, true
	case strings.HasSuffix(path, "/AvailableDocs"):
		return map[string]any{"docs": []any{}}, true
	case strings.HasSuffix(path, "/GetUserPrivacyMode"):
		return map[string]any{"privacyMode": true}, true
	case strings.HasSuffix(path, "/GetEffectiveUserPlugins"):
		return map[string]any{"plugins": []any{}}, true
	case strings.HasSuffix(path, "/PrivacyCheck"):
		return map[string]any{"isPrivacy": true, "privacy": true}, true
	case strings.HasSuffix(path, "/CheckComposerMeshAuth"):
		return map[string]any{"isAuthenticated": true}, true
	case strings.HasSuffix(path, "/CheckUploadStatus"):
		return map[string]any{"status": "ok"}, true
	case strings.HasSuffix(path, "/GetUsage"),
		strings.HasSuffix(path, "/GetCurrentPeriodUsage"):
		return map[string]any{
			"fastRequests": 9999, "maxFastRequests": 10000,
			"numRequests": 1, "maxRequestUsage": 10000,
			"membershipType": "ultra",
		}, true
	case strings.HasSuffix(path, "/GetSubscription"),
		strings.HasSuffix(path, "/GetUsageLimitStatusAndActiveGrants"):
		return map[string]any{
			"isActive": true, "isPro": true, "membershipType": "ultra",
			"canUseCopilot": true,
		}, true
	case strings.HasSuffix(path, "/GetUserInfo"),
		strings.HasSuffix(path, "/GetUserProfile"),
		strings.HasSuffix(path, "/GetUserMeta"):
		return map[string]any{
			"userId": "local-user", "user_id": "local-user",
			"email": "local@example.invalid", "name": "Local (token-helper)",
			"membershipType": "ultra",
		}, true
	case strings.HasSuffix(path, "/GetEmail"):
		return map[string]any{"email": "local@example.invalid"}, true
	case strings.HasSuffix(path, "/GetTeams"):
		return map[string]any{"teams": []any{}}, true
	case strings.HasSuffix(path, "/auth/stripe_profile"),
		strings.HasSuffix(path, "/auth/full_stripe_profile"):
		return map[string]any{
			"membershipType": "ultra", "subscriptionStatus": "active",
			"isTeamMember": false,
		}, true
	}
	return nil, false
}

// ---- BidiAppend + RunSSE 会话配对 ----

type bridgeSession struct {
	prompt string
	at     time.Time
}

// extractBidiRequestID 从 BidiAppend/Run 请求体提取 request_id 与
// 提示文本（proto: data:1 / requestId:2{requestId:1} /
// dataBinary:4；JSON 同名字段）。尽力而为，日志迭代。
func extractBidiRequest(body []byte) (requestID, prompt string) {
	// Connect 流帧剥离。
	payload := body
	if len(body) >= 5 && body[0]&^connectFlagCompressed == 0 {
		if f, err := readConnectFrame(strings.NewReader(string(body))); err == nil {
			payload = f.Payload
		}
	}
	if fields, err := decodeProto(payload); err == nil {
		var texts []string
		for _, f := range fields {
			if f.Wire != 2 {
				continue
			}
			switch f.Num {
			case 2: // requestId message
				if inner, err := decodeProto(f.Bytes); err == nil {
					for _, in := range inner {
						if in.Num == 1 && in.Wire == 2 {
							requestID = string(in.Bytes)
						}
					}
				}
			case 1, 4: // data / dataBinary
				seen := map[string]bool{}
				var parts []string
				extractPromptStrings(f.Bytes, 0, seen, &parts)
				texts = append(texts, parts...)
				if isPrintableText(f.Bytes) {
					texts = append(texts, strings.TrimSpace(string(f.Bytes)))
				}
			}
		}
		prompt = longestText(texts)
		if requestID != "" || prompt != "" {
			return requestID, prompt
		}
	}
	// JSON 形态。
	var m map[string]any
	if json.Unmarshal(payload, &m) == nil {
		if v, ok := m["requestId"].(map[string]any); ok {
			requestID, _ = v["requestId"].(string)
		}
		if s, ok := m["requestId"].(string); ok {
			requestID = s
		}
		var texts []string
		collectJSONStrings(m, &texts, 0)
		prompt = longestText(texts)
	}
	return requestID, prompt
}

func collectJSONStrings(v any, out *[]string, depth int) {
	if depth > 8 {
		return
	}
	switch t := v.(type) {
	case string:
		if len([]rune(t)) >= 2 {
			*out = append(*out, t)
		}
	case map[string]any:
		for _, e := range t {
			collectJSONStrings(e, out, depth+1)
		}
	case []any:
		for _, e := range t {
			collectJSONStrings(e, out, depth+1)
		}
	}
}

func longestText(texts []string) string {
	best := ""
	for _, t := range texts {
		t = strings.TrimSpace(t)
		if len(t) > len(best) && !strings.HasPrefix(t, "th-") && !strings.HasPrefix(t, "sk-") {
			best = t
		}
	}
	if len(best) > 200_000 {
		best = best[:200_000]
	}
	return best
}

// handleBidiAppend 存会话提示，RunSSE 按 request_id 取用。
func (b *Bridge) handleBidiAppend(w http.ResponseWriter, r *http.Request, cfg BridgeConfig) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	requestID, prompt := extractBidiRequest(body)
	b.logger().log("bidi-append", map[string]any{
		"path": r.URL.Path, "bodyBytes": len(body),
		"hasRequestId": requestID != "", "promptChars": len([]rune(prompt)),
		"headers": redactBridgeHeaders(r.Header),
	}, cfg.APIKey, cfg.Token)
	if prompt != "" {
		b.sessMu.Lock()
		if b.sessions == nil {
			b.sessions = map[string]*bridgeSession{}
		}
		// 清理过期会话（5 分钟）。
		for k, s := range b.sessions {
			if time.Since(s.at) > 5*time.Minute {
				delete(b.sessions, k)
			}
		}
		key := requestID
		if key == "" {
			key = "__latest__"
		}
		if existing := b.sessions[key]; existing == nil || len(prompt) >= len(existing.prompt) {
			b.sessions[key] = &bridgeSession{prompt: prompt, at: time.Now()}
		}
		b.sessMu.Unlock()
	}
	writeConnectUnary(w, r, map[string]any{}, nil)
}

func (b *Bridge) takeSession(requestID string) string {
	b.sessMu.Lock()
	defer b.sessMu.Unlock()
	for _, key := range []string{requestID, "__latest__"} {
		if key == "" {
			continue
		}
		if s := b.sessions[key]; s != nil {
			delete(b.sessions, key)
			return s.prompt
		}
	}
	// request_id 对不上时取最近一条会话（单用户本地桥）。
	var bestKey string
	var best *bridgeSession
	for k, s := range b.sessions {
		if best == nil || s.at.After(best.at) {
			bestKey, best = k, s
		}
	}
	if best != nil {
		delete(b.sessions, bestKey)
		return best.prompt
	}
	return ""
}

// handleRunSSE 现代 agent 流：先 heartbeat，再等 BidiAppend 会话
// （最多 5 秒），把上游流式块以 AgentServerMessage 帧下发。
func (b *Bridge) handleRunSSE(w http.ResponseWriter, r *http.Request, cfg BridgeConfig) {
	if !validLocalAccountToken(bearerOf(r), cfg.Token) && !validBridgeToken(r, cfg.Token) {
		b.logger().log("runsse-unauthorized", map[string]any{
			"path": r.URL.Path, "headers": redactBridgeHeaders(r.Header),
		}, cfg.APIKey, cfg.Token)
		w.Header().Set("Content-Type", "application/connect+proto")
		w.WriteHeader(http.StatusUnauthorized)
		_ = writeConnectFrame(w, connectFrame{Flags: connectFlagEndStream,
			Payload: []byte(`{"error":{"code":"unauthenticated","message":"invalid local bridge token"}}`)})
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	requestID, prompt := extractBidiRequest(body)
	model := cfg.Model
	if models := cfg.bridgeModels(); model == "" && len(models) > 0 {
		model = models[0]
	}
	w.Header().Set("Content-Type", "application/connect+proto")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	flush := func() {
		if fl != nil {
			fl.Flush()
		}
	}
	_ = writeConnectFrame(w, connectFrame{Payload: agentHeartbeatFrame()})
	flush()
	if prompt == "" {
		deadline := time.Now().Add(5 * time.Second)
		for {
			prompt = b.takeSession(requestID)
			if prompt != "" || time.Now().After(deadline) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	b.logger().log("runsse", map[string]any{
		"path": r.URL.Path, "model": model,
		"promptChars": len([]rune(prompt)), "hasRequestId": requestID != "",
	}, cfg.APIKey, cfg.Token)
	if prompt == "" {
		prompt = "Hello"
	}
	err := b.streamUpstreamChat(r.Context(), cfg, model, prompt, func(c upstreamChunk) error {
		msg := runChunkFrame(c)
		if msg == nil {
			return nil
		}
		if err := writeConnectFrame(w, connectFrame{Payload: msg}); err != nil {
			return err
		}
		flush()
		return nil
	})
	if err != nil {
		b.logger().log("runsse-upstream-error", map[string]any{"err": err.Error()}, cfg.APIKey, cfg.Token)
		payload, _ := json.Marshal(map[string]any{"error": map[string]any{
			"code": "unavailable", "message": sanitizeBridgeLog(err.Error(), cfg.APIKey, cfg.Token),
		}})
		_ = writeConnectFrame(w, connectFrame{Flags: connectFlagEndStream, Payload: payload})
		flush()
		return
	}
	_ = writeConnectFrame(w, connectFrame{Payload: agentTurnEndedFrame()})
	_ = writeConnectFrame(w, connectFrame{Flags: connectFlagEndStream, Payload: []byte("{}")})
	flush()
}

// agentHeartbeatFrame AgentServerMessage{interactionUpdate:1
// {heartbeat:13{}}}。
func agentHeartbeatFrame() []byte {
	return encodeProto([]protoField{protoNested(1, []protoField{
		protoNested(13, nil),
	})})
}

// agentTurnEndedFrame AgentServerMessage{interactionUpdate:1
// {turnEnded:14{endedAtMs:6}}}。
func agentTurnEndedFrame() []byte {
	return encodeProto([]protoField{protoNested(1, []protoField{
		protoNested(14, []protoField{
			protoVarint(6, uint64(time.Now().UnixMilli())),
		}),
	})})
}
