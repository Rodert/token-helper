package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/Rodert/token-helper/internal/core"
)

// App 是 Wails 绑定层：只做参数转发，核心逻辑在 internal/core。
type App struct {
	ctx    context.Context
	engine *core.Engine
}

func NewApp() *App {
	engine, err := core.NewEngine()
	if err != nil {
		// 主目录不可用时仍启动界面，操作时返回明确错误。
		engine = &core.Engine{}
	}
	return &App{engine: engine}
}

func (a *App) startup(ctx context.Context) { a.ctx = ctx }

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
	res, err := a.engine.Apply(core.ApplyRequest{
		Tool: core.ToolID(tool), BaseURL: baseURL, APIKey: apiKey, Model: model,
	})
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
