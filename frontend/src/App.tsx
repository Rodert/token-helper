// Main UI: sidebar shell + status bar + card grid (light/dark, responsive).
// Grok Build (formerly Cursor) desktop uses the local bridge by default
// (free / signed-out plans included); the bridge can be turned off manually.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { LOGO_DATA_URI } from "./logo";
import { ToolLogoIcon } from "./icons";
import { api, AccountInfo, BridgeStatus, ClaudeZhStatus, GrokDesktopStatus, GroupInfo, TestResult, TokenInfo, TokenUsageInfo, ToolStatus, UpdateInfo, ExchangeResult, BackupVersion, BuildInfo } from "./api";

interface LogLine { time: string; text: string; ok: boolean }

const NAV = [
  { id: "start", label: "接入", icon: "⌂" },
  { id: "custom-tools", label: "工具", icon: "🧰" },
  { id: "skills", label: "技能广场", icon: "✦" },
  { id: "settings", label: "设置", icon: "⚙" },
  { id: "logs", label: "使用日志", icon: "☰" },
] as const;

const TOOL_DESC: Record<string, string> = {
  "claude-code": "官方 CLI 智能终端工具",
  "claude-desktop": "一键写入，重启客户端生效",
  "codex": "共用同一份本地配置",
  "workbuddy": "本地多模型协作助手",
  "deepseek-harness": "DeepSeek 官方开源插件配置",
  "gemini-cli": "Google 开发命令行配置",
  "opencode": "开源 IDE 插件与代理配置",
  "cursor": "双名兼容，自动处理终端与桌面版路径",
};


// 每工具默认模型（2026-12-27 用户定版，与后端 DefaultToolModels 一致）
const DEFAULT_TOOL_MODELS: Record<string, string> = {
  "claude-code": "claude-sonnet-5-5", "claude-desktop": "claude-sonnet-5-5",
  "codex": "gpt-6.2-sol", "gemini-cli": "gemini-4-neon",
  "deepseek-harness": "deepseek-flash",
  "workbuddy": "gpt-6.2-sol", "opencode": "gpt-6.2-sol", "cursor": "gpt-6.2-sol",
};
// 接入点固定（2026-12-28 用户定版）：接入页不展示节点选择，默认就接
// 这个地址；想用第三方在设置「配置中心」手动改，改了才覆盖。
const FIXED_BASE = "https://ai.silicogrove.com";
const OLD_NODE_BASES = ["https://ai.chongplus.plus", "https://api.chongplus.plus"];
const toolModelOf = (toolModels: Record<string, string>, id: string) =>
  toolModels[id] || DEFAULT_TOOL_MODELS[id] || "gpt-6.2-sol";
// 默认模型优先级链（2026-12-28 用户定版，与后端 DefaultModelPriority 一致）：
// 该工具默认最高优先，列表没有则按链序回退其余默认模型（如 Claude 无
// Sonnet 5.5 选 GPT 6.2 Sol），全没有才回退列表首个并提示。
const DEFAULT_MODEL_PRIORITY: { id: string; patterns: string[] }[] = [
  { id: "claude-sonnet-5-5", patterns: ["claude-sonnet-5-5", "sonnet-5.5", "sonnet 5.5"] },
  { id: "gpt-6.2-sol", patterns: ["gpt-6.2-sol", "gpt 6.2 sol"] },
  { id: "gemini-4-neon", patterns: ["gemini-4-neon", "gemini 4 neon"] },
  { id: "deepseek-flash", patterns: ["deepseek-flash", "deepseek-v4.1-flash", "deepseek v4.1 flash"] },
  { id: "kimi-k3", patterns: ["kimi-k3", "kimi k3"] },
  { id: "grok-4.7", patterns: ["grok-4.7", "grok 4.7"] },
  { id: "glm-5.3", patterns: ["glm-5.3", "glm 5.3"] },
];
const matchDefaultModel = (id: string, list: string[]) => {
  const p = DEFAULT_MODEL_PRIORITY.find((x) => x.id === id);
  return p ? list.find((m) => p.patterns.some((pat) => m.toLowerCase().includes(pat))) : undefined;
};
const isDefaultChainModel = (m: string) =>
  DEFAULT_MODEL_PRIORITY.some((p) => p.patterns.some((pat) => m.toLowerCase().includes(pat)));
// 按优先级链解析：工具默认优先，其余按链序；返回 undefined 表示全没有。
const resolveByPriority = (toolDefault: string, list: string[]) =>
  matchDefaultModel(toolDefault, list) ||
  DEFAULT_MODEL_PRIORITY.filter((p) => p.id !== toolDefault)
    .map((p) => matchDefaultModel(p.id, list)).find(Boolean);

function runtimeCall(name: string) {
  const rt = (window as unknown as { runtime?: Record<string, unknown> }).runtime;
  const fn = rt?.[name];
  if (typeof fn === "function") (fn as () => void)();
}

