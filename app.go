// Wails binding layer: thin forwarding to internal/core, no business logic here.
package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/Rodert/token-helper/internal/core"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App 是 Wails 绑定层：只做参数转发，核心逻辑在 internal/core。
type App struct {
	ctx             context.Context
	engine          *core.Engine
	pendingDeeplink string
}

func NewApp() *App {
	engine, err := core.NewEngine()
	if err != nil {
		// 主目录不可用时仍启动界面，操作时返回明确错误。
		engine = &core.Engine{}
	}
	return &App{engine: engine}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	// Bridge 已降级为实验功能（Grok Build 桌面版经服务器转发够不着
	// localhost），启动时不再自动拉起；直连公网节点是默认路径。
	if a.pendingDeeplink != "" {
		runtime.EventsEmit(ctx, "deeplink", a.pendingDeeplink)
		a.pendingDeeplink = ""
	}
}

// secondInstance 处理二次启动（deeplink 唤起）：显示窗口并转发链接。
func (a *App) secondInstance(data options.SecondInstanceData) {
	if a.ctx != nil {
		runtime.WindowShow(a.ctx)
		for _, arg := range data.Args {
			if strings.HasPrefix(arg, "token-helper://") {
				runtime.EventsEmit(a.ctx, "deeplink", arg)
			}
		}
	}
}

// beforeClose：开启「关窗口保持 Bridge」且 Bridge 运行中时隐藏窗口不退出。
func (a *App) beforeClose(ctx context.Context) bool {
	s, _ := a.engine.LoadSettings()
	if s.KeepBridgeOnClose && a.engine.BridgeStatus().Running {
		runtime.WindowHide(ctx)
		return true // 阻止退出，Bridge 后台运行；再次打开应用恢复窗口
	}
	return false
}

// GetTools 探测全部工具状态。
func (a *App) GetTools() []core.ToolStatus { return a.engine.Detect() }

// GetNodes 返回节点列表（远程下发失败回退内置）。
func (a *App) GetNodes() []core.Node { return a.engine.Nodes(a.ctx) }

// PingNode 节点测速（不带 Key）。
func (a *App) PingNode(baseURL string) core.PingResult {
	return core.PingNode(a.ctx, baseURL)
}

// FetchModels 拉取模型列表。
func (a *App) FetchModels(baseURL, apiKey string) ([]string, error) {
	return core.FetchModels(a.ctx, baseURL, apiKey)
}

// TestConnection 按工具协议做最小流式连通性测试。
func (a *App) TestConnection(tool, baseURL, apiKey, model string) core.TestResult {
	return core.TestConnection(a.ctx, core.ToolID(tool), baseURL, apiKey, model)
}

// ApplyTool 一键配置某工具，并保存本地设置（Key 只存本机 0600 文件）。
func (a *App) ApplyTool(tool, baseURL, apiKey, model string) (*core.ApplyResult, error) {
	// Grok Build（原 Cursor）走直连：只保存直连摘要，不再自动启动
	// 本地 Bridge（桌面版经服务器转发，localhost 大概率连不上）。
	applyReq := core.ApplyRequest{Tool: core.ToolID(tool), BaseURL: baseURL, APIKey: apiKey, Model: model}
	res, err := a.engine.Apply(applyReq)
	if err != nil {
		return nil, err
	}
	s, _ := a.engine.LoadSettings()
	s.BaseURL = core.NormalizeBase(baseURL)
	s.APIKey = apiKey
	s.Model = model
	if err := a.engine.SaveSettings(s); err != nil {
		return res, fmt.Errorf("配置已写入，但保存本地设置失败: %w", err)
	}
	return res, nil
}

// RestoreTool 恢复某工具到 token-helper 修改前的原始配置。
func (a *App) RestoreTool(tool string) (*core.ApplyResult, error) {
	return a.engine.Restore(core.ToolID(tool))
}

// GetSettings 读取本地设置（用于回填界面；Key 只在本机进程内传递）。
func (a *App) GetSettings() *core.Settings {
	s, err := a.engine.LoadSettings()
	if err != nil {
		return &core.Settings{}
	}
	return s
}

// SaveSettings 保存本地设置。
func (a *App) SaveSettings(baseURL, apiKey, model string) error {
	s, _ := a.engine.LoadSettings()
	s.BaseURL = core.NormalizeBase(baseURL)
	s.APIKey = strings.TrimSpace(apiKey)
	s.Model = strings.TrimSpace(model)
	return a.engine.SaveSettings(s)
}

