// Typed wrappers around the Wails bindings exposed by app.go.
// Wails 绑定桥：桌面环境走 window.go.main.App，浏览器预览时用假数据兜底。
export interface BuildInfo { version: string; commit: string; builtAt: string }

export interface ToolStatus {
  id: string; name: string; installed: boolean; configPath: string;
  configured: boolean; currentBase: string; currentModel: string;
  hasKey: boolean; canApply: boolean; note: string; hasBackup: boolean;
}
export interface NodeInfo { name: string; baseUrl: string; custom: boolean }
export interface PingResult { baseUrl: string; reachable: boolean; latencyMs: number; status: number; error?: string }
export interface TestResult { ok: boolean; status: number; ttftMs: number; protocol: string; message: string }
export interface ApplyResult { tool: string; configPath: string; backupPath?: string; message: string }
export interface Settings { baseUrl: string; apiKey: string; model: string; nodesUrl?: string; platformUrl?: string; authPath?: string; keepBridgeOnClose: boolean; bridgeEnabled?: boolean; toolKeysMasked?: Record<string, string>; toolModels?: Record<string, string>; toolGroups?: Record<string, string>; secretBackend?: string; secretWarning?: string }
export interface GrokDesktopStatus { installed: boolean; version: string; strategy: string; patched: boolean; backend: string; lastRequestAt: string; issues: string[]; message: string }
export interface BridgeStatus { running: boolean; port: number; baseUrl: string; upstream: string; model: string; token: string; message: string }
export interface AccountInfo { userId: number; username: string; quota: number; usedQuota: number; quotaPerUnit: number; balanceUsd: number; balance: number; used: number; currencySymbol: string; displayType: string }
export interface GroupInfo { name: string; ratio: number; description: string }
export interface TokenInfo { id: number; name: string; status: number; group: string; unlimitedQuota: boolean; remainQuota: number; keyMasked: string }
export interface UpdateInfo { current: string; latest: string; hasUpdate: boolean; url: string; message: string }
export interface TokenUsageInfo { name: string; balance: number; used: number; unlimited: boolean; accountScope: boolean; currencySymbol: string; displayType: string; quotaPerUnit: number }
export interface ExchangeResult { apiKey: string; baseUrl: string; model?: string; account?: AccountInfo }
export interface BrowserLoginStart { url: string; platform: string }
export interface BrowserLoginStatus { done: boolean; result?: ExchangeResult; error?: string }
export interface ToolGroupKeyResult { tool: string; group: string; tokenId: number; tokenName: string; keyMasked: string; created: boolean }
export interface ClaudeZhStatus { installed: boolean; applied: boolean; running: boolean; needsAppManagement: boolean; message: string }
export interface BackupVersion { id: string; tool: string; operation: string; createdAt: string; files: string[] }

type AppBindings = Record<string, (...args: unknown[]) => Promise<unknown>>;
const bindings = (): AppBindings | null =>
  (window as unknown as { go?: { main?: { App?: AppBindings } } }).go?.main?.App ?? null;

async function call<T>(method: string, fallback: () => T, ...args: unknown[]): Promise<T> {
  const b = bindings();
  if (!b || typeof b[method] !== "function") return fallback();
  return (await b[method](...args)) as T;
}

const demoTools: ToolStatus[] = [
  ["claude-code", "Claude Code"], ["claude-desktop", "Claude 桌面端"],
  ["codex", "ChatGPT / Codex"], ["workbuddy", "WorkBuddy"],
  ["deepseek-harness", "DeepSeek Harness"], ["gemini-cli", "Gemini CLI"],
  ["opencode", "OpenCode"], ["cursor", "Grok Build（原 Cursor）"],
].map(([id, name]) => ({
  id, name, installed: false, configPath: "", configured: false,
  currentBase: "", currentModel: "", hasKey: false,
  canApply: true, hasBackup: false,
  note: "",
}));