export default function App() {
  const [tools, setTools] = useState<ToolStatus[]>([]);
  const [manualBase, setManualBase] = useState(""); // 设置配置中心手动改的第三方地址，空=固定接入点
  const [apiKey, setApiKey] = useState("");
  const [showKey, setShowKey] = useState(false);
  const [model, setModel] = useState("gpt-6.2-sol");
  const [toolModels, setToolModels] = useState<Record<string, string>>({ ...DEFAULT_TOOL_MODELS });
  const [models, setModels] = useState<string[]>([]);
  const [busy, setBusy] = useState("");
  const [logs, setLogs] = useState<LogLine[]>([]);
  const [bridge, setBridge] = useState<BridgeStatus | null>(null);
  const [bridgeEnabled, setBridgeEnabled] = useState(true);
  const [grokDesktop, setGrokDesktop] = useState<GrokDesktopStatus | null>(null);
  const [keepBridge, setKeepBridge] = useState(true);
  const [secretWarning, setSecretWarning] = useState("");
  const [platform, setPlatform] = useState("https://ai.silicogrove.com");
  const [authPath, setAuthPath] = useState("/token-helper/authorize");
  const [authWaiting, setAuthWaiting] = useState(false);
  const [account, setAccount] = useState<AccountInfo | null>(null);
  const [tokens, setTokens] = useState<TokenInfo[]>([]);
  const [groups, setGroups] = useState<GroupInfo[]>([]);
  const [selectedToken, setSelectedToken] = useState(0);
  const [update, setUpdate] = useState<UpdateInfo | null>(null);
  const [version, setVersion] = useState("");
  const [buildInfo, setBuildInfo] = useState<BuildInfo | null>(null);
  const [tests, setTests] = useState<Record<string, TestResult>>({});
  const [copied, setCopied] = useState("");
  const [openPanel, setOpenPanel] = useState("");
  const [helpOpen, setHelpOpen] = useState(false);
  const [toolGroups, setToolGroups] = useState<Record<string, string>>({});
  const [toolKeysMasked, setToolKeysMasked] = useState<Record<string, string>>({});
  const [historyOpen, setHistoryOpen] = useState("");
  const [histories, setHistories] = useState<Record<string, BackupVersion[]>>({});
  const [toolKeyInput, setToolKeyInput] = useState<Record<string, string>>({});
  const [modelsHint, setModelsHint] = useState("");
  const [connTest, setConnTest] = useState<TestResult | null>(null);
  const [keyUsage, setKeyUsage] = useState<TokenUsageInfo | null>(null);
  const [claudeZh, setClaudeZh] = useState<ClaudeZhStatus | null>(null);
  const [claudeZhNotice, setClaudeZhNotice] = useState<{ text: string; ok: boolean } | null>(null);
  const lastFetchRef = useRef("");
  const [active, setActive] = useState<string>(() => {
    const page = new URLSearchParams(window.location.search).get("page");
    return page && ["start", "custom-tools", "skills", "account", "settings", "logs"].includes(page) ? page : "start";
  });
  const [theme, setTheme] = useState<"light" | "dark">(() => {
    const param = new URLSearchParams(window.location.search).get("theme");
    if (param === "light" || param === "dark") return param;
    const saved = localStorage.getItem("th-theme");
    if (saved === "light" || saved === "dark") return saved;
    return window.matchMedia?.("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  });
  const mainRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    localStorage.setItem("th-theme", theme);
  }, [theme]);

  const log = useCallback((text: string, ok = true) => {
    setLogs((prev) => [{ time: new Date().toLocaleTimeString(), text, ok }, ...prev].slice(0, 80));
  }, []);

  const refreshTools = useCallback(async () => {
    try { setTools(await api.getTools()); } catch (e) { log(`探测工具失败：${String(e)}`, false); }
  }, [log]);

  useEffect(() => {
    (async () => {
      const s = await api.getSettings();
      // 旧版存的节点地址不算手动配置：接入点固定，手动改过的第三方才保留。
      if (s.baseUrl && s.baseUrl !== FIXED_BASE && !OLD_NODE_BASES.includes(s.baseUrl)) {
        setManualBase(s.baseUrl);
      }
      setToolGroups(s.toolGroups || {});
      setApiKey(s.apiKey || "");
      setModel(s.model || "gpt-6.2-sol");
      setToolModels({ ...DEFAULT_TOOL_MODELS, ...(s.toolModels || {}) });
      setKeepBridge(s.keepBridgeOnClose !== false);
      setBridgeEnabled(s.bridgeEnabled !== false);
      setToolKeysMasked(new URLSearchParams(window.location.search).get("mockToolKey") === "1"
        ? { "claude-code": "sk-c••••1234" } : (s.toolKeysMasked || {}));
      if (s.platformUrl) setPlatform(s.platformUrl);
      if (s.authPath) setAuthPath(s.authPath);
      if (s.secretWarning) setSecretWarning(s.secretWarning);
      setVersion(await api.getVersion().catch(() => ""));
      setBuildInfo(await api.getBuildInfo().catch(() => null));
      // 启动静默检查更新：有新版本时顶部版本号变橙色，点击打开下载页。
      if (new URLSearchParams(window.location.search).get("mockUpdate") === "1") {
        setUpdate({ current: "0.3.0", latest: "0.4.0", hasUpdate: true, url: "https://github.com/Rodert/token-helper/releases", message: "有新版本 v0.4.0（当前 v0.3.0），点击打开下载页" });
      } else {
        api.checkUpdate().then(setUpdate).catch(() => undefined);
      }
      setBridge(await api.bridgeStatus().catch(() => null));
      setGrokDesktop(await api.grokDesktopStatus().catch(() => null));
      setClaudeZh(await api.claudeZhStatus().catch(() => null));
      if (new URLSearchParams(window.location.search).get("mockAccount") === "1") {
        setAccount({ userId: 7, username: "demo", quota: 1000000, usedQuota: 500000, quotaPerUnit: 500000, balanceUsd: 2, balance: 14, used: 7, currencySymbol: "¥", displayType: "CNY" });
        setGroups([{ name: "default", ratio: 1, description: "默认" }, { name: "codex-pro", ratio: 1.5, description: "高速" }, { name: "claude-max", ratio: 2, description: "Claude" }]);
        setToolGroups({ "claude-code": "claude-max", "codex": "codex-pro" });
        setToolKeysMasked({ "claude-code": "sk-g••••1234", "codex": "sk-g••••5678" });
      }
      api.accountSelf().then(async (info) => {
        setAccount(info);
        setTokens(await api.listTokens().catch(() => []));
        setGroups(await api.listGroups().catch(() => []));
      }).catch(() => undefined);
      const rt = (window as unknown as { runtime?: { EventsOn?: (n: string, cb: (raw: string) => void) => void } }).runtime;
      rt?.EventsOn?.("deeplink", (raw: string) => {
        api.handleDeeplink(raw).then(async (r) => {
          setAuthWaiting(false);
          setApiKey(r.apiKey);
          if (r.model) setModel(r.model);
          if (r.baseUrl && r.baseUrl !== FIXED_BASE && !OLD_NODE_BASES.includes(r.baseUrl)) setManualBase(r.baseUrl);
          if (r.account) {
            setAccount(r.account);
            const [ts, gs] = await Promise.all([
              api.listTokens().catch(() => [] as TokenInfo[]),
              api.listGroups().catch(() => [] as GroupInfo[]),
            ]);
            setTokens(ts); setGroups(gs);
            const sym = r.account.currencySymbol || "$";
            log(`浏览器授权登录成功：${r.account.username}，余额 ${sym}${r.account.balance.toFixed(2)}，累计已用 ${sym}${r.account.used.toFixed(2)}，已自动填入 Key`);
          } else {
            log(`已通过网页一键唤起获取配置（节点 ${r.baseUrl}），请确认模型后点一键配置`);
          }
          goPage("start");
        }).catch((e) => { setAuthWaiting(false); log(`授权登录失败：${String(e)}`, false); });
      });
      await refreshTools();
    })();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refreshTools]);

  // 侧边栏分页（2026-12-27 用户定版）：接入/工具/技能广场/设置/使用日志互不
  // 互通，点哪个右边只显示哪个，不再整页长滚动拼接；账号为左下入口独立页。
  const goPage = (id: string) => {
    setActive(id);
    mainRef.current?.scrollTo({ top: 0 });
  };

  const effectiveBase = manualBase.trim() || FIXED_BASE;
  const customDomain = useMemo(() => {
    if (!manualBase.trim()) return "";
    try { return new URL(manualBase.trim()).host; } catch { return manualBase.trim(); }
  }, [manualBase]);
  const ready = apiKey.trim() !== "" && model.trim() !== "";
  // 每工具就绪：有专属 Key（选分组自动建/手动填）或通用 Key 即可一键配置。
  const toolReady = (t: ToolStatus) => model.trim() !== "" && (!!toolKeysMasked[t.id] || apiKey.trim() !== "");
  const configuredCount = tools.filter((t) => t.configured).length;
  
  const run = async (key: string, fn: () => Promise<void>) => {
    setBusy(key);
    try { await fn(); } catch (e) { log(String(e), false); } finally { setBusy(""); }
  };

  const copy = async (label: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(label);
      setTimeout(() => setCopied(""), 1600);
    } catch { log("复制失败，请手动选中复制", false); }
  };


  const fetchModelsWith = useCallback(async (key: string, base: string) => {
    lastFetchRef.current = base + "|" + key;
    setModelsHint("正在自动拉取模型…");
    const list = await api.fetchModels(base, key);
    setModels(list);
    const missing: string[] = [];
    if (list.length > 0) {
      setToolModels((prev) => {
        const next = { ...prev };
        for (const id of Object.keys(DEFAULT_TOOL_MODELS)) {
          const cur = toolModelOf(prev, id);
          // 用户手动选的非默认模型保留；默认模型按优先级链解析。
          if (list.includes(cur) && !isDefaultChainModel(cur)) { next[id] = cur; continue; }
          const resolved = resolveByPriority(DEFAULT_TOOL_MODELS[id], list);
          if (resolved) {
            next[id] = resolved;
            if (!matchDefaultModel(DEFAULT_TOOL_MODELS[id], list))
              missing.push(`${id} 默认模型 ${DEFAULT_TOOL_MODELS[id]} 不在列表，已按优先级选 ${resolved}`);
          } else { next[id] = list[0]; missing.push(`${id} 默认模型均不在列表，已回退 ${list[0]}`); }
        }
        return next;
      });
      setModel((m) => (list.includes(m) && !isDefaultChainModel(m)
        ? m : (resolveByPriority("gpt-6.2-sol", list) || list[0])));
    }
    setModelsHint(list.length > 0
      ? `已自动拉取 ${list.length} 个模型，各工具已按默认模型选中${missing.length ? "；" + missing.join("；") : ""}`
      : "该节点未返回模型，可手动填写模型名");
    log(`自动拉取到 ${list.length} 个模型`);
  }, [log]);

  const fetchModels = () => run("models", async () => {
    if (!apiKey.trim()) { log("请先填写 API Key", false); return; }
    await fetchModelsWith(apiKey.trim(), effectiveBase);
  });

  // 填了 API Key 就自动拉取全部模型（防抖；登录取 Key/切换节点/分组同样触发）
  useEffect(() => {
    const key = apiKey.trim();
    if (!key || key.length < 8 || !effectiveBase) return;
    if (lastFetchRef.current === effectiveBase + "|" + key) return;
    const timer = setTimeout(() => {
      if (!account) {
        api.tokenUsage(effectiveBase, key).then(setKeyUsage).catch(() => setKeyUsage(null));
      }
      fetchModelsWith(key, effectiveBase).catch((e) => {
        lastFetchRef.current = "";
        setModelsHint(`自动拉取模型失败：${String(e)}（可检查 Key 后重试，或手动填写模型名）`);
      });
    }, 600);
    return () => clearTimeout(timer);
  }, [apiKey, effectiveBase, fetchModelsWith, account]);

  const connectivityTest = () => run("conn", async () => {
    const tool = model.trim().startsWith("claude-") ? "claude-code" : "workbuddy";
    const r = await api.testConnection(tool, effectiveBase, apiKey.trim(), model.trim());
    setConnTest(r);
    log(`连通性测试（${r.protocol}）：${r.message}`, r.ok);
  });

  const test = (tool: ToolStatus) => run("test-" + tool.id, async () => {
    const r = await api.testConnection(tool.id, effectiveBase, apiKey.trim(), toolModelOf(toolModels, tool.id));
    setTests((p) => ({ ...p, [tool.id]: r }));
    log(`${tool.name} 测试（${r.protocol}）：${r.message}`, r.ok);
  });

  const apply = (tool: ToolStatus) => run("apply-" + tool.id, async () => {
    const r = await api.applyTool(tool.id, effectiveBase, apiKey.trim(), toolModelOf(toolModels, tool.id));
    log(`${tool.name}：${r.message}`);
    await refreshTools();
    if (tool.id === "cursor") {
      setBridge(await api.bridgeStatus().catch(() => bridge));
      setGrokDesktop(await api.grokDesktopStatus().catch(() => grokDesktop));
    }
    if (tool.id === "cursor") setOpenPanel(tool.id);
  });

  const restore = (tool: ToolStatus) => {
    if (!window.confirm(`恢复 ${tool.name} 到 token-helper 修改前的原始配置？`)) return;
    void run("restore-" + tool.id, async () => {
      const r = await api.restoreTool(tool.id);
      log(`${tool.name}：${r.message}（桌面版已还原官方连接）`);
      await refreshTools();
      setBridge(await api.bridgeStatus().catch(() => null));
      setGrokDesktop(await api.grokDesktopStatus().catch(() => grokDesktop));
    });
  };

  const OP_LABEL: Record<string, string> = {
    configure: "配置前", reconfigure: "重新配置前", restore: "恢复原样前",
    localize: "汉化前", delocalize: "还原汉化前", "before-restore-version": "恢复此版前",
  };
  const toggleHistory = (tool: ToolStatus) => {
    if (historyOpen === tool.id) { setHistoryOpen(""); return; }
    setHistoryOpen(tool.id);
    void api.listBackupHistory(tool.id)
      .then((list) => setHistories((prev) => ({ ...prev, [tool.id]: list })))
      .catch((e) => log(`读取备份历史失败：${e instanceof Error ? e.message : String(e)}`, false));
  };
  const restoreVersion = (tool: ToolStatus, v: BackupVersion) => {
    if (!window.confirm(`恢复 ${tool.name} 到备份版本 ${v.id}（${new Date(v.createdAt).toLocaleString()}）？当前状态会先另存一版，不会丢失。`)) return;
    void run("restore-version-" + tool.id, async () => {
      const r = await api.restoreBackupVersion(tool.id, v.id);
      log(`${tool.name}：${r.message}`);
      setHistories((prev) => ({ ...prev, [tool.id]: [] }));
      await refreshTools();
      const list = await api.listBackupHistory(tool.id).catch(() => [] as BackupVersion[]);
      setHistories((prev) => ({ ...prev, [tool.id]: list }));
    });
  };

  const toggleBridgeEnabled = (enabled: boolean) => run("bridge", async () => {
    const st = await api.setBridgeEnabled(enabled);
    setBridgeEnabled(enabled);
    setBridge(st);
    setGrokDesktop(await api.grokDesktopStatus().catch(() => grokDesktop));
    log(enabled ? `本地桥已开启：${st.message}` : "本地桥已关闭，Grok Build 已还原指向官方");
  });

  const keyMoney = (v: number) => keyUsage?.displayType === "TOKENS"
    ? `${Math.round(v * (keyUsage.quotaPerUnit || 500000)).toLocaleString()} 额度`
    : `${keyUsage?.currencySymbol || "$"}${v.toFixed(2)}`;
  const money = (v: number) => account?.displayType === "TOKENS"
    ? `${Math.round(v * (account.quotaPerUnit || 500000)).toLocaleString()} 额度`
    : `${account?.currencySymbol || "$"}${v.toFixed(2)}`;

  const doBrowserLogin = () => run("browser-login", async () => {
    const start = await api.startBrowserLogin(platform.trim(), authPath.trim());
    setAuthWaiting(true);
    log(`已打开浏览器授权页（${start.platform}），在网页登录确认后会自动跳回应用完成登录`);
    // 本地回环回调为主通道：轮询兑换结果（deeplink 事件保留兼容）。
    for (let i = 0; i < 600; i++) {
      await new Promise((r) => setTimeout(r, 1000));
      const st = await api.pollBrowserLogin().catch(() => ({ done: false } as { done: boolean; result?: ExchangeResult; error?: string }));
      if (!st.done) continue;
      setAuthWaiting(false);
      if (st.error || !st.result) { log(`授权登录失败：${st.error || "未知错误"}`, false); return; }
      const r = st.result;
      setApiKey(r.apiKey);
      if (r.model) setModel(r.model);
      if (r.baseUrl && r.baseUrl !== FIXED_BASE && !OLD_NODE_BASES.includes(r.baseUrl)) setManualBase(r.baseUrl);
      if (r.account) {
        setAccount(r.account);
        const [ts, gs] = await Promise.all([
          api.listTokens().catch(() => [] as TokenInfo[]),
          api.listGroups().catch(() => [] as GroupInfo[]),
        ]);
        setTokens(ts); setGroups(gs);
        const sym = r.account.currencySymbol || "$";
        log(`浏览器授权登录成功：${r.account.username}，余额 ${sym}${r.account.balance.toFixed(2)}，累计已用 ${sym}${r.account.used.toFixed(2)}，已自动填入 Key`);
      }
      goPage("start");
      return;
    }
    setAuthWaiting(false);
    log("浏览器授权等待超时，请重新点「浏览器授权登录」", false);
  });


  const useToken = (t: TokenInfo) => run("token-" + t.id, async () => {
    const key = await api.fetchTokenKey(t.id);
    setApiKey(key); setSelectedToken(t.id);
    log(`已填入令牌「${t.name}」（分组 ${t.group || "默认"}）的 Key`);
    await fetchModelsWith(key, effectiveBase).catch(() => undefined);
    goPage("start");
  });

  const switchGroup = (t: TokenInfo, group: string) => run("group-" + t.id, async () => {
    if (group === t.group) return;
    await api.switchTokenGroup(t.id, group);
    setTokens(await api.listTokens().catch(() => tokens));
    log(`令牌「${t.name}」已切换到分组「${group || "默认"}」，模型列表已刷新；已配置的工具请重新点一键配置`);
    if (selectedToken === t.id && apiKey.trim()) {
      await fetchModelsWith(apiKey.trim(), effectiveBase).catch(() => undefined);
    }
  });

  // 选分组自动建 Key（2026-12-28 用户定版）：授权登录后每卡选分组，
  // 自动创建/复用该工具专属令牌 Key，用户不用自己填 Key。
  const ensureGroupKey = (tool: ToolStatus, group: string) => run("groupkey-" + tool.id, async () => {
    const r = await api.ensureToolGroupKey(tool.id, group);
    setToolGroups((prev) => ({ ...prev, [tool.id]: group }));
    setToolKeysMasked((prev) => ({ ...prev, [tool.id]: r.keyMasked }));
    setTokens(await api.listTokens().catch(() => tokens));
    log(`${tool.name} 已选分组「${group || "默认"}」，${r.created ? "已自动创建" : "已复用"}专属 Key（${r.keyMasked}），点一键配置即可`);
    if (models.length === 0) {
      const key = await api.fetchTokenKey(r.tokenId).catch(() => "");
      if (key) await fetchModelsWith(key, effectiveBase).catch(() => undefined);
    }
  });

  const newToken = () => run("new-token", async () => {
    const key = await api.createToken("token-helper");
    setApiKey(key);
    setTokens(await api.listTokens().catch(() => []));
    setGroups(await api.listGroups().catch(() => groups));
    log("已创建新令牌并填入 Key，可在令牌行切换分组");
    await fetchModelsWith(key, effectiveBase).catch(() => undefined);
    goPage("start");
  });

  const toolCard = (t: ToolStatus) => {
    const tr = tests[t.id];
    return (
      <div key={t.id} className={`card ${t.configured ? "configured" : ""} ${openPanel === t.id ? "expanded" : ""}`}>
        <div className="card-head">
          <ToolLogoIcon id={t.id} name={t.name} />
          <div className="card-title"><b>{t.name}</b>
            <small>{TOOL_DESC[t.id] || t.note || ""}</small></div>
          <div className="badges">
            {toolGroups[t.id] !== undefined && toolKeysMasked[t.id]
              ? <span className="badge tool-key-badge" title={`分组 ${toolGroups[t.id] || "默认"} · 专属 Key ${toolKeysMasked[t.id]}`}>🔑 {toolGroups[t.id] || "默认分组"}</span>
              : toolKeysMasked[t.id] && <span className="badge tool-key-badge" title={`专属 Key ${toolKeysMasked[t.id]}`}>🔑 专属 Key</span>}
            {t.configured
                ? <span className="badge ok">● {tests[t.id]?.ok ? "已配置 · 连通正常" : "已配置"}</span>
                : t.installed
                  ? <span className="badge ok">● 已检测（未配置）</span>
                  : <span className="badge">● 未配置</span>}
          </div>
        </div>
        {t.configured && <p className="meta">{t.currentBase} · {t.currentModel}</p>}
        {t.note && <p className="hint">{t.note}</p>}
        {tr && <div className={`test-result ${tr.ok ? "ok" : "bad"}`}>{tr.ok ? "✓ " : "✗ "}{tr.message}{tr.ttftMs > 0 ? `（首包 ${tr.ttftMs}ms）` : ""}</div>}
        {t.canApply && account && (
          <div className="row" style={{ marginTop: 8 }}>
            <span className="hint" style={{ whiteSpace: "nowrap" }}>分组</span>
            <select className="input grow" value={toolGroups[t.id] ?? "__none__"}
              disabled={busy !== "" || groups.length === 0}
              title="选择平台分组，自动为该工具创建专属 API Key"
              onChange={(e) => ensureGroupKey(t, e.target.value)}>
              <option value="__none__" disabled>选分组自动建 Key</option>
              <option value="">默认分组</option>
              {groups.filter((g) => g.name !== "").map((g) => (
                <option key={g.name} value={g.name}>{g.name}{g.ratio ? ` ×${g.ratio}` : ""}{g.description ? ` · ${g.description}` : ""}</option>
              ))}
              {toolGroups[t.id] && !groups.some((g) => g.name === toolGroups[t.id]) && <option value={toolGroups[t.id]}>{toolGroups[t.id]}</option>}
            </select>
          </div>
        )}
        {t.canApply && (
          <div className="row" style={{ marginTop: 8 }}>
            <span className="hint" style={{ whiteSpace: "nowrap" }}>模型</span>
            {models.length > 0 ? (
              <select className="input grow" value={toolModelOf(toolModels, t.id)}
                onChange={(e) => { const v = e.target.value; setToolModels((p) => ({ ...p, [t.id]: v })); api.saveToolModel(t.id, v).catch(() => undefined); }}>
                {!models.includes(toolModelOf(toolModels, t.id)) && <option value={toolModelOf(toolModels, t.id)}>{toolModelOf(toolModels, t.id)}（默认）</option>}
                {models.map((m) => <option key={m} value={m}>{m}{m === DEFAULT_TOOL_MODELS[t.id] ? "（默认）" : ""}</option>)}
              </select>
            ) : (
              <input className="input grow" value={toolModelOf(toolModels, t.id)}
                onChange={(e) => setToolModels((p) => ({ ...p, [t.id]: e.target.value }))}
                onBlur={(e) => api.saveToolModel(t.id, e.target.value.trim()).catch(() => undefined)} />
            )}
          </div>
        )}
        {t.canApply && (
          <div className="actions">
            <button className={`btn ${t.configured ? "reapply" : "primary"}`} disabled={!toolReady(t) || busy !== ""} onClick={() => apply(t)}>
              {busy === "apply-" + t.id ? "配置中…" : t.configured ? "重新配置" : "一键配置"}
            </button>
            <button className="btn" disabled={!toolReady(t) || busy !== ""} onClick={() => test(t)}>
              {busy === "test-" + t.id ? "测试中…" : "测试连通"}
            </button>
            <button className="btn ghost danger" disabled={(t.id !== "cursor" && !t.hasBackup) || busy !== ""} onClick={() => restore(t)}>{t.configured || t.id === "cursor" ? "恢复原样" : "恢复"}</button>
            <button className="btn ghost" onClick={() => toggleHistory(t)}>
              {historyOpen === t.id ? "收起备份" : "备份历史"}
            </button>
            {t.id === "cursor" && (
              <button className="btn ghost" onClick={() => setOpenPanel(openPanel === t.id ? "" : t.id)}>
                {openPanel === t.id ? "收起" : "桌面版说明"}
              </button>
            )}
          </div>
        )}
        {historyOpen === t.id && (
          <div className="card-panel">
            <p className="hint">每次配置/重新配置/恢复前都会另存一个带时间戳的备份版本，不覆盖旧版；恢复任意一版前，当前状态也会先另存。</p>
            {(histories[t.id] || []).length === 0
              ? <p className="hint">暂无备份版本，第一次配置时自动生成。</p>
              : (histories[t.id] || []).map((v) => (
                <div key={v.id} className="row" style={{ justifyContent: "space-between" }}>
                  <span className="hint">{new Date(v.createdAt).toLocaleString()} · {OP_LABEL[v.operation] || v.operation} · {v.files.length} 个文件</span>
                  <button className="btn ghost" disabled={busy !== ""} onClick={() => restoreVersion(t, v)}>恢复此版</button>
                </div>
              ))}
          </div>
        )}
        {t.id === "cursor" && openPanel === t.id && grokPanel()}
      </div>
    );
  };

  const onVersionBadge = () => {
    if (update?.hasUpdate) {
      const rt = (window as unknown as { runtime?: { BrowserOpenURL?: (u: string) => void } }).runtime;
      if (rt?.BrowserOpenURL) rt.BrowserOpenURL(update.url);
      else window.open(update.url, "_blank", "noreferrer");
      log(update.message);
      return;
    }
    void run("update", async () => {
      const info = await api.checkUpdate();
      setUpdate(info);
      log(info.message, !info.message.includes("失败"));
    });
  };

  const saveToolKey = (tool: ToolStatus, clear = false) => run("toolkey-" + tool.id, async () => {
    const key = clear ? "" : (toolKeyInput[tool.id] || "").trim();
    await api.saveToolKey(tool.id, key);
    const s = await api.getSettings();
    setToolKeysMasked(s.toolKeysMasked || {});
    setToolGroups(s.toolGroups || {});
    setToolKeyInput((p) => ({ ...p, [tool.id]: "" }));
    log(clear ? `${tool.name} 专属 Key 已清除，改用通用 Key`
      : `${tool.name} 专属 Key 已保存（钥匙串存储），一键配置/测试将用专属 Key`);
    if (!clear && key && effectiveBase) {
      await fetchModelsWith(key, effectiveBase).catch(() => undefined);
    }
  });

  const grokPanel = () => (
    <div className="card-panel">
      <p className="hint">
        桌面版默认经本地桥使用你的 API，<b>免费套餐 / 未登录也能用</b>；一键配置会自动启动本地桥并修补客户端（先备份），
        重启 Grok Build 后在模型选择器选你的模型即可。终端版配置也已一并写好。
      </p>
      <div className="row">
        <label className="switch-row">
          <input type="checkbox" checked={bridgeEnabled} disabled={busy !== ""}
            onChange={(e) => toggleBridgeEnabled(e.target.checked)} />
          本地桥（默认开启；关闭时还原 Grok Build 指向官方）
        </label>
        <button className="btn small" disabled={busy !== "" || !bridge?.running}
          onClick={() => run("launch-grok", async () => { await api.launchGrokBuild(); log("已启动 Grok Build"); })}>
          启动 Grok Build
        </button>
      </div>
      <p className="hint">
        {bridge?.running ? `本地桥运行中：127.0.0.1:${bridge.port}，上游 ${bridge.upstream}。` : "本地桥未运行（填好节点与 Key 后一键配置会自动启动）。"}
        {grokDesktop?.installed ? ` 桌面版${grokDesktop.version ? ` v${grokDesktop.version}` : ""}：${grokDesktop.message}` : ""}
      </p>
      <label className="switch-row">
        <input type="checkbox" checked={keepBridge} onChange={(e) => {
          setKeepBridge(e.target.checked);
          api.savePreferences(e.target.checked, platform, authPath).catch(() => undefined);
        }} /> 关闭窗口时保持本地桥后台运行
      </label>
      <p className="hint">
        小字说明：修补只改后端指向与本地账号状态（不含你的真实 Key），客户端更新后修补会被覆盖，重新一键配置即可；
        若打开 Grok Build 出现「已切换到其他服务器」拦截，完全退出客户端后点卡片「恢复原样」即可回到官方。
        此方式游走 Grok Build 服务条款边缘，可能随版本失效，失效时终端版仍可用。
      </p>
    </div>
  );

  return (
    <div className="shell">
      {helpOpen && (
        <div className="help-overlay" onClick={() => setHelpOpen(false)}>
          <div className="help-panel" role="dialog" aria-label="帮助说明" onClick={(e) => e.stopPropagation()}>
            <div className="row"><h3 style={{ margin: 0 }}>帮助说明</h3><span className="spacer" style={{ flex: 1 }} />
              <button className="icon-btn" aria-label="关闭帮助" onClick={() => setHelpOpen(false)}>✕</button></div>
            <h4>使用步骤</h4>
            <ol className="guide">
              <li>点左下角「浏览器授权登录」跳网页确认，登录后不用填 Key。</li>
              <li>在「接入」每张工具卡选分组，自动创建该工具的专属 API Key。</li>
              <li>点「一键配置」，重启该工具后生效；可点「测试连通」验证。想手动填 Key 或改第三方地址，去设置「配置中心」。</li>
              <li>配置错了点「恢复」，回到配置前的原始状态。</li>
            </ol>
            <h4>常见问题</h4>
            <p className="hint"><b>一键配置按钮是灰的？</b>先授权登录并在卡片选分组自动建 Key，或在设置「配置中心」手动填 Key。</p>
            <p className="hint"><b>登录失败？</b>账号区只用浏览器授权登录，不用填用户名和密码；浏览器未登录时先在网页登录（验证码/两步验证也在网页完成），仍失败可粘贴 Key。</p>
            <p className="hint"><b>Grok Build（原 Cursor）桌面版怎么用？</b>一键配置默认开启本地桥并修补桌面版，免费/未登录也能用，重启客户端选模型即可；出现「已切换到其他服务器」拦截时，完全退出客户端后点「恢复原样」回到官方。本地桥可在卡片面板手动关。</p>
            <p className="hint"><b>切换分组？</b>直接在工具卡的分组下拉里换，专属 Key 自动跟随新分组。</p>
            <p className="hint">更多排查见<a href="https://github.com/Rodert/token-helper/blob/main/docs/%E8%B0%83%E8%AF%95%E6%8C%87%E5%8D%97.md" target="_blank" rel="noreferrer">调试指南</a>。</p>
          </div>
        </div>
      )}
      <aside className="sidebar">
        <div className="brand">
          <img className="brand-mark" src={LOGO_DATA_URI} alt="token-helper logo" />
          <div className="brand-text"><b>token-helper</b><small>一键配置 AI 工具</small></div>
        </div>
        {NAV.map((n) => (
          <button key={n.id} className={`nav-item ${active === n.id ? "active" : ""}`} onClick={() => goPage(n.id)}>
            <span aria-hidden>{n.icon}</span><span>{n.label}</span>
            {n.id === "start" && <span className="nav-count">{tools.length || 8}</span>}
          </button>
        ))}
        <button className={`account-entry ${active === "account" ? "active" : ""}`} onClick={() => goPage("account")}>
          <span className="account-avatar" aria-hidden>{account ? account.username[0]?.toUpperCase() : "◎"}</span>
          <span className="account-meta">
            <b>{account ? account.username : keyUsage ? (keyUsage.name || "API Key") : "账号登录"}</b>
            <small>{account ? "● 已登录" : keyUsage ? "● 已用 Key 查询" : "登录后自动拿 Key"}</small>
            {account && <span className="account-money">账户余额：{money(account.balance)}<br />累计已用：{money(account.used)}</span>}
            {!account && keyUsage && <span className="account-money">{keyUsage.unlimited ? "额度：不限额" : `账户余额：${keyMoney(keyUsage.balance)}`}<br />累计已用：{keyMoney(keyUsage.used)}</span>}
          </span>
        </button>
        <div className="sidebar-foot">
          🔒 Key 仅存系统钥匙串，仅保存在本机
        </div>
      </aside>

      <div className="main" ref={mainRef}>
        <div className="topbar">
          {version ? (
            <button type="button" onClick={onVersionBadge}
              className={`topbar-version${update?.hasUpdate ? " has-update" : ""}`}
              title={update?.hasUpdate ? `有新版本 v${update.latest}，点击更新` : "当前详细版本号，点击检查更新"}>
              版本 <b>v{version}</b>{update?.hasUpdate ? " ↑ 有新版本" : ""}
            </button>) : null}
          <span className="chip"><span className={`dot ${account || apiKey.trim() ? "on" : ""}`} />{account ? <>已登录：<b>{account.username}</b></> : apiKey.trim() ? "已填 API Key" : "未登录"}</span>
          <span className="chip">默认模型：<b>{model.trim() || "未选择"}</b></span>
          <span className="chip">已配置工具：<b>{configuredCount} / {tools.length}</b></span>
          <span className="spacer" />
          <button className="icon-btn" title="帮助说明" aria-label="帮助说明" onClick={() => setHelpOpen(true)}>？ 帮助说明</button>
          <button className="icon-btn" onClick={() => setTheme(theme === "dark" ? "light" : "dark")}>
            {theme === "dark" ? "☀ 浅色模式" : "☾ 深色模式"}
          </button>
          <button className="icon-btn" title="最大化 / 还原窗口" onClick={() => runtimeCall("WindowToggleMaximise")}>⛶ 最大化</button>
          <button className="icon-btn" title="全屏 / 退出全屏" onClick={() => runtimeCall("WindowFullscreen")}>全屏</button>
        </div>

        <div className="content">
          {secretWarning && <div className="warn-box">{secretWarning}</div>}

          {active === "start" && (<>
          <section id="start">
            <div className="section-head start-head"><div><h2>接入</h2><p>{account
              ? "每张卡选分组，自动创建该工具的专属 API Key，再点一键配置，不用自己填 Key"
              : "浏览器授权登录后，每张卡选分组自动建 Key；也可以在设置「配置中心」手动填 API Key"}</p></div>
            </div>
            {!account && !apiKey.trim() && (
              <div className="panel">
                <div className="row">
                  <button className="btn primary" onClick={() => goPage("account")}>🌐 浏览器授权登录</button>
                  <button className="btn" onClick={() => goPage("settings")}>手动填 API Key（配置中心）</button>
                </div>
                <p className="hint">登录后不用填 Key：每个工具选个分组就自动创建专属 Key。</p>
              </div>
            )}
            {modelsHint && <p className="hint">{modelsHint}</p>}
          </section>

          <section id="tools">
            <div className="section-head"><h2>平台接入一键配置 ({tools.length || 8})</h2>
              <p>{account ? "选分组自动建 Key，点一键配置写入，重启对应工具后生效" : "点一键配置写入，重启对应工具后生效"}</p>
              <span className="spacer" />
              <button className="btn small" onClick={refreshTools} disabled={busy !== ""}>重新探测</button>
            </div>
            {tools.length === 0
              ? <div className="panel empty">正在探测本机工具…</div>
              : <div className="grid">{tools.map(toolCard)}</div>}
          </section>
          </>)}

          {active === "custom-tools" && (
          <section id="custom-tools">
            <div className="section-head"><h2>工具</h2><p>定制化小工具，一键开关、随时还原</p></div>
            <div className="grid">
              <div className={`card ${claudeZh?.applied ? "configured" : ""}`}>
                <div className="card-head">
                  <ToolLogoIcon id="claude-desktop" name="Claude 桌面端" />
                  <div className="card-title"><b>Claude 桌面端汉化</b>
                    <small>轻量补丁：中文界面，不改程序包、不重签名</small></div>
                  <div className="badges">
                    {claudeZh?.applied
                      ? <span className="badge ok">● 已汉化</span>
                      : claudeZh?.installed
                        ? <span className="badge ok">● 已检测（未汉化）</span>
                        : <span className="badge">● 未检测到 Claude</span>}
                  </div>
                </div>
                <p className="hint">{claudeZh?.message || "正在检测 Claude 桌面端…"}</p>
                {claudeZhNotice && <p className="hint" style={{ color: claudeZhNotice.ok ? "var(--ok, #2e9e5b)" : "#e5484d", fontWeight: 600 }}>{claudeZhNotice.text}</p>}
                {claudeZhNotice && !claudeZhNotice.ok && claudeZhNotice.text.includes("应用管理") && (
                  <div className="actions"><button className="btn primary" onClick={() => void api.openAppManagementSettings().catch((e) => setClaudeZhNotice({ text: `打开设置失败：${String(e)}。请手动打开系统设置→隐私与安全性→应用管理，开启 token-helper`, ok: false }))}>打开应用管理设置</button></div>
                )}
                <p className="hint">覆盖主窗口、侧边栏、设置与常用对话框；系统菜单与在线页面可能仍为英文。翻译资源来自开源中文包（MIT），应用前自动备份原文件。</p>
                <div className="actions">
                  <button className={`btn ${claudeZh?.applied ? "reapply" : "primary"}`}
                    disabled={busy !== "" || !claudeZh?.installed}
                    onClick={() => run("claude-zh", async () => {
                      setClaudeZhNotice({ text: "正在汉化：自动退出 Claude→写入中文→自动重开。若弹出系统授权/协议弹窗，请点允许/同意，不要关闭弹窗…", ok: true });
                      try {
                        const r = await api.applyClaudeZh();
                        setClaudeZhNotice({ text: r.message, ok: true });
                        log(`Claude 桌面端汉化：${r.message}`);
                      } catch (e) {
                        setClaudeZhNotice({ text: `汉化失败：${String(e)}`, ok: false });
                        throw e;
                      }
                      setClaudeZh(await api.claudeZhStatus().catch(() => claudeZh));
                    })}>
                    {busy === "claude-zh" ? "汉化中…" : claudeZhNotice && !claudeZhNotice.ok ? "重试汉化" : claudeZh?.applied ? "重新汉化" : "一键汉化"}
                  </button>
                  <button className="btn ghost danger" disabled={busy !== "" || !claudeZh?.applied}
                    onClick={() => { if (window.confirm("还原 Claude 桌面端为汉化前的原始状态？")) void run("claude-zh-restore", async () => {
                      try {
                        const r = await api.restoreClaudeZh();
                        setClaudeZhNotice({ text: r.message, ok: true });
                        log(`Claude 桌面端汉化：${r.message}`);
                      } catch (e) {
                        setClaudeZhNotice({ text: `还原失败：${String(e)}`, ok: false });
                        throw e;
                      }
                      setClaudeZh(await api.claudeZhStatus().catch(() => claudeZh));
                    }); }}>
                    一键还原
                  </button>
                  <button className="btn ghost" disabled={busy !== ""}
                    onClick={() => run("claude-zh-check", async () => {
                      try { const st = await api.claudeZhStatus(); setClaudeZh(st); setClaudeZhNotice({ text: st.message, ok: st.applied }); }
                      catch (e) { setClaudeZhNotice({ text: `检测失败：${String(e)}`, ok: false }); throw e; }
                    })}>
                    重新检测
                  </button>
                </div>
              </div>
            </div>
          </section>
          )}

          {active === "skills" && (
          <section id="skills">
            <div className="section-head"><h2>技能广场</h2><p>画图等各类技能将逐步上架</p></div>
            <div className="panel empty">技能正在筹备中，敬请期待。后续技能会在这里以卡片形式上架，一键启用。</div>
          </section>
          )}

          {active === "account" && (
          <section id="account">
            <div className="section-head"><h2>账号</h2><p>登录后自动拿 Key、看余额与累计已用、切换分组</p></div>
            <div className="panel">
              {account ? (
                <>
                  <div className="row">
                    <b>{account.username}</b>
                    <span className="badge ok">余额 {money(account.balance)}</span>
                    <span className="badge">累计已用 {money(account.used)}</span>
                    <span className="spacer" style={{ flex: 1 }} />
                    <button className="btn small" onClick={() => run("tokens", async () => {
                      setAccount(await api.accountSelf().catch(() => account));
                      setTokens(await api.listTokens());
                      setGroups(await api.listGroups().catch(() => groups));
                    })} disabled={busy !== ""}>刷新余额/令牌</button>
                    <button className="btn small" onClick={newToken} disabled={busy !== ""}>新建令牌并填入</button>
                    <button className="btn small ghost" onClick={() => run("logout", async () => { await api.logout(); setAccount(null); setTokens([]); })} disabled={busy !== ""}>退出登录</button>
                  </div>
                  {tokens.length === 0
                    ? <div className="empty">暂无令牌，点「新建令牌并填入」创建一个。</div>
                    : tokens.map((t) => (
                      <div className="token-row" key={t.id}>
                        <b>{t.name}</b>
                        {selectedToken === t.id && <span className="badge ok">当前使用</span>}
                        <select className="input" style={{ width: "auto", padding: "4px 8px" }} value={t.group}
                          disabled={busy !== "" || groups.length === 0}
                          title="切换分组（Codex 等多分组在此切换）"
                          onChange={(e) => switchGroup(t, e.target.value)}>
                          <option value="">默认分组</option>
                          {groups.map((g) => (
                            <option key={g.name} value={g.name}>{g.name}{g.ratio ? ` ×${g.ratio}` : ""}</option>
                          ))}
                          {t.group && !groups.some((g) => g.name === t.group) && <option value={t.group}>{t.group}</option>}
                        </select>
                        {t.status !== 1 && <span className="badge warn">已禁用</span>}
                        <code>{t.keyMasked}</code>
                        <span style={{ flex: 1 }} />
                        <button className="btn small primary" onClick={() => useToken(t)} disabled={busy !== "" || t.status !== 1}>填入此 Key</button>
                      </div>
                    ))}
                </>
              ) : (
                <>
                  <div className="row">
                    <input className="input grow" placeholder="https://ai.silicogrove.com" value={platform} onChange={(e) => setPlatform(e.target.value)} />
                    <button className="btn primary" onClick={doBrowserLogin} disabled={busy !== "" || !platform.trim()}>
                      {authWaiting ? "等待浏览器授权…" : "🌐 浏览器授权登录"}
                    </button>
                  </div>
                  <p className="hint">不用在应用里填用户名和密码：浏览器已登录平台时，点按钮在网页确认即可自动跳回；浏览器未登录时，授权页会引导你先在网页登录。登录后余额、累计已用、令牌分组与 Key 全部自动就绪。</p>
                </>
              )}
            </div>
          </section>
          )}

          {active === "settings" && (
          <section id="settings">
            <div className="section-head"><h2>设置</h2></div>
            <div className="panel">
                <h3>配置中心</h3>
                <p className="hint">手动配置统一放这里：接入地址、通用 API Key、每工具专属 Key。授权登录后在「接入」选分组自动建 Key 的用户不用改这里。</p>
                <label className="field step-label">接入地址（第三方）</label>
                <div className="row">
                  <input className="input grow" placeholder="留空使用默认接入；填第三方地址则改用第三方，如 https://your-api.example.com"
                    value={manualBase} onChange={(e) => setManualBase(e.target.value)} />
                  <button className="btn" disabled={busy !== ""} onClick={() => run("save-manual", async () => {
                    await api.saveSettings(effectiveBase, apiKey.trim(), model.trim());
                    log(manualBase.trim() ? `接入地址已改为第三方 ${manualBase.trim()}` : "已恢复默认接入");
                  })}>保存</button>
                </div>
                {customDomain && <div className="warn-box">注意：你的 API Key 将发送到第三方域名 <b>{customDomain}</b>，请确认这是你信任的服务商。</div>}
                <label className="field step-label">通用 API Key</label>
                <div className="row">
                  <input className="input grow" type={showKey ? "text" : "password"} placeholder="sk-..."
                    value={apiKey} onChange={(e) => setApiKey(e.target.value)} autoComplete="off" />
                  <button className="btn" onClick={() => setShowKey(!showKey)}>{showKey ? "隐藏" : "显示"}</button>
                  <button className="btn primary" disabled={busy !== ""} onClick={() => run("save-key", async () => {
                    await api.saveSettings(effectiveBase, apiKey.trim(), model.trim());
                    log("通用 API Key 已保存（钥匙串存储）");
                  })}>保存</button>
                </div>
                <label className="field step-label">默认模型 &amp; 测试</label>
                <div className="row">
                  {models.length > 0 ? (
                    <select className="input grow" value={model} onChange={(e) => setModel(e.target.value)}>
                      {models.map((m) => <option key={m} value={m}>{m}</option>)}
                    </select>
                  ) : (
                    <input className="input grow" placeholder="模型名，如 gpt-6.2-sol"
                      value={model} onChange={(e) => setModel(e.target.value)} />
                  )}
                  <button className="btn conn-btn" onClick={connectivityTest} disabled={busy !== "" || !ready}>
                    {busy === "conn" ? "测试中…" : "⚡ 连通性测试"}
                  </button>
                </div>
                {connTest && <p className={`conn-result ${connTest.ok ? "ok" : "bad"}`}>
                  {connTest.ok ? `✓ 连通正常（流式测试通过${connTest.ttftMs > 0 ? ` · 延迟 ${connTest.ttftMs}ms` : ""}）` : `✗ ${connTest.message}`}
                </p>}
                <label className="field step-label">每工具专属 API Key</label>
                <p className="hint">没填的工具用上面的通用 Key；授权登录选分组自动建的 Key 也显示在这里，可手动替换或清除。</p>
                {tools.map((t) => (
                  <div className="row" key={t.id} style={{ marginTop: 6 }}>
                    <span className="hint" style={{ minWidth: 150 }}>{t.name}{toolKeysMasked[t.id] ? ` · ${toolKeysMasked[t.id]}` : ""}</span>
                    <input className="input grow" type="password" autoComplete="off"
                      placeholder={toolKeysMasked[t.id] ? "输入新 Key 替换" : "专属 API Key（sk-...）"}
                      value={toolKeyInput[t.id] || ""}
                      onChange={(e) => setToolKeyInput((prev) => ({ ...prev, [t.id]: e.target.value }))} />
                    <button className="btn small primary" disabled={busy !== "" || !(toolKeyInput[t.id] || "").trim()}
                      onClick={() => saveToolKey(t)}>保存</button>
                    {toolKeysMasked[t.id] && (
                      <button className="btn small ghost danger" disabled={busy !== ""}
                        onClick={() => saveToolKey(t, true)}>清除</button>
                    )}
                  </div>
                ))}
            </div>
            <div className="panel">
                <h3>更新与关于</h3>
                <p className="hint">有新版本时顶部版本号会变橙色，点击即可更新。窗口可拖动缩放，顶部按钮可最大化/全屏。配置写入前自动备份到 <code>~/.token-helper/backups</code>，恢复按钮回到修改前状态。</p>
                <p className="hint">构建信息：版本 <code>v{buildInfo?.version || version}</code> · commit <code>{buildInfo?.commit || "unknown"}</code> · 构建时间 <code>{buildInfo?.builtAt || "unknown"}</code></p>
            </div>
          </section>
          )}

          {active === "logs" && (
          <section id="logs">
            <div className="section-head"><h2>使用日志</h2><p>本机操作记录，不含明文 Key</p></div>
            <div className="panel"><p className="hint">构建信息：版本 <code>v{buildInfo?.version || version}</code> · commit <code>{buildInfo?.commit || "unknown"}</code> · 构建时间 <code>{buildInfo?.builtAt || "unknown"}</code></p></div>
            <div className="panel">
                <h3>操作日志</h3>
                {logs.length === 0
                  ? <div className="empty">暂无操作</div>
                  : <ul className="logs">{logs.map((l, i) => (
                      <li key={i} className={l.ok ? "" : "bad"}><time>{l.time}</time><span>{l.text}</span></li>
                    ))}</ul>}
            </div>
          </section>
          )}
        </div>
      </div>
    </div>
  );
}
