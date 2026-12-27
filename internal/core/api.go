// Upstream API client: node speed test, model list fetch, connectivity test.
package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// PingResult 是节点测速结果（不带 Key）。
type PingResult struct {
	BaseURL   string `json:"baseUrl"`
	Reachable bool   `json:"reachable"`
	LatencyMS int64  `json:"latencyMs"`
	Status    int    `json:"status"`
	Error     string `json:"error,omitempty"`
}

// TestResult 是连通性测试结果。
type TestResult struct {
	OK       bool   `json:"ok"`
	Status   int    `json:"status"`
	TTFTMS   int64  `json:"ttftMs"` // 首包耗时
	Protocol string `json:"protocol"`
	Message  string `json:"message"`
}

// httpClient 可替换以便测试注入 mock。
var httpClient = &http.Client{Timeout: 30 * time.Second}

// Nodes 返回节点列表：配置了远程地址时尝试拉取，失败回退内置列表。
func (e *Engine) Nodes(ctx context.Context) []Node {
	remote := RemoteNodesURL
	if env := os.Getenv("TOKEN_HELPER_NODES_URL"); env != "" {
		remote = env
	}
	if s, err := e.LoadSettings(); err == nil && s.NodesURL != "" {
		remote = s.NodesURL
	}
	if remote == "" || remote == "off" {
		return BuiltinNodes
	}
	nodes, err := fetchRemoteNodes(ctx, remote)
	if err != nil || len(nodes) == 0 {
		return BuiltinNodes
	}
	return nodes
}

func fetchRemoteNodes(ctx context.Context, rawURL string) ([]Node, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("远程节点列表返回 %d", resp.StatusCode)
	}
	var nodes []Node
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&nodes); err != nil {
		return nil, err
	}
	return ValidateNodes(nodes), nil
}

// PingNode 对节点根地址发 GET 计时，不携带 Key；任何 HTTP 状态都算可达。
func PingNode(ctx context.Context, baseURL string) PingResult {
	base := NormalizeBase(baseURL)
	res := PingResult{BaseURL: base}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/", nil)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	start := time.Now()
	resp, err := httpClient.Do(req)
	res.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = friendlyNetError(err)
		return res
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	res.Reachable = true
	res.Status = resp.StatusCode
	return res
}

// FetchModels 拉取 GET {base}/v1/models 的模型 id 列表。
func FetchModels(ctx context.Context, baseURL, apiKey string) ([]string, error) {
	base := NormalizeBase(baseURL)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("拉取模型列表失败: %s", friendlyNetError(err))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("拉取模型列表失败（HTTP %d）: %s", resp.StatusCode, extractErrorMessage(body, apiKey))
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("模型列表格式无法识别")
	}
	ids := make([]string, 0, len(parsed.Data))
	for _, d := range parsed.Data {
		if d.ID != "" {
			ids = append(ids, d.ID)
		}
	}
	return ids, nil
}

// ProtocolFor 返回某工具连通性测试使用的协议。
func ProtocolFor(tool ToolID) string {
	switch tool {
	case ToolClaude, ToolClaudeDesktop:
		return "anthropic-messages"
	case ToolCodex:
		return "openai-responses"
	default:
		return "openai-chat"
	}
}

// TestConnection 按工具协议发一个最小流式请求，测首包耗时。
// 注意：这是真实请求，会消耗极少量额度；开发测试请用本地 mock。
func TestConnection(ctx context.Context, tool ToolID, baseURL, apiKey, model string) TestResult {
	base := NormalizeBase(baseURL)
	proto := ProtocolFor(tool)
	res := TestResult{Protocol: proto}
	var endpoint string
	var payload map[string]any
	headers := map[string]string{"Content-Type": "application/json"}
	switch proto {
	case "anthropic-messages":
		endpoint = base + "/v1/messages"
		headers["x-api-key"] = apiKey
		headers["anthropic-version"] = "2023-06-01"
		payload = map[string]any{
			"model": model, "max_tokens": 1, "stream": true,
			"messages": []map[string]any{{"role": "user", "content": "ping"}},
		}
	case "openai-responses":
		endpoint = base + "/v1/responses"
		headers["Authorization"] = "Bearer " + apiKey
		payload = map[string]any{"model": model, "input": "ping", "stream": true, "max_output_tokens": 16}
	default:
		endpoint = base + "/v1/chat/completions"
		headers["Authorization"] = "Bearer " + apiKey
		payload = map[string]any{
			"model": model, "stream": true, "max_tokens": 1,
			"messages": []map[string]any{{"role": "user", "content": "ping"}},
		}
	}
	raw, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		res.Message = err.Error()
		return res
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	start := time.Now()
	resp, err := httpClient.Do(req)
	if err != nil {
		res.Message = "连接失败: " + friendlyNetError(err)
		return res
	}
	defer resp.Body.Close()
	res.Status = resp.StatusCode
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		res.Message = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, extractErrorMessage(body, apiKey))
		return res
	}
	// 读首个非空行作为首包。
	reader := bufio.NewReader(resp.Body)
	for {
		line, err := reader.ReadString('\n')
		if strings.TrimSpace(line) != "" {
			res.TTFTMS = time.Since(start).Milliseconds()
			break
		}
		if err != nil {
			res.Message = "响应为空，流式接口可能不兼容"
			return res
		}
	}
	res.OK = true
	res.Message = fmt.Sprintf("连通正常，首包 %dms", res.TTFTMS)
	return res
}

// extractErrorMessage 从错误响应体提取可读信息，并抹掉可能回显的 Key。
func extractErrorMessage(body []byte, apiKey string) string {
	msg := ""
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		msg = parsed.Error.Message
		if msg == "" {
			msg = parsed.Message
		}
	}
	if msg == "" {
		msg = strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
	}
	if apiKey != "" {
		msg = strings.ReplaceAll(msg, apiKey, "***")
	}
	if msg == "" {
		msg = "无错误详情"
	}
	return msg
}

func friendlyNetError(err error) string {
	if ue, ok := err.(*url.Error); ok {
		err = ue.Err
	}
	s := err.Error()
	switch {
	case strings.Contains(s, "no such host"):
		return "域名无法解析，请检查地址或网络"
	case strings.Contains(s, "connection refused"):
		return "连接被拒绝，服务可能未启动或端口不对"
	case strings.Contains(s, "timeout") || strings.Contains(s, "deadline"):
		return "连接超时，请检查网络或换一个节点"
	case strings.Contains(s, "certificate"):
		return "TLS 证书校验失败，请确认地址可信"
	}
	return s
}

// ValidateNodes 校验远程节点列表：只保留 https（或本机 http）地址、
// 名称非空、去重、最多 10 个；不合法条目丢弃。
func ValidateNodes(nodes []Node) []Node {
	seen := map[string]bool{}
	out := []Node{}
	for _, n := range nodes {
		base := NormalizeBase(n.BaseURL)
		name := strings.TrimSpace(n.Name)
		if base == "" || name == "" || seen[base] {
			continue
		}
		u, err := url.Parse(base)
		if err != nil || u.Host == "" {
			continue
		}
		if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")) {
			continue
		}
		seen[base] = true
		out = append(out, Node{Name: name, BaseURL: base})
		if len(out) >= 10 {
			break
		}
	}
	return out
}