export const api = {
  getTools: () => call<ToolStatus[]>("GetTools", () => demoTools),
  getNodes: () => call<NodeInfo[]>("GetNodes", () => [
    { name: "默认接入", baseUrl: "https://ai.silicogrove.com", custom: false },
  ]),
  pingNode: (baseUrl: string) =>
    call<PingResult>("PingNode", () => ({ baseUrl, reachable: false, latencyMs: 0, status: 0, error: "浏览器预览模式" }), baseUrl),
  fetchModels: (baseUrl: string, apiKey: string) =>
    call<string[]>("FetchModels", () => { throw new Error("浏览器预览模式无法拉取模型"); }, baseUrl, apiKey),
  testConnection: (tool: string, baseUrl: string, apiKey: string, model: string) =>
    call<TestResult>("TestConnection", () => ({ ok: false, status: 0, ttftMs: 0, protocol: "", message: "浏览器预览模式" }), tool, baseUrl, apiKey, model),
  applyTool: (tool: string, baseUrl: string, apiKey: string, model: string) =>
    call<ApplyResult>("ApplyTool", () => { throw new Error("浏览器预览模式无法写入配置"); }, tool, baseUrl, apiKey, model),
  restoreTool: (tool: string) =>
    call<ApplyResult>("RestoreTool", () => { throw new Error("浏览器预览模式无法恢复配置"); }, tool),
  listBackupHistory: (tool: string) => call<BackupVersion[]>("ListBackupHistory", () => [], tool),
  restoreBackupVersion: (tool: string, id: string) =>
    call<ApplyResult>("RestoreBackupVersion", () => { throw new Error("浏览器预览模式无法恢复备份"); }, tool, id),
  getSettings: () => call<Settings>("GetSettings", () => ({ baseUrl: "", apiKey: "", model: "", keepBridgeOnClose: true })),
  saveToolKey: (tool: string, key: string) =>
    call<void>("SaveToolKey", () => undefined, tool, key),
  saveToolModel: (tool: string, model: string) =>
    call<void>("SaveToolModel", () => undefined, tool, model),
  saveSettings: (baseUrl: string, apiKey: string, model: string) =>
    call<void>("SaveSettings", () => undefined, baseUrl, apiKey, model),
  startBridge: (baseUrl: string, apiKey: string, model: string) =>
    call<BridgeStatus>("StartBridge", () => { throw new Error("浏览器预览模式无法启动本地桥"); }, baseUrl, apiKey, model),
  setBridgeEnabled: (enabled: boolean) =>
    call<BridgeStatus>("SetBridgeEnabled", () => ({ running: enabled, port: 18969, baseUrl: "http://127.0.0.1:18969/v1", upstream: "", model: "", token: "", message: "预览模式" }), enabled),
  grokDesktopStatus: () =>
    call<GrokDesktopStatus>("GetGrokDesktopStatus", () => ({ installed: false, version: "", strategy: "", patched: false, backend: "", lastRequestAt: "", issues: [], message: "预览模式" })),
  launchGrokBuild: () =>
    call<void>("LaunchGrokBuild", () => { throw new Error("浏览器预览模式无法启动 Grok Build"); }),
  stopBridge: () => call<BridgeStatus>("StopBridge", () => ({ running: false, port: 0, baseUrl: "", upstream: "", model: "", token: "", message: "预览模式" })),
  bridgeStatus: () => call<BridgeStatus>("GetBridgeStatus", () => ({ running: false, port: 0, baseUrl: "", upstream: "", model: "", token: "", message: "预览模式" })),
  startBrowserLogin: (platform: string, authPath: string) =>
    call<BrowserLoginStart>("StartBrowserLogin", () => { throw new Error("浏览器预览模式无法授权登录"); }, platform, authPath),
  pollBrowserLogin: () =>
    call<BrowserLoginStatus>("PollBrowserLogin", () => ({ done: false })),
  accountSelf: () => call<AccountInfo>("AccountSelf", () => { throw new Error("未登录"); }),
  logout: () => call<void>("Logout", () => undefined),
  listTokens: () => call<TokenInfo[]>("ListTokens", () => []),
  fetchTokenKey: (id: number) => call<string>("FetchTokenKey", () => { throw new Error("预览模式"); }, id),
  createToken: (name: string) => call<string>("CreateToken", () => { throw new Error("预览模式"); }, name),
  listGroups: () => call<GroupInfo[]>("ListGroups", () => []),
  switchTokenGroup: (id: number, group: string) => call<void>("SwitchTokenGroup", () => { throw new Error("预览模式"); }, id, group),
  createTokenInGroup: (name: string, group: string) => call<string>("CreateTokenInGroup", () => { throw new Error("预览模式"); }, name, group),
  ensureToolGroupKey: (tool: string, group: string) => call<ToolGroupKeyResult>("EnsureToolGroupKey", () => { throw new Error("预览模式"); }, tool, group),
  tokenUsage: (baseUrl: string, apiKey: string) =>
    call<TokenUsageInfo>("TokenUsage", () => { throw new Error("预览模式"); }, baseUrl, apiKey),
  handleDeeplink: (raw: string) => call<ExchangeResult>("HandleDeeplink", () => { throw new Error("预览模式"); }, raw),
  checkUpdate: () => call<UpdateInfo>("CheckUpdate", () => ({ current: "0.3.0", latest: "", hasUpdate: false, url: "https://github.com/Rodert/token-helper/releases", message: "预览模式" })),
  getVersion: () => call<string>("GetVersion", () => "0.3.1-dev.0+preview"),
  getBuildInfo: () => call<BuildInfo>("GetBuildInfo", () => ({ version: "0.3.1-dev.0+preview", commit: "preview", builtAt: "preview" })),
  savePreferences: (keep: boolean, platform: string, authPath: string) =>
    call<void>("SavePreferences", () => undefined, keep, platform, authPath),
  claudeZhStatus: () => call<ClaudeZhStatus>("GetClaudeZhStatus", () => ({ installed: true, applied: false, running: false, needsAppManagement: false, message: "未汉化。点一键汉化自动完成，重启 Claude 桌面端生效" })),
  applyClaudeZh: () => call<ApplyResult>("ApplyClaudeZh", () => { throw new Error("浏览器预览模式无法汉化"); }),
  restoreClaudeZh: () => call<ApplyResult>("RestoreClaudeZh", () => { throw new Error("浏览器预览模式无法还原"); }),
  openAppManagementSettings: () => call<void>("OpenAppManagementSettings", () => { throw new Error("浏览器预览模式无法打开系统设置"); }),
};
