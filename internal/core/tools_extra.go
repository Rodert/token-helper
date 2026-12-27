// Claude Desktop and DeepSeek Harness one-click configuration writers.
// Both cards behave exactly like every other tool (detect / apply / test /
// restore); their format differences are handled here, invisibly to users.
package core

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// --- Claude 桌面端 -------------------------------------------------------
//
// 一键配置直接写入生效（差异内部消化，零手动步骤；只提示重启客户端）。
// 行为参考 cc-switch 公开文档（只参考行为，不抄代码）：Claude 桌面端
// 第三方推理（3P）profile 在独立目录 Claude-3p/ 下：
//   - Claude/claude_desktop_config.json 与 Claude-3p/claude_desktop_config.json
//     的 deploymentMode="3p"（合并写入，保留 mcpServers/preferences）；
//   - Claude-3p/configLibrary/_meta.json 的 appliedId 指向配置条目；
//   - Claude-3p/configLibrary/<uuid>.json 平键：inferenceProvider=gateway、
//     inferenceGatewayBaseUrl/ApiKey/AuthScheme、inferenceModels 等。
// 模型为 claude-* 角色 ID 时直连节点（Anthropic Messages）；非角色模型
// 走本地桥映射（桥把角色名翻译为用户模型，见 bridge.go /v1/messages）。
// 全部文件先备份，「恢复原样」逐字还原（含删除原本不存在的文件）。

const claudeDesktopProfileID = "00000000-0000-4000-8000-000000189690"

// claudeDesktopDirs 返回主 profile 与 3P profile 目录。
func (e *Engine) claudeDesktopDirs() (mainDir, p3Dir string) {
	if e.ClaudeDesktopDir != "" { // 测试注入：其下 Claude/ 与 Claude-3p/
		return filepath.Join(e.ClaudeDesktopDir, "Claude"), filepath.Join(e.ClaudeDesktopDir, "Claude-3p")
	}
	switch runtime.GOOS {
	case "darwin":
		base := filepath.Join(e.HomeDir, "Library", "Application Support")
		return filepath.Join(base, "Claude"), filepath.Join(base, "Claude-3p")
	case "windows":
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			local = filepath.Join(e.HomeDir, "AppData", "Local")
		}
		return filepath.Join(local, "Claude"), filepath.Join(local, "Claude-3p")
	default:
		base := filepath.Join(e.HomeDir, ".config")
		return filepath.Join(base, "Claude"), filepath.Join(base, "Claude-3p")
	}
}

func (e *Engine) claudeDesktopConfigPath() string {
	_, p3 := e.claudeDesktopDirs()
	return filepath.Join(p3, "claude_desktop_config.json")
}

func (e *Engine) claudeDesktopProfilePath() string {
	_, p3 := e.claudeDesktopDirs()
	return filepath.Join(p3, "configLibrary", claudeDesktopProfileID+".json")
}

// isClaudeRoleModel 桌面端可直连的角色模型 ID（sonnet/opus/haiku/fable）。
func isClaudeRoleModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	m = strings.TrimPrefix(m, "anthropic/")
	for _, role := range []string{"claude-sonnet-", "claude-opus-", "claude-haiku-", "claude-fable-"} {
		if strings.HasPrefix(m, role) {
			return true
		}
	}
	return false
}

func claudeRoleTier(model string) string {
	m := strings.ToLower(model)
	for _, role := range []string{"opus", "haiku", "fable", "sonnet"} {
		if strings.Contains(m, role) {
			return role
		}
	}
	return "sonnet"
}

