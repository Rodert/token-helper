// Shared types, preset nodes and the remote node-list URL.
// Package core 实现 token-helper 的全部核心逻辑：工具探测、配置合并写入、
// 备份恢复、节点测速、模型拉取与连通性测试。与 UI 框架无关，可独立测试。
package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ToolID 标识一个受支持的 AI 工具。
type ToolID string

const (
	ToolClaude        ToolID = "claude-code"
	ToolClaudeDesktop ToolID = "claude-desktop"
	ToolCodex         ToolID = "codex"
	ToolWorkBuddy     ToolID = "workbuddy"
	ToolDeepSeek      ToolID = "deepseek-harness"
	ToolGemini        ToolID = "gemini-cli"
	ToolOpenCode      ToolID = "opencode"
	ToolCursor        ToolID = "cursor"
)

// DefaultToolModels 每工具默认模型（2026-12-27 用户定版）：
// Claude Code/桌面端 Sonnet 5.5、ChatGPT/Codex GPT 6.2 Sol、
// Gemini CLI Gemini 4 Neon、DeepSeek Harness DeepSeek V4.1 Flash
// （官方别名 deepseek-flash）；其余工具默认 GPT 6.2 Sol。
// 用户可在卡片里改，拉模型列表后默认模型不存在则回退列表首个并提示。
var DefaultToolModels = map[ToolID]string{
	ToolClaude: "claude-sonnet-5-5", ToolClaudeDesktop: "claude-sonnet-5-5",
	ToolCodex: "gpt-6.2-sol", ToolGemini: "gemini-4-neon",
	ToolDeepSeek:  "deepseek-flash",
	ToolWorkBuddy: "gpt-6.2-sol", ToolOpenCode: "gpt-6.2-sol", ToolCursor: "gpt-6.2-sol",
}

// DefaultModelFor 返回工具默认模型（未知工具回退 GPT 6.2 Sol）。
func DefaultModelFor(tool ToolID) string {
	if m, ok := DefaultToolModels[tool]; ok {
		return m
	}
	return "gpt-6.2-sol"
}

// ResolveModelInList 在模型列表里选模型：用户已选且存在则保留，
// 否则工具默认模型存在则选默认，都不存在回退列表首个（fellBack=true 需提示）。
func ResolveModelInList(tool ToolID, current string, list []string) (string, bool) {
	for _, m := range list {
		if m == current && current != "" {
			return current, false
		}
	}
	d := DefaultModelFor(tool)
	for _, m := range list {
		if m == d {
			return d, false
		}
	}
	if len(list) > 0 {
		return list[0], true
	}
	return d, false
}

// PreferredFamilyModels 模型家族默认（2026-12-27 用户定版）：
// Kimi 默认 Kimi K3、Grok 默认 Grok 4.7、智谱默认 GLM-5.3；
// ID 以拉到的模型列表模糊匹配为准（kimi-k3/grok-4.7/glm-5.3 等变体）。
var PreferredFamilyModels = map[string][]string{
	"kimi": {"kimi-k3", "kimi k3"}, "grok": {"grok-4.7", "grok 4.7"},
	"glm": {"glm-5.3", "glm 5.3"},
}

// MatchPreferredModel 在列表里模糊匹配家族默认模型，找不到返回空。
func MatchPreferredModel(family string, list []string) string {
	pats := PreferredFamilyModels[strings.ToLower(family)]
	for _, m := range list {
		lm := strings.ToLower(m)
		for _, pat := range pats {
			if strings.Contains(lm, pat) {
				return m
			}
		}
	}
	return ""
}

// Node 是一个 API 节点（预置或自定义）。
type Node struct {
	Name    string `json:"name"`
	BaseURL string `json:"baseUrl"`
	Custom  bool   `json:"custom"`
}

// BuiltinNodes 是内置预置节点：默认接用户自己的 API。
var BuiltinNodes = []Node{
	{Name: "高速节点", BaseURL: "https://ai.chongplus.plus"},
	{Name: "主节点", BaseURL: "https://api.chongplus.plus"},
}

// RemoteNodesURL 是远程节点列表地址：默认从本仓库 main 分支的 nodes.json
// 拉取，维护者改仓库文件即可更新节点；可通过设置或环境变量
// TOKEN_HELPER_NODES_URL 覆盖，设为 "off" 关闭远程下发。
// 拉取失败/校验不通过时一律回退内置列表，不影响使用。
var RemoteNodesURL = "https://raw.githubusercontent.com/Rodert/token-helper/main/nodes.json"

// BaseVersion 是下一个正式版的基础版本号；正式版发布后升到再下一个小版本。
const BaseVersion = "0.3.1"

