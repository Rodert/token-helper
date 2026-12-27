// Supported-tool detection and one-click configuration writers.
package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// toolDef 描述一个工具的静态信息。
type toolDef struct {
	id       ToolID
	name     string
	canApply bool
	note     string
}

var toolDefs = []toolDef{
	{ToolClaude, "Claude Code", true, ""},
	{ToolClaudeDesktop, "Claude 桌面端", true, ""},
	{ToolCodex, "ChatGPT / Codex", true, ""},
	{ToolWorkBuddy, "WorkBuddy", true, ""},
	{ToolDeepSeek, "DeepSeek Harness", true, ""},
	{ToolGemini, "Gemini CLI", true, ""},
	{ToolOpenCode, "OpenCode", true, ""},
	{ToolCursor, "Grok Build（原 Cursor）", true, ""},
}

// ConfigPath 返回某工具配置文件路径。
func (e *Engine) ConfigPath(tool ToolID) string {
	switch tool {
	case ToolClaude:
		return filepath.Join(e.HomeDir, ".claude", "settings.json")
	case ToolClaudeDesktop:
		// 内部生成的第三方推理（gateway）导入配置；不误写 MCP 配置。
		return e.claudeDesktopConfigPath()
	case ToolCodex:
		return filepath.Join(e.HomeDir, ".codex", "config.toml")
	case ToolDeepSeek:
		return e.dshPatchPath()
	case ToolWorkBuddy:
		return e.workBuddyPath()
	case ToolGemini:
		return filepath.Join(e.HomeDir, ".gemini", ".env")
	case ToolOpenCode:
		return filepath.Join(e.HomeDir, ".config", "opencode", "opencode.json")
	case ToolCursor:
		// 主配置是终端版 ~/.grok/config.toml（一键写入保证可用）；
		// 桌面版三件套摘要另存 AppDir，见 applyCursor。
		return filepath.Join(e.HomeDir, ".grok", "config.toml")
	}
	return ""
}

// workBuddyPath 兼容历史目录 ~/.workbuddy-ai：仅当标准目录不存在而历史目录
// 存在时才用历史路径，否则用标准路径 ~/.workbuddy/models.json。
func (e *Engine) workBuddyPath() string {
	std := filepath.Join(e.HomeDir, ".workbuddy", "models.json")
	legacy := filepath.Join(e.HomeDir, ".workbuddy-ai", "models.json")
	if _, err := os.Stat(std); err == nil {
		return std
	}
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	if _, err := os.Stat(filepath.Join(e.HomeDir, ".workbuddy")); err == nil {
		return std
	}
	if _, err := os.Stat(filepath.Join(e.HomeDir, ".workbuddy-ai")); err == nil {
		return legacy
	}
	return std
}

// Detect 探测全部工具的安装状态与当前配置摘要。
func (e *Engine) Detect() []ToolStatus {
	out := make([]ToolStatus, 0, len(toolDefs))
	for _, d := range toolDefs {
		st := ToolStatus{
			ID: d.id, Name: d.name, CanApply: d.canApply, Note: d.note,
			ConfigPath: e.ConfigPath(d.id), HasBackup: e.HasBackup(d.id),
			Installed: e.detectInstalled(d.id),
		}
		e.fillSummary(&st)
		out = append(out, st)
	}
	return out
}