func (e *Engine) applyClaudeDesktop(path string, req ApplyRequest) error {
	mainDir, p3Dir := e.claudeDesktopDirs()
	mainConfig := filepath.Join(mainDir, "claude_desktop_config.json")
	metaPath := filepath.Join(p3Dir, "configLibrary", "_meta.json")
	profilePath := e.claudeDesktopProfilePath()
	if err := e.ensureExtraFilesBackup(ToolClaudeDesktop, []string{mainConfig, metaPath, profilePath}); err != nil {
		return fmt.Errorf("备份 Claude 桌面端配置失败，已取消写入: %w", err)
	}
	// 直连或本地桥映射
	baseURL, apiKey := req.BaseURL, req.APIKey
	var models []map[string]any
	if isClaudeRoleModel(req.Model) {
		models = []map[string]any{{
			"name": req.Model, "labelOverride": req.Model,
			"anthropicFamilyTier": claudeRoleTier(req.Model),
		}}
	} else {
		// 非角色模型：桌面端只认角色名，经本地桥映射到用户模型。
		port := req.BridgePort
		if port <= 0 {
			port = DefaultBridgePort
		}
		baseURL = fmt.Sprintf("http://127.0.0.1:%d", port)
		apiKey = req.BridgeToken
		if apiKey == "" {
			return fmt.Errorf("本地桥未启动，无法为 Claude 桌面端映射模型 %s", req.Model)
		}
		for _, role := range []string{"sonnet", "opus", "haiku"} {
			models = append(models, map[string]any{
				"name": "claude-" + role + "-4-5", "labelOverride": req.Model,
				"anthropicFamilyTier": role,
			})
		}
	}
	profile := map[string]any{
		"inferenceProvider":            "gateway",
		"inferenceCredentialKind":      "static",
		"inferenceGatewayBaseUrl":      baseURL,
		"inferenceGatewayApiKey":       apiKey,
		"inferenceGatewayAuthScheme":   "bearer",
		"disableDeploymentModeChooser": true,
		"deploymentDisplayName":        "token-helper",
		"modelDiscoveryEnabled":        false,
		"inferenceModels":              models,
		"chatTabEnabled":               true,
	}
	data, err := marshalJSON(profile)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(profilePath, data, 0o600); err != nil {
		return err
	}
	// _meta.json：合并 entries，appliedId 指向我们的条目，保留其他条目。
	meta, err := readJSONMap(metaPath)
	if err != nil {
		return err
	}
	entries, _ := meta["entries"].([]any)
	found := false
	for _, en := range entries {
		if m, ok := en.(map[string]any); ok && m["id"] == claudeDesktopProfileID {
			found = true
		}
	}
	if !found {
		entries = append(entries, map[string]any{"id": claudeDesktopProfileID, "name": "token-helper"})
	}
	meta["entries"] = entries
	meta["appliedId"] = claudeDesktopProfileID
	data, err = marshalJSON(meta)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(metaPath, data, 0o600); err != nil {
		return err
	}
	// deploymentMode=3p 写主 + 3P 两个 config（合并保留其他字段）。
	for _, cfgPath := range []string{mainConfig, path} {
		m, err := readJSONMap(cfgPath)
		if err != nil {
			return err
		}
		m["deploymentMode"] = "3p"
		data, err := marshalJSON(m)
		if err != nil {
			return err
		}
		if err := writeFileAtomic(cfgPath, data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) fillClaudeDesktopSummary(st *ToolStatus) {
	m, err := readJSONMap(e.claudeDesktopProfilePath())
	if err != nil {
		return
	}
	st.CurrentBase, _ = m["inferenceGatewayBaseUrl"].(string)
	if models, ok := m["inferenceModels"].([]any); ok && len(models) > 0 {
		if first, ok := models[0].(map[string]any); ok {
			st.CurrentModel, _ = first["labelOverride"].(string)
			if st.CurrentModel == "" {
				st.CurrentModel, _ = first["name"].(string)
			}
		}
	}
	k, _ := m["inferenceGatewayApiKey"].(string)
	st.HasKey = k != ""
	st.Configured = st.HasKey && st.CurrentBase != ""
}

// --- DeepSeek Harness ----------------------------------------------------
//
// $DSH_HOME（默认 ~/.dsh）profiles/web/cordis.patch.yml 里 llm-pi-ai
// provider（displayName/apiKeyEnv/api/baseURL/models）+ agent-default-model；
// 密钥在 ~/.dsh/.credentials.yaml（version:1 / refs）。合并写入保留已有
// provider 与其他 YAML 段；两个文件都备份、恢复回原样。

const dshEnvKey = "TOKEN_HELPER_API_KEY"

func (e *Engine) dshHome() string {
	if v := strings.TrimSpace(os.Getenv("DSH_HOME")); v != "" {
		return v
	}
	return filepath.Join(e.HomeDir, ".dsh")
}

func (e *Engine) dshPatchPath() string {
	return filepath.Join(e.dshHome(), "profiles", "web", "cordis.patch.yml")
}

func (e *Engine) dshCredentialsPath() string {
	return filepath.Join(e.dshHome(), ".credentials.yaml")
}

func (e *Engine) applyDeepSeekHarness(path string, req ApplyRequest) error {
	credPath := e.dshCredentialsPath()
	if err := e.ensureExtraBackup(ToolDeepSeek, credPath); err != nil {
		return fmt.Errorf("备份原密钥文件失败，已取消写入: %w", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	content := yamlUpsertDSHProvider(string(raw), req)
	content = yamlUpsertAgentDefault(content, req.Model)
	if err := writeFileAtomic(path, []byte(content), 0o600); err != nil {
		return err
	}
	credRaw, err := os.ReadFile(credPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return writeFileAtomic(credPath, []byte(yamlUpsertCredential(string(credRaw), dshEnvKey, req.APIKey)), 0o600)
}

func (e *Engine) fillDeepSeekSummary(st *ToolStatus) {
	data, err := os.ReadFile(st.ConfigPath)
	if err != nil {
		return
	}
	content := string(data)
	st.CurrentBase = yamlValueInBlock(content, "token-helper", "baseURL")
	st.CurrentModel = yamlValueInBlock(content, "agent-default-model", "model")
	if cred, err := os.ReadFile(e.dshCredentialsPath()); err == nil {
		st.HasKey = yamlValueInBlock(string(cred), "refs", dshEnvKey) != ""
	}
	st.Configured = st.HasKey && st.CurrentBase != ""
}

// --- 附加文件备份（主配置之外的第二个文件，如 .credentials.yaml）----------

func (e *Engine) extraBackupPath(tool ToolID) string {
	return filepath.Join(e.BackupDir(), string(tool), "extra-original")
}

// ensureExtraBackup 首次修改附加文件前快照原值；已有快照不覆盖。
// 快照文件存在即代表已记录；原文件不存在时快照内容为空且另有标记文件。
func (e *Engine) ensureExtraBackup(tool ToolID, path string) error {
	snap := e.extraBackupPath(tool)
	if _, err := os.Stat(snap); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(snap), 0o700); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := writeFileAtomic(snap+".existed", []byte("1"), 0o600); err != nil {
			return err
		}
		return writeFileAtomic(snap, data, 0o600)
	case os.IsNotExist(err):
		return writeFileAtomic(snap, nil, 0o600)
	default:
		return err
	}
}

// restoreExtraBackup 把附加文件恢复到首次修改前；无快照时无操作。
func (e *Engine) restoreExtraBackup(tool ToolID, path string) {
	snap := e.extraBackupPath(tool)
	data, err := os.ReadFile(snap)
	if err != nil {
		return
	}
	if _, err := os.Stat(snap + ".existed"); err == nil {
		_ = writeFileAtomic(path, data, 0o600)
	} else {
		_ = os.Remove(path)
	}
}

// --- YAML 定向文本编辑（保留注释、顺序与已有段）---------------------------

var yamlKeyLine = regexp.MustCompile(`^(\s*)([A-Za-z0-9_.\-]+):\s*(.*?)\s*$`)

func yamlQuote(s string) string { return strconv.Quote(s) }

func yamlUnquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' {
		if v, err := strconv.Unquote(s); err == nil {
			return v
		}
	}
	return strings.Trim(s, `'"`)
}

// yamlBlockRange 返回顶层 key 所在块的行范围 [start, end)。
func yamlBlockRange(lines []string, key string) (int, int, bool) {
	start := -1
	for i, ln := range lines {
		m := yamlKeyLine.FindStringSubmatch(ln)
		if m == nil || m[1] != "" {
			continue
		}
		if start >= 0 {
			return start, i, true
		}
		if m[2] == key {
			start = i
		}
	}
	if start >= 0 {
		return start, len(lines), true
	}
	return 0, 0, false
}

// yamlValueInBlock 读取某块（任意层级 key）下直接子键的值。
func yamlValueInBlock(content, blockKey, childKey string) string {
	lines := strings.Split(content, "\n")
	inBlock := false
	blockIndent := 0
	for _, ln := range lines {
		m := yamlKeyLine.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		indent := len(m[1])
		if inBlock && indent <= blockIndent {
			inBlock = false
		}
		if !inBlock && m[2] == blockKey {
			inBlock = true
			blockIndent = indent
			continue
		}
		if inBlock && m[2] == childKey {
			return yamlUnquote(m[3])
		}
	}
	return ""
}

func dshProviderBlock(indent string, req ApplyRequest) []string {
	base := strings.TrimRight(req.BaseURL, "/") + "/v1"
	return []string{
		indent + "token-helper:",
		indent + "  displayName: " + yamlQuote("token-helper"),
		indent + "  apiKeyEnv: " + yamlQuote(dshEnvKey),
		indent + "  api: " + yamlQuote("openai-completions"),
		indent + "  baseURL: " + yamlQuote(base),
		indent + "  models:",
		indent + "    - id: " + yamlQuote(req.Model),
		indent + "      name: " + yamlQuote(req.Model),
	}
}

// yamlUpsertDSHProvider 把 token-helper provider 合并进 llm-pi-ai.providers，
// 保留已有 provider 与其他段；无 llm-pi-ai 时在文末追加整段。
func yamlUpsertDSHProvider(content string, req ApplyRequest) string {
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	start, end, ok := yamlBlockRange(lines, "llm-pi-ai")
	if !ok {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, "llm-pi-ai:", "  providers:")
		lines = append(lines, dshProviderBlock("    ", req)...)
		return strings.Join(lines, "\n") + "\n"
	}
	// 在块内找 providers: 子键。
	provLine, provIndent := -1, 0
	for i := start + 1; i < end; i++ {
		m := yamlKeyLine.FindStringSubmatch(lines[i])
		if m != nil && m[2] == "providers" && len(m[1]) > 0 {
			provLine, provIndent = i, len(m[1])
			break
		}
	}
	if provLine < 0 {
		insert := append([]string{"  providers:"}, dshProviderBlock("    ", req)...)
		lines = append(lines[:start+1], append(insert, lines[start+1:]...)...)
		return strings.Join(lines, "\n") + "\n"
	}
	childIndent := strings.Repeat(" ", provIndent+2)
	// 找已有 token-helper provider 子块并替换，否则插在 providers: 之后。
	for i := provLine + 1; i < end; i++ {
		m := yamlKeyLine.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		if len(m[1]) <= provIndent {
			break
		}
		if m[2] == "token-helper" && len(m[1]) == provIndent+2 {
			j := i + 1
			for j < end {
				mm := yamlKeyLine.FindStringSubmatch(lines[j])
				trimmed := strings.TrimSpace(lines[j])
				if mm != nil && len(mm[1]) <= provIndent+2 {
					break
				}
				if trimmed != "" && !strings.HasPrefix(trimmed, "-") && mm == nil &&
					len(lines[j])-len(strings.TrimLeft(lines[j], " ")) <= provIndent+2 {
					break
				}
				j++
			}
			block := dshProviderBlock(childIndent, req)
			lines = append(lines[:i], append(block, lines[j:]...)...)
			return strings.Join(lines, "\n") + "\n"
		}
	}
	block := dshProviderBlock(childIndent, req)
	lines = append(lines[:provLine+1], append(block, lines[provLine+1:]...)...)
	return strings.Join(lines, "\n") + "\n"
}