// ---- 第二期：实验 Bridge（Grok Build 原 Cursor） / 账号 / deeplink / 更新 ----

// StartBridge 启动实验本地 Bridge（上游为当前节点+Key）。
func (a *App) StartBridge(baseURL, apiKey, model string) (*core.BridgeStatus, error) {
	s, _ := a.engine.LoadSettings()
	token := s.BridgeToken
	if token == "" {
		token = core.GenerateBridgeToken()
	}
	st, err := a.engine.StartBridge(core.BridgeConfig{
		BaseURL: baseURL, APIKey: apiKey, Model: model, Token: token, Port: s.BridgePort,
	})
	if err != nil {
		return nil, err
	}
	s.BridgeToken = st.Token
	s.BridgePort = st.Port
	_ = a.engine.SaveSettings(s)
	return st, nil
}

// StopBridge 停止 Bridge。
func (a *App) StopBridge() *core.BridgeStatus { return a.engine.StopBridge() }

// GetBridgeStatus 查询 Bridge 状态。
func (a *App) GetBridgeStatus() *core.BridgeStatus { return a.engine.BridgeStatus() }

// Login 账号登录（New API 风格），成功后会话存钥匙串。
func (a *App) Login(platform, username, password string) (*core.AccountInfo, error) {
	return a.engine.Login(a.ctx, platform, username, password)
}

// AccountSelf 当前账号信息/余额。
func (a *App) AccountSelf() (*core.AccountInfo, error) { return a.engine.AccountSelf(a.ctx) }

// Logout 退出登录。
func (a *App) Logout() { a.engine.Logout() }

// TokenUsage 只凭 API Key 查余额（未登录路径），失败前端静默不展示。
func (a *App) TokenUsage(baseURL, apiKey string) (*core.TokenUsageInfo, error) {
	return core.TokenUsage(a.ctx, baseURL, apiKey)
}

// ListTokens 账号令牌列表（脱敏）。
func (a *App) ListTokens() ([]core.TokenInfo, error) { return a.engine.ListTokens(a.ctx) }

// FetchTokenKey 取令牌明文 Key 填入配置。
func (a *App) FetchTokenKey(tokenID int64) (string, error) {
	return a.engine.FetchTokenKey(a.ctx, tokenID)
}

// CreateToken 创建令牌并返回明文 Key。
func (a *App) CreateToken(name string) (string, error) { return a.engine.CreateToken(a.ctx, name) }

// ListGroups 当前用户可用分组。
func (a *App) ListGroups() ([]core.GroupInfo, error) { return a.engine.ListGroups(a.ctx) }

// SwitchTokenGroup 切换令牌分组。
func (a *App) SwitchTokenGroup(tokenID int64, group string) error {
	return a.engine.SwitchTokenGroup(a.ctx, tokenID, group)
}

// CreateTokenInGroup 在指定分组创建令牌并返回明文 Key。
func (a *App) CreateTokenInGroup(name, group string) (string, error) {
	return a.engine.CreateTokenInGroup(a.ctx, name, group)
}

// HandleDeeplink 处理 token-helper://configure?code=... 一次性短码换 Key。
func (a *App) HandleDeeplink(raw string) (*core.ExchangeResult, error) {
	req, err := core.ParseDeeplink(raw)
	if err != nil {
		return nil, err
	}
	s, _ := a.engine.LoadSettings()
	platform := s.PlatformURL
	if platform == "" {
		platform = core.DefaultPlatformURL
	}
	return core.ExchangeCode(a.ctx, platform, req)
}

// CheckUpdate 检查 GitHub Releases 新版本。
func (a *App) CheckUpdate() *core.UpdateInfo { return core.CheckUpdate(a.ctx) }

// GetVersion 当前版本。
func (a *App) GetVersion() string { return core.Version }

// SavePreferences 保存偏好（关窗口保持 Bridge / 平台地址）。
func (a *App) SavePreferences(keepBridgeOnClose bool, platformURL string) error {
	s, _ := a.engine.LoadSettings()
	s.KeepBridgeOnClose = keepBridgeOnClose
	if strings.TrimSpace(platformURL) != "" {
		s.PlatformURL = core.NormalizeBase(platformURL)
	}
	return a.engine.SaveSettings(s)
}