// Version 是当前应用版本（界面左上角、--version、更新检查共用）。
// dev 打包由 scripts/package.sh 构建时注入 "0.3.1-dev.<CI run number>"，
// 每次打包可区分；tag 正式版注入 tag 版本（如 0.3.1）；本地构建为 dev 后缀。
var Version = BaseVersion + "-dev"

// BuildCommit / BuildTime 构建时由 scripts/package.sh 注入，界面完整露出
// 详细版本号（v<版本>-dev.<run>+<commit>）方便定位问题。
var BuildCommit = "unknown"
var BuildTime = "unknown"

// BuildInfo 详细构建信息（设置/日志页展示，不截断）。
type BuildInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	BuiltAt string `json:"builtAt"`
}

func CurrentBuildInfo() BuildInfo {
	return BuildInfo{Version: Version, Commit: BuildCommit, BuiltAt: BuildTime}
}

// ToolStatus 描述一个工具的探测结果与当前配置摘要（不含明文 Key）。
type ToolStatus struct {
	ID           ToolID `json:"id"`
	Name         string `json:"name"`
	Installed    bool   `json:"installed"`
	ConfigPath   string `json:"configPath"`
	Configured   bool   `json:"configured"`   // 是否已写入 token-helper 托管配置
	CurrentBase  string `json:"currentBase"`  // 当前配置中的 API 地址（无则空）
	CurrentModel string `json:"currentModel"` // 当前配置中的模型（无则空）
	HasKey       bool   `json:"hasKey"`       // 当前配置中是否存在 Key（不回传明文）
	CanApply     bool   `json:"canApply"`     // 第一版是否支持一键配置
	Note         string `json:"note"`         // 引导说明（如 Cursor）
	HasBackup    bool   `json:"hasBackup"`    // 是否有可恢复的备份
}

// ApplyRequest 是一次一键配置的输入。
type ApplyRequest struct {
	Tool    ToolID `json:"tool"`
	BaseURL string `json:"baseUrl"`
	APIKey  string `json:"apiKey"`
	Model   string `json:"model"`
	// 本地桥专用（可选）：实例令牌与固定端口。
	BridgeToken string `json:"bridgeToken,omitempty"`
	BridgePort  int    `json:"bridgePort,omitempty"`
}

// ApplyResult 是一次配置/恢复的结果。
type ApplyResult struct {
	Tool       ToolID `json:"tool"`
	ConfigPath string `json:"configPath"`
	BackupPath string `json:"backupPath,omitempty"`
	Message    string `json:"message"`
}

// Engine 持有核心逻辑所需的目录，可注入以便测试。
type Engine struct {
	HomeDir string // 用户主目录
	AppDir  string // ~/.token-helper

	// Keyring 可注入的钥匙串实现（测试用 mock）；nil 用系统钥匙串。
	Keyring KVStore
	// DisableKeyring 为 true 时直接用 0600 文件存密钥（测试/无钥匙串环境）。
	DisableKeyring bool

	// GrokStateDBPath / GrokProcessCheck 可注入（测试用副本库/假进程）。
	GrokStateDBPath  string
	GrokAppDir       string // resources/app 路径（测试注入）
	ClaudeDesktopDir string // Claude 桌面端目录父级（测试注入）
	// ClaudeZhResourcesDir / ClaudeRunningOverride 汉化工具测试注入。
	ClaudeZhResourcesDir  string
	ClaudeRunningOverride *bool
	GrokProcessCheck      func() bool
	GrokQuitOverride      func() error // 测试注入：自动退出客户端
	GrokLaunchOverride    func()       // 测试注入：自动重开客户端
	secretBox             *secretBox
	bridge                *Bridge
	account               *AccountClient
	authMu                sync.Mutex
	pendingAuth           *pendingBrowserAuth
	authResult            *ExchangeResult
	authErr               string
}

// NewEngine 按真实用户主目录构造 Engine。
func NewEngine() (*Engine, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &Engine{HomeDir: home, AppDir: filepath.Join(home, ".token-helper")}, nil
}

// BackupDir 返回备份根目录。
func (e *Engine) BackupDir() string { return filepath.Join(e.AppDir, "backups") }

// NormalizeBase 去掉 Base URL 末尾斜杠，并去掉末尾的 /v1（内部统一以根地址存储，
// 需要 /v1 的工具在写入时自行拼接）。
func NormalizeBase(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimRight(s, "/")
	if strings.HasSuffix(s, "/v1") {
		s = strings.TrimSuffix(s, "/v1")
		s = strings.TrimRight(s, "/")
	}
	return s
}

// MaskKey 只用于判断是否存在，永不回传明文。
func MaskKey(k string) string {
	if strings.TrimSpace(k) == "" {
		return ""
	}
	return "已配置"
}

func errUnknownTool(tool ToolID) error { return fmt.Errorf("未知工具: %s", tool) }