// yamlUpsertAgentDefault 设置 agent-default-model 的 provider/model，保留其他子键。
func yamlUpsertAgentDefault(content, model string) string {
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	start, end, ok := yamlBlockRange(lines, "agent-default-model")
	if !ok {
		if len(lines) > 0 && !(len(lines) == 1 && lines[0] == "") {
			lines = append(lines, "")
		} else {
			lines = nil
		}
		lines = append(lines,
			"agent-default-model:",
			"  provider: "+yamlQuote("token-helper"),
			"  model: "+yamlQuote(model))
		return strings.Join(lines, "\n") + "\n"
	}
	set := func(key, value string) {
		for i := start + 1; i < end; i++ {
			m := yamlKeyLine.FindStringSubmatch(lines[i])
			if m != nil && m[2] == key && len(m[1]) > 0 {
				lines[i] = m[1] + key + ": " + yamlQuote(value)
				return
			}
		}
		lines = append(lines[:start+1], append([]string{"  " + key + ": " + yamlQuote(value)}, lines[start+1:]...)...)
		end++
	}
	set("provider", "token-helper")
	set("model", model)
	return strings.Join(lines, "\n") + "\n"
}

// yamlUpsertCredential 把密钥合并进 .credentials.yaml 的 refs，保留其他引用。
func yamlUpsertCredential(content, envKey, apiKey string) string {
	if strings.TrimSpace(content) == "" {
		return "version: 1\nrefs:\n  " + envKey + ": " + yamlQuote(apiKey) + "\n"
	}
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	start, end, ok := yamlBlockRange(lines, "refs")
	if !ok {
		lines = append(lines, "refs:", "  "+envKey+": "+yamlQuote(apiKey))
		return strings.Join(lines, "\n") + "\n"
	}
	for i := start + 1; i < end; i++ {
		m := yamlKeyLine.FindStringSubmatch(lines[i])
		if m != nil && m[2] == envKey && len(m[1]) > 0 {
			lines[i] = m[1] + envKey + ": " + yamlQuote(apiKey)
			return strings.Join(lines, "\n") + "\n"
		}
	}
	lines = append(lines[:start+1], append([]string{"  " + envKey + ": " + yamlQuote(apiKey)}, lines[start+1:]...)...)
	return strings.Join(lines, "\n") + "\n"
}