func (e *Engine) detectInstalled(tool ToolID) bool {
	look := func(names ...string) bool {
		for _, n := range names {
			if _, err := exec.LookPath(n); err == nil {
				return true
			}
		}
		return false
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	home := e.HomeDir
	switch tool {
	case ToolClaude:
		return look("claude") || exists(filepath.Join(home, ".claude"))
	case ToolClaudeDesktop:
		if runtime.GOOS == "darwin" && exists("/Applications/Claude.app") {
			return true
		}
		if runtime.GOOS == "windows" && os.Getenv("LOCALAPPDATA") != "" {
			programs := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")
			return exists(filepath.Join(programs, "Claude", "Claude.exe")) ||
				exists(filepath.Join(os.Getenv("LOCALAPPDATA"), "AnthropicClaude"))
		}
		return look("claude-desktop") || exists(filepath.Join(home, ".config", "Claude"))
	case ToolCodex:
		return look("codex") || exists(filepath.Join(home, ".codex")) ||
			(runtime.GOOS == "darwin" && exists("/Applications/ChatGPT.app"))
	case ToolDeepSeek:
		return look("dsh", "deepseek-harness") || exists(e.dshHome())
	case ToolWorkBuddy:
		return exists(filepath.Join(home, ".workbuddy")) || exists(filepath.Join(home, ".workbuddy-ai")) ||
			(runtime.GOOS == "darwin" && exists("/Applications/WorkBuddy.app"))
	case ToolGemini:
		return look("gemini") || exists(filepath.Join(home, ".gemini"))
	case ToolOpenCode:
		return look("opencode") || exists(filepath.Join(home, ".config", "opencode"))
	case ToolCursor:
		// Grok Build（原 Cursor）：新旧应用名与目录都兼容探测。
		if look("grok", "grok-build", "grokbuild", "cursor") ||
			exists(filepath.Join(home, ".grok")) ||
			exists(filepath.Join(home, ".grok-build")) || exists(filepath.Join(home, ".grokbuild")) ||
			exists(filepath.Join(home, ".cursor")) {
			return true
		}
		if runtime.GOOS == "darwin" {
			return exists("/Applications/Grok Build.app") || exists("/Applications/Cursor.app")
		}
		if runtime.GOOS == "windows" && os.Getenv("LOCALAPPDATA") != "" {
			programs := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")
			return exists(filepath.Join(programs, "Grok Build", "Grok Build.exe")) ||
				exists(filepath.Join(programs, "Cursor", "Cursor.exe"))
		}
		return false
	}
	return false
}

// fillSummary 读取当前配置摘要（地址/模型/是否有 Key），不回传明文 Key。
func (e *Engine) fillSummary(st *ToolStatus) {
	switch st.ID {
	case ToolClaude:
		m, err := readJSONMap(st.ConfigPath)
		if err != nil {
			return
		}
		env, _ := m["env"].(map[string]any)
		st.CurrentBase, _ = env["ANTHROPIC_BASE_URL"].(string)
		st.CurrentModel, _ = env["ANTHROPIC_MODEL"].(string)
		k, _ := env["ANTHROPIC_AUTH_TOKEN"].(string)
		st.HasKey = k != ""
		st.Configured = st.HasKey && st.CurrentBase != ""
	case ToolClaudeDesktop:
		e.fillClaudeDesktopSummary(st)
	case ToolDeepSeek:
		e.fillDeepSeekSummary(st)
	case ToolCodex:
		data, err := os.ReadFile(st.ConfigPath)
		if err != nil {
			return
		}
		sec := tomlSection(string(data), "model_providers.token-helper")
		st.CurrentBase = tomlStringValue(sec, "base_url")
		st.HasKey = tomlStringValue(sec, "experimental_bearer_token") != ""
		st.CurrentModel = tomlStringValue(tomlTopLevel(string(data)), "model")
		st.Configured = st.HasKey
	case ToolWorkBuddy:
		entries, _, err := e.readWorkBuddy(st.ConfigPath)
		if err != nil {
			return
		}
		for _, en := range entries {
			if id, _ := en["id"].(string); strings.HasPrefix(id, "token-helper:") {
				st.Configured = true
				st.CurrentModel, _ = en["name"].(string)
				st.CurrentBase, _ = en["url"].(string)
				k, _ := en["apiKey"].(string)
				st.HasKey = k != ""
				break
			}
		}
	case ToolGemini:
		env := readDotEnv(st.ConfigPath)
		st.CurrentBase = env["GOOGLE_GEMINI_BASE_URL"]
		st.HasKey = env["GEMINI_API_KEY"] != ""
		st.Configured = st.HasKey && st.CurrentBase != ""
	case ToolOpenCode:
		m, err := readJSONMap(st.ConfigPath)
		if err != nil {
			return
		}
		prov, _ := m["provider"].(map[string]any)
		th, _ := prov["token-helper"].(map[string]any)
		opts, _ := th["options"].(map[string]any)
		st.CurrentBase, _ = opts["baseURL"].(string)
		k, _ := opts["apiKey"].(string)
		st.HasKey = k != ""
		st.CurrentModel, _ = m["model"].(string)
		st.Configured = st.HasKey
	case ToolCursor:
		data, err := os.ReadFile(st.ConfigPath)
		if err != nil {
			return
		}
		st.CurrentModel = tomlStringValue(tomlSection(string(data), "models"), "default")
		if st.CurrentModel == "" {
			return
		}
		sec := tomlSection(string(data), "model."+tomlQuote(st.CurrentModel))
		st.CurrentBase = tomlStringValue(sec, "base_url")
		st.HasKey = tomlStringValue(sec, "api_key") != "" || tomlStringValue(sec, "env_key") != ""
		st.Configured = st.HasKey && st.CurrentBase != ""
	}
}

// Apply 把节点/Key/模型合并写入某工具配置：写前备份、原子写、
// 只改托管字段，保留用户其他设置。
func (e *Engine) Apply(req ApplyRequest) (*ApplyResult, error) {
	base := NormalizeBase(req.BaseURL)
	if base == "" || (!strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://")) {
		return nil, fmt.Errorf("API 地址不合法：需要以 http:// 或 https:// 开头")
	}
	if strings.TrimSpace(req.APIKey) == "" {
		return nil, fmt.Errorf("请先填写 API Key")
	}
	if strings.TrimSpace(req.Model) == "" {
		return nil, fmt.Errorf("请先选择模型")
	}
	req.BaseURL = base
	path := e.ConfigPath(req.Tool)
	if path == "" {
		return nil, fmt.Errorf("未知工具: %s", req.Tool)
	}
	backup, err := e.ensureBackup(req.Tool, path)
	if err != nil {
		return nil, fmt.Errorf("备份原配置失败，已取消写入: %w", err)
	}
	// 每次配置/重新配置前另存一个带时间戳的备份版本，可追溯、可恢复任意一版。
	op := "configure"
	if len(e.ListBackupHistory(req.Tool)) > 0 {
		op = "reconfigure"
	}
	if err := e.snapshotBeforeChange(req.Tool, op); err != nil {
		return nil, fmt.Errorf("备份当前配置版本失败，已取消写入: %w", err)
	}
	switch req.Tool {
	case ToolClaude:
		err = e.applyClaude(path, req)
	case ToolClaudeDesktop:
		err = e.applyClaudeDesktop(path, req)
	case ToolDeepSeek:
		err = e.applyDeepSeekHarness(path, req)
	case ToolCodex:
		err = e.applyCodex(path, req)
	case ToolWorkBuddy:
		err = e.applyWorkBuddy(path, req)
	case ToolGemini:
		err = e.applyGemini(path, req)
	case ToolOpenCode:
		err = e.applyOpenCode(path, req)
	case ToolCursor:
		err = e.applyCursor(path, req)
	}
	if err != nil {
		return nil, err
	}
	return &ApplyResult{Tool: req.Tool, ConfigPath: path, BackupPath: backup,
		Message: "配置已写入 " + path + "，重启对应工具后生效"}, nil
}

func (e *Engine) applyClaude(path string, req ApplyRequest) error {
	m, err := readJSONMap(path)
	if err != nil {
		return err
	}
	env, _ := m["env"].(map[string]any)
	if env == nil {
		env = map[string]any{}
	}
	env["ANTHROPIC_BASE_URL"] = req.BaseURL
	env["ANTHROPIC_AUTH_TOKEN"] = req.APIKey
	env["ANTHROPIC_MODEL"] = req.Model
	m["env"] = env
	data, err := marshalJSON(m)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data, 0o600)
}

