// Wails 绑定桥：桌面环境走 window.go.main.App，浏览器预览时用假数据兜底。
export interface ToolStatus {
  id: string; name: string; installed: boolean; configPath: string;
  configured: boolean; currentBase: string; currentModel: string;
  hasKey: boolean; canApply: boolean; note: string; hasBackup: boolean;
}
export interface NodeInfo { name: string; baseUrl: string; custom: boolean }
export interface PingResult { baseUrl: string; reachable: boolean; latencyMs: number; status: number; error?: string }
export interface TestResult { ok: boolean; status: number; ttftMs: number; protocol: string; message: string }
export interface ApplyResult { tool: string; configPath: string; backupPath?: string; message: string }
export interface Settings { baseUrl: string; apiKey: string; model: string; nodesUrl?: string }

type AppBindings = Record<string, (...args: unknown[]) => Promise<unknown>>;
const bindings = (): AppBindings | null =>
  (window as unknown as { go?: { main?: { App?: AppBindings } } }).go?.main?.App ?? null;

async function call<T>(method: string, fallback: () => T, ...args: unknown[]): Promise<T> {
  const b = bindings();
  if (!b || typeof b[method] !== "function") return fallback();
  return (await b[method](...args)) as T;
}

const demoTools: ToolStatus[] = [
  ["claude-code", "Claude Code"], ["codex", "Codex / ChatGPT 桌面端"],
  ["workbuddy", "WorkBuddy"], ["gemini-cli", "Gemini CLI"],
  ["opencode", "OpenCode"], ["cursor", "Cursor"],
].map(([id, name]) => ({
  id, name, installed: false, configPath: "", configured: false,
  currentBase: "", currentModel: "", hasKey: false,
  canApply: id !== "cursor", hasBackup: false,
  note: id === "cursor" ? "Cursor 需要本地 Bridge 转换协议，第二期提供；第一版仅探测与引导。" : "",
}));

export const api = {
  getTools: () => call<ToolStatus[]>("GetTools", () => demoTools),
  getNodes: () => call<NodeInfo[]>("GetNodes", () => [
    { name: "推荐节点", baseUrl: "https://ai.chongplus.plus", custom: false },
    { name: "备用节点", baseUrl: "https://api.chongplus.plus", custom: false },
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
  getSettings: () => call<Settings>("GetSettings", () => ({ baseUrl: "", apiKey: "", model: "" })),
  saveSettings: (baseUrl: string, apiKey: string, model: string) =>
    call<void>("SaveSettings", () => undefined, baseUrl, apiKey, model),
};
