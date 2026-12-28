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
	// 本地桥默认开启：已有节点+Key 配置时启动即自动拉起（用户手动
	// 关过则不拉起）。失败不阻塞界面，卡片状态会如实提示。
	_, _ = a.engine.AutoStartBridge()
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

// beforeClose：开启「关窗口保持本地桥」且桥运行中时隐藏窗口不退出。
func (a *App) beforeClose(ctx context.Context) bool {
	s, _ := a.engine.LoadSettings()
	if s.KeepBridgeOnClose && a.engine.BridgeStatus().Running {
		runtime.WindowHide(ctx)
		return true // 阻止退出，本地桥后台运行；再次打开应用恢复窗口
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
	s, _ := a.engine.LoadSettings()
	return core.TestConnection(a.ctx, core.ToolID(tool), baseURL, s.ResolveToolKey(core.ToolID(tool), apiKey), model)
}

// SaveToolKey 保存/清除某工具专属 API Key（空=清除，回退通用 Key）。
func (a *App) SaveToolKey(tool, key string) error {
	return a.engine.SaveToolKey(core.ToolID(tool), key)
}

// SaveToolModel 保存某工具模型选择（空=回退默认模型）。
func (a *App) SaveToolModel(tool, model string) error {
	return a.engine.SaveToolModel(core.ToolID(tool), model)
}

// ApplyTool 一键配置某工具，并保存本地设置（Key 只存本机 0600 文件）。
func (a *App) ApplyTool(tool, baseURL, apiKey, model string) (*core.ApplyResult, error) {
	// 专属 Key 优先，没填则用顶部通用 Key。
	if s0, err := a.engine.LoadSettings(); err == nil {
		apiKey = s0.ResolveToolKey(core.ToolID(tool), apiKey)
	}
	applyReq := core.ApplyRequest{Tool: core.ToolID(tool), BaseURL: baseURL, APIKey: apiKey, Model: model}
	if core.ToolID(tool) == core.ToolClaudeDesktop {
		// 非角色模型经本地桥映射，先确保桥已启动再写入 3P profile。
		if st, err := a.engine.EnsureBridge(baseURL, apiKey, model); err == nil {
			applyReq.BridgeToken, applyReq.BridgePort = st.Token, st.Port
		}
	}
	res, err := a.engine.Apply(applyReq)
	if err != nil {
		return nil, err
	}
	s, _ := a.engine.LoadSettings()
	s.BaseURL = core.NormalizeBase(baseURL)
	if strings.TrimSpace(s.ToolKeys[tool]) == "" {
		s.APIKey = apiKey // 专属 Key 不覆盖顶部通用 Key
	}
	s.Model = model
	if s.ToolModels == nil {
		s.ToolModels = map[string]string{}
	}
	s.ToolModels[tool] = model
	if err := a.engine.SaveSettings(s); err != nil {
		return res, fmt.Errorf("配置已写入，但保存本地设置失败: %w", err)
	}
	if core.ToolID(tool) == core.ToolClaudeDesktop {
		res.Message = "Claude 桌面端已配置好，完全退出并重启 Claude 桌面端后生效"
	}
	if core.ToolID(tool) == core.ToolCursor && s.BridgeEnabledOrDefault() {
		// Grok Build 一键配置内部消化差异：终端版已写好（Apply），
		// 这里自动启动本地桥并修补桌面版指向本地桥（免费/未登录
		// 同样可用）。桌面版未安装只提示；客户端运行中明确报错，
		// 终端版配置不受影响，退出客户端后重新一键配置即可。
		_, warning, err := a.engine.ConfigureGrokBridge(baseURL, apiKey, model)
		if err != nil {
			return res, fmt.Errorf("终端版配置已写入；桌面版接入本地桥失败: %w", err)
		}
		if warning != "" {
			res.Message += "。" + warning
		} else {
			res.Message += "。桌面版已接入本地桥，重启 Grok Build 后选模型对话"
		}
	}
	return res, nil
}

// RestoreTool 恢复某工具到 token-helper 修改前的原始配置。
// Grok Build 额外逐字还原桌面版修补（解除本地拦截、回到官方）并停桥。
func (a *App) RestoreTool(tool string) (*core.ApplyResult, error) {
	if core.ToolID(tool) == core.ToolCursor {
		if err := a.engine.RestoreGrokDesktop(); err != nil {
			return nil, err
		}
		a.engine.StopBridge()
	}
	return a.engine.Restore(core.ToolID(tool))
}

// ListBackupHistory 查看某工具的备份历史版本（新到旧）。
func (a *App) ListBackupHistory(tool string) []core.BackupVersion {
	return a.engine.ListBackupHistory(core.ToolID(tool))
}

// RestoreBackupVersion 恢复到某个备份历史版本（当前状态先另存一版）。
func (a *App) RestoreBackupVersion(tool, id string) (*core.ApplyResult, error) {
	return a.engine.RestoreBackupVersion(core.ToolID(tool), id)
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

// ---- 本地桥（Grok Build 原 Cursor） / 账号 / deeplink / 更新 ----

// StartBridge 启动本地桥（上游为当前节点+Key）。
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

// StopBridge 停止本地桥。
func (a *App) StopBridge() *core.BridgeStatus { return a.engine.StopBridge() }

// GetBridgeStatus 查询本地桥状态。
func (a *App) GetBridgeStatus() *core.BridgeStatus { return a.engine.BridgeStatus() }

// SetBridgeEnabled 本地桥开关（默认开）：关时还原客户端指向官方并停桥，
// 开时启动桥并修补客户端。客户端运行中还原会报错提示先退出。
func (a *App) SetBridgeEnabled(enabled bool) (*core.BridgeStatus, error) {
	return a.engine.SetGrokBridgeEnabled(enabled)
}

// GetGrokDesktopStatus 桌面版导向状态（版本/策略/是否已修补/桥请求）。
func (a *App) GetGrokDesktopStatus() core.GrokDesktopStatus {
	return a.engine.GrokDesktopStatus()
}

// LaunchGrokBuild 以本地桥导向启动 Grok Build 桌面版。
func (a *App) LaunchGrokBuild() error { return a.engine.LaunchGrokBuild() }

// StartBrowserLogin 发起浏览器授权登录：生成 state 并打开平台授权页，
// 浏览器登录确认后经 token-helper://auth 跳回应用完成登录。
func (a *App) StartBrowserLogin(platform, authPath string) (*core.BrowserLoginStart, error) {
	start, err := a.engine.StartBrowserLogin(platform, authPath)
	if err != nil {
		return nil, err
	}
	s, _ := a.engine.LoadSettings()
	s.PlatformURL = start.Platform
	if strings.TrimSpace(authPath) != "" {
		s.AuthPath = strings.TrimSpace(authPath)
	}
	_ = a.engine.SaveSettings(s)
	if a.ctx != nil {
		runtime.BrowserOpenURL(a.ctx, start.URL)
	}
	return start, nil
}

// PollBrowserLogin 轮询本地回环回调的授权兑换结果。
func (a *App) PollBrowserLogin() core.BrowserLoginStatus { return a.engine.PollBrowserLogin() }

// Login 账号密码登录（New API 风格，回退方式），成功后会话存钥匙串。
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

// EnsureToolGroupKey 选分组自动为工具创建/复用专属令牌 Key（不回明文）。
func (a *App) EnsureToolGroupKey(tool, group string) (*core.ToolGroupKeyResult, error) {
	return a.engine.EnsureToolGroupKey(a.ctx, core.ToolID(tool), group)
}

// CreateTokenInGroup 在指定分组创建令牌并返回明文 Key。
func (a *App) CreateTokenInGroup(name, group string) (string, error) {
	return a.engine.CreateTokenInGroup(a.ctx, name, group)
}

// HandleDeeplink 处理 token-helper://auth（浏览器授权回调，校验 state）
// 与 token-helper://configure（网页一键唤起）一次性短码兑换。
func (a *App) HandleDeeplink(raw string) (*core.ExchangeResult, error) {
	s, _ := a.engine.LoadSettings()
	return a.engine.HandleDeeplink(a.ctx, raw, s.PlatformURL)
}

// CheckUpdate 检查 GitHub Releases 新版本。
func (a *App) CheckUpdate() *core.UpdateInfo { return core.CheckUpdate(a.ctx) }

// GetVersion 当前版本。
func (a *App) GetVersion() string { return core.Version }

// GetBuildInfo 详细构建信息（版本+commit+构建时间，界面完整露出）。
func (a *App) GetBuildInfo() core.BuildInfo { return core.CurrentBuildInfo() }

// SavePreferences 保存偏好（关窗口保持本地桥 / 平台地址 / 授权路径）。
func (a *App) SavePreferences(keepBridgeOnClose bool, platformURL, authPath string) error {
	s, _ := a.engine.LoadSettings()
	s.KeepBridgeOnClose = keepBridgeOnClose
	if strings.TrimSpace(platformURL) != "" {
		s.PlatformURL = core.NormalizeBase(platformURL)
	}
	s.AuthPath = strings.TrimSpace(authPath)
	return a.engine.SaveSettings(s)
}

// ---- 工具区：Claude 桌面端汉化（轻量补丁） ----

// GetClaudeZhStatus 汉化状态。
func (a *App) GetClaudeZhStatus() core.ClaudeZhStatus { return a.engine.ClaudeZhStatus() }

// ApplyClaudeZh 一键汉化。
func (a *App) ApplyClaudeZh() (*core.ApplyResult, error) { return a.engine.ApplyClaudeZh(a.ctx) }

// OpenAppManagementSettings 打开 macOS 应用管理权限设置页。
func (a *App) OpenAppManagementSettings() error { return a.engine.OpenAppManagementSettings() }

// RestoreClaudeZh 一键还原汉化。
func (a *App) RestoreClaudeZh() (*core.ApplyResult, error) { return a.engine.RestoreClaudeZh() }