func (e *Engine) applyCodex(path string, req ApplyRequest) error {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	// 定向文本编辑：保留原 TOML 的注释、顺序与其他段落原样。
	content := string(raw)
	content = tomlSetTopLevel(content, "model", req.Model)
	content = tomlSetTopLevel(content, "model_provider", "token-helper")
	section := "[model_providers.token-helper]\n" +
		"name = \"token-helper\"\n" +
		"base_url = " + tomlQuote(req.BaseURL+"/v1") + "\n" +
		"wire_api = \"responses\"\n" +
		"experimental_bearer_token = " + tomlQuote(req.APIKey) + "\n"
	content = tomlReplaceSection(content, "model_providers.token-helper", section)
	return writeFileAtomic(path, []byte(content), 0o600)
}

// readWorkBuddy 解析 models.json，兼容顶层数组与 {"models":[...]} 两种形态。
// 返回条目列表与原文件是否对象形态。
func (e *Engine) readWorkBuddy(path string) ([]map[string]any, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false, fmt.Errorf("解析 %s 失败（原文件未改动）: %w", path, err)
	}
	toEntries := func(arr []any) []map[string]any {
		out := make([]map[string]any, 0, len(arr))
		for _, item := range arr {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	switch t := v.(type) {
	case []any:
		return toEntries(t), false, nil
	case map[string]any:
		arr, _ := t["models"].([]any)
		return toEntries(arr), true, nil
	}
	return nil, false, fmt.Errorf("%s 格式无法识别（原文件未改动）", path)
}

func (e *Engine) applyWorkBuddy(path string, req ApplyRequest) error {
	entries, objectForm, err := e.readWorkBuddy(path)
	if err != nil {
		return err
	}
	// 移除旧的托管条目（id 前缀 token-helper:），保留用户手动添加的模型。
	kept := make([]map[string]any, 0, len(entries))
	for _, en := range entries {
		if id, _ := en["id"].(string); strings.HasPrefix(id, "token-helper:") {
			continue
		}
		kept = append(kept, en)
	}
	managed := map[string]any{
		"id":                "token-helper:" + req.Model,
		"name":              req.Model,
		"vendor":            "Custom",
		"url":               req.BaseURL + "/v1",
		"apiKey":            req.APIKey,
		"supportsToolCall":  true,
		"supportsImages":    true,
		"supportsReasoning": true,
		"useCustomProtocol": false,
		"maxInputTokens":    json.Number("262144"),
	}
	all := append([]map[string]any{managed}, kept...)
	var data []byte
	if objectForm {
		// 保留对象形态的其他顶层字段。
		m, err := readJSONMap(path)
		if err != nil {
			return err
		}
		m["models"] = all
		data, err = marshalJSON(m)
		if err != nil {
			return err
		}
	} else {
		data, err = marshalJSON(all)
		if err != nil {
			return err
		}
	}
	return writeFileAtomic(path, data, 0o600)
}

func (e *Engine) applyGemini(path string, req ApplyRequest) error {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	content := setDotEnv(string(raw), "GEMINI_API_KEY", req.APIKey)
	content = setDotEnv(content, "GOOGLE_GEMINI_BASE_URL", req.BaseURL)
	return writeFileAtomic(path, []byte(content), 0o600)
}

func (e *Engine) applyOpenCode(path string, req ApplyRequest) error {
	m, err := readJSONMap(path)
	if err != nil {
		return err
	}
	if _, ok := m["$schema"]; !ok {
		m["$schema"] = "https://opencode.ai/config.json"
	}
	prov, _ := m["provider"].(map[string]any)
	if prov == nil {
		prov = map[string]any{}
	}
	prov["token-helper"] = map[string]any{
		"npm":  "@ai-sdk/openai-compatible",
		"name": "token-helper",
		"options": map[string]any{
			"baseURL": req.BaseURL + "/v1",
			"apiKey":  req.APIKey,
		},
		"models": map[string]any{
			req.Model: map[string]any{"name": req.Model},
		},
	}
	m["provider"] = prov
	m["model"] = "token-helper/" + req.Model
	data, err := marshalJSON(m)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data, 0o600)
}

// applyCursor 一键配置 Grok Build（原 Cursor）：与其他工具同一动作，
// 内部消化差异——写终端版 ~/.grok/config.toml 自定义模型保证可用
// （TUI 无需 Grok 登录、不受桌面套餐锁，官方 11-custom-models 格式），
// 同时备好桌面版三件套摘要（辅助小字复制）。桌面版本地桥修补由
// ConfigureGrokBridge 在一键配置时内部完成（默认开启、可手动关、
// 免费/未登录可用，见 grokbundle.go/grokstate.go）。
// 合并写入保留原有 [cli]/[marketplace] 等段与用户自加模型；
// 写前备份/恢复走通用机制（主配置即终端版 config.toml）。
func (e *Engine) applyCursor(path string, req ApplyRequest) error {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	content := string(raw)
	// 清掉旧的 token-helper 托管模型段（换模型时不留残留），保留用户自加段。
	content = tomlRemoveManagedModelSections(content, req.Model)
	content = tomlSetSectionKey(content, "models", "default", req.Model)
	section := "[model." + tomlQuote(req.Model) + "]\n" +
		"# managed by token-helper\n" +
		"model = " + tomlQuote(req.Model) + "\n" +
		"base_url = " + tomlQuote(strings.TrimRight(req.BaseURL, "/")+"/v1") + "\n" +
		"api_backend = \"chat_completions\"\n" +
		"api_key = " + tomlQuote(req.APIKey) + "\n"
	content = tomlReplaceSection(content, "model."+tomlQuote(req.Model), section)
	if err := writeFileAtomic(path, []byte(content), 0o600); err != nil {
		return err
	}
	// 桌面版三件套摘要（不含真实 Key）：界面复制引导用。
	m := map[string]any{
		"mode":     "local-bridge",
		"baseUrl":  strings.TrimRight(req.BaseURL, "/") + "/v1",
		"upstream": req.BaseURL,
		"model":    req.Model,
		"note":     "桌面版默认经本地桥使用你的 API（免费/未登录可用），一键配置自动修补、恢复原样可完全还原。辅助直连三件套：Grok Build 设置 → Models → API Keys 填 OpenAI API Key 并打开 Use OpenAI API Key；开启 Override OpenAI Base URL 填 baseUrl；Add Custom Model 填 model。",
	}
	if req.BridgeToken != "" {
		port := req.BridgePort
		if port <= 0 {
			port = DefaultBridgePort
		}
		m["bridgeBaseUrl"] = fmt.Sprintf("http://127.0.0.1:%d/v1", port)
		m["bridgePort"] = port
		m["bridgeToken"] = req.BridgeToken
	}
	data, err := marshalJSON(m)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(e.AppDir, "cursor_config.json"), data, 0o600)
}
