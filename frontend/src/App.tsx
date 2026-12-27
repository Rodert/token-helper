// Main UI: server picker, key/model panel, tool cards, operation log.
import { useCallback, useEffect, useMemo, useState } from "react";
import { api, AccountInfo, BridgeStatus, NodeInfo, PingResult, TokenInfo, ToolStatus, UpdateInfo } from "./api";

interface LogLine { time: string; text: string; ok: boolean }

export default function App() {
  const [tools, setTools] = useState<ToolStatus[]>([]);
  const [nodes, setNodes] = useState<NodeInfo[]>([]);
  const [baseUrl, setBaseUrl] = useState("");
  const [customUrl, setCustomUrl] = useState("");
  const [useCustom, setUseCustom] = useState(false);
  const [apiKey, setApiKey] = useState("");
  const [showKey, setShowKey] = useState(false);
  const [model, setModel] = useState("");
  const [models, setModels] = useState<string[]>([]);
  const [pings, setPings] = useState<Record<string, PingResult>>({});
  const [busy, setBusy] = useState("");
  const [logs, setLogs] = useState<LogLine[]>([]);
  const [bridge, setBridge] = useState<BridgeStatus | null>(null);
  const [keepBridge, setKeepBridge] = useState(true);
  const [secretWarning, setSecretWarning] = useState("");
  const [platform, setPlatform] = useState("https://ai.chongplus.plus");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [account, setAccount] = useState<AccountInfo | null>(null);
  const [tokens, setTokens] = useState<TokenInfo[]>([]);
  const [update, setUpdate] = useState<UpdateInfo | null>(null);
  const [version, setVersion] = useState("");

  const log = useCallback((text: string, ok = true) => {
    setLogs((prev) => [{ time: new Date().toLocaleTimeString(), text, ok }, ...prev].slice(0, 50));
  }, []);

  const refreshTools = useCallback(async () => {
    try { setTools(await api.getTools()); } catch (e) { log(`探测工具失败：${String(e)}`, false); }
  }, [log]);

  useEffect(() => {
    (async () => {
      const [ns, s] = await Promise.all([api.getNodes(), api.getSettings()]);
      setNodes(ns);
      if (s.baseUrl) {
        if (ns.some((n) => n.baseUrl === s.baseUrl)) setBaseUrl(s.baseUrl);
        else { setUseCustom(true); setCustomUrl(s.baseUrl); }
      } else if (ns.length > 0) setBaseUrl(ns[0].baseUrl);
      setApiKey(s.apiKey || "");
      setModel(s.model || "");
      setKeepBridge(s.keepBridgeOnClose !== false);
      if (s.platformUrl) setPlatform(s.platformUrl);
      if (s.username) setUsername(s.username);
      if (s.secretWarning) setSecretWarning(s.secretWarning);
      setVersion(await api.getVersion().catch(() => ""));
      setBridge(await api.bridgeStatus().catch(() => null));
      api.accountSelf().then(setAccount).catch(() => undefined);
      // 网页一键唤起：token-helper://configure?code=... 由桌面端转发到这里
      const rt = (window as unknown as { runtime?: { EventsOn?: (n: string, cb: (raw: string) => void) => void } }).runtime;
      rt?.EventsOn?.("deeplink", (raw: string) => {
        api.handleDeeplink(raw).then((r) => {
          setApiKey(r.apiKey);
          if (r.model) setModel(r.model);
          log(`已通过网页一键唤起获取配置（节点 ${r.baseUrl}），请确认模型后点一键配置`);
        }).catch((e) => log(`一键唤起失败：${String(e)}`, false));
      });
      await refreshTools();
    })();
  }, [refreshTools]);

  const effectiveBase = useCustom ? customUrl.trim() : baseUrl;
  const customDomain = useMemo(() => {
    if (!useCustom || !effectiveBase) return "";
    try { return new URL(effectiveBase).host; } catch { return effectiveBase; }
  }, [useCustom, effectiveBase]);

  const run = async (key: string, fn: () => Promise<void>) => {
    setBusy(key);
    try { await fn(); } catch (e) { log(String(e), false); } finally { setBusy(""); }
  };

  const pingAll = () => run("ping", async () => {
    const targets = [...nodes.map((n) => n.baseUrl), ...(useCustom && customUrl.trim() ? [customUrl.trim()] : [])];
    for (const t of targets) {
      const r = await api.pingNode(t);
      setPings((p) => ({ ...p, [t]: r }));
      log(r.reachable ? `${t} 可达，${r.latencyMs}ms` : `${t} 不可达：${r.error || r.status}`, r.reachable);
    }
  });

  const fetchModels = () => run("models", async () => {
    if (!apiKey.trim()) { log("请先填写 API Key", false); return; }
    const list = await api.fetchModels(effectiveBase, apiKey.trim());
    setModels(list);
    if (list.length > 0 && !list.includes(model)) setModel(list[0]);
    log(`拉取到 ${list.length} 个模型`);
  });

  const test = (tool: ToolStatus) => run("test-" + tool.id, async () => {
    const r = await api.testConnection(tool.id, effectiveBase, apiKey.trim(), model.trim());
    log(`${tool.name} 测试（${r.protocol}）：${r.message}`, r.ok);
  });

  const apply = (tool: ToolStatus) => run("apply-" + tool.id, async () => {
    const r = await api.applyTool(tool.id, effectiveBase, apiKey.trim(), model.trim());
    log(`${tool.name}：${r.message}`);
    await refreshTools();
  });

  const restore = (tool: ToolStatus) => run("restore-" + tool.id, async () => {
    const r = await api.restoreTool(tool.id);
    log(`${tool.name}：${r.message}`);
    await refreshTools();
  });

  const toggleBridge = () => run("bridge", async () => {
    if (bridge?.running) { setBridge(await api.stopBridge()); log("Cursor Bridge 已停止"); return; }
    const st = await api.startBridge(effectiveBase, apiKey.trim(), model.trim());
    setBridge(st);
    log(`Cursor Bridge 已启动：${st.baseUrl}，Cursor 里 API Key 填实例令牌 ${st.token}`);
  });

  const doLogin = () => run("login", async () => {
    const info = await api.login(platform.trim(), username.trim(), password);
    setAccount(info); setPassword("");
    setTokens(await api.listTokens().catch(() => []));
    log(`登录成功：${info.username}，余额约 $${info.balanceUsd.toFixed(2)}`);
  });

  const useToken = (t: TokenInfo) => run("token-" + t.id, async () => {
    const key = await api.fetchTokenKey(t.id);
    setApiKey(key);
    log(`已填入令牌「${t.name}」的 Key`);
  });

  const newToken = () => run("new-token", async () => {
    const key = await api.createToken("token-helper");
    setApiKey(key);
    setTokens(await api.listTokens().catch(() => []));
    log("已创建新令牌并填入 Key");
  });

  const ready = effectiveBase !== "" && apiKey.trim() !== "" && model.trim() !== "";

  return (
    <div className="layout">
      <header>
        <h1>token-helper</h1>
        <p>一键把 API 配置进 Claude Code、Codex、WorkBuddy、Cursor 等工具，不用手改配置文件。Key 优先存系统钥匙串，只保存在本机。{version && ` v${version}`}</p>
        {secretWarning && <p className="warn">{secretWarning}</p>}
      </header>

      <section className="panel">
        <h2>1. 选择 API 节点</h2>
        <div className="row wrap">
          {nodes.map((n) => (
            <label key={n.baseUrl} className={`node ${!useCustom && baseUrl === n.baseUrl ? "selected" : ""}`}>
              <input type="radio" checked={!useCustom && baseUrl === n.baseUrl}
                onChange={() => { setUseCustom(false); setBaseUrl(n.baseUrl); }} />
              <span>{n.name}</span>
              <code>{n.baseUrl}</code>
              {pings[n.baseUrl] && (
                <em className={pings[n.baseUrl].reachable ? "ok" : "bad"}>
                  {pings[n.baseUrl].reachable ? `${pings[n.baseUrl].latencyMs}ms` : "不可达"}
                </em>
              )}
            </label>
          ))}
          <label className={`node ${useCustom ? "selected" : ""}`}>
            <input type="radio" checked={useCustom} onChange={() => setUseCustom(true)} />
            <span>自定义第三方 API</span>
          </label>
          <button onClick={pingAll} disabled={busy !== ""}>测速</button>
        </div>
        {useCustom && (
          <>
            <input className="input" placeholder="https://your-api.example.com" value={customUrl}
              onChange={(e) => setCustomUrl(e.target.value)} />
            {customDomain && (
              <p className="warn">注意：你的 API Key 将发送到第三方域名 <b>{customDomain}</b>，请确认这是你信任的服务商。</p>
            )}
          </>
        )}
      </section>

      <section className="panel">
        <h2>2. 填写 API Key 与模型</h2>
        <div className="row">
          <input className="input grow" type={showKey ? "text" : "password"} placeholder="sk-..."
            value={apiKey} onChange={(e) => setApiKey(e.target.value)} autoComplete="off" />
          <button onClick={() => setShowKey(!showKey)}>{showKey ? "隐藏" : "显示"}</button>
          <button onClick={fetchModels} disabled={busy !== "" || !effectiveBase}>拉取模型列表</button>
        </div>
        <div className="row">
          {models.length > 0 ? (
            <select className="input grow" value={model} onChange={(e) => setModel(e.target.value)}>
              {models.map((m) => <option key={m} value={m}>{m}</option>)}
            </select>
          ) : (
            <input className="input grow" placeholder="模型名，如 gpt-5.6-sol / claude-sonnet-5-5"
              value={model} onChange={(e) => setModel(e.target.value)} />
          )}
        </div>
      </section>

      <section className="panel">
        <h2>3. 一键配置工具</h2>
        {!ready && <p className="hint">先选好节点、填好 Key 和模型，下面的按钮才会启用。写入前会自动备份原配置，可一键恢复。</p>}
        <div className="grid">
          {tools.map((t) => (
            <div key={t.id} className="card">
              <div className="card-head">
                <b>{t.name}</b>
                <span className={t.installed ? "badge ok" : "badge"}>{t.installed ? "已安装" : "未探测到"}</span>
                {t.configured && <span className="badge ok">已配置</span>}
              </div>
              {t.configured && <p className="meta">{t.currentBase} · {t.currentModel}</p>}
              {t.configPath && <p className="meta mono">{t.configPath}</p>}
              {t.note && <p className="hint">{t.note}</p>}
              {t.canApply && (
                <div className="row">
                  <button className="primary" disabled={!ready || busy !== ""} onClick={() => apply(t)}>一键配置</button>
                  <button disabled={!ready || busy !== ""} onClick={() => test(t)}>测试连通</button>
                  <button disabled={!t.hasBackup || busy !== ""} onClick={() => restore(t)}>恢复原配置</button>
                </div>
              )}
            </div>
          ))}
        </div>
        <button onClick={refreshTools} disabled={busy !== ""}>重新探测</button>
      </section>

      <section className="panel">
        <h2>账号登录（可选，自动拿 Key）</h2>
        {account ? (
          <>
            <p className="meta">{account.username} · 余额约 ${account.balanceUsd.toFixed(2)}（额度 {account.quota}）</p>
            <div className="row wrap">
              <button onClick={() => run("tokens", async () => setTokens(await api.listTokens()))} disabled={busy !== ""}>刷新令牌列表</button>
              <button onClick={newToken} disabled={busy !== ""}>新建令牌并填入</button>
              <button onClick={() => run("logout", async () => { await api.logout(); setAccount(null); setTokens([]); })} disabled={busy !== ""}>退出登录</button>
            </div>
            {tokens.map((t) => (
              <div className="row" key={t.id}>
                <span>{t.name}（{t.group || "默认分组"}）{t.status !== 1 ? " · 已禁用" : ""}</span>
                <code>{t.keyMasked}</code>
                <button onClick={() => useToken(t)} disabled={busy !== "" || t.status !== 1}>填入此 Key</button>
              </div>
            ))}
          </>
        ) : (
          <>
            <div className="row">
              <input className="input" placeholder="平台地址" value={platform} onChange={(e) => setPlatform(e.target.value)} />
              <input className="input" placeholder="用户名" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" />
              <input className="input" type="password" placeholder="密码" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" />
              <button className="primary" onClick={doLogin} disabled={busy !== "" || !username || !password}>登录</button>
            </div>
            <p className="hint">登录后可查看余额、选令牌自动填入。平台开启验证码/两步验证时请改用粘贴 Key 或网页一键唤起。密码只发往平台地址，不保存。</p>
          </>
        )}
      </section>

      <section className="panel">
        <h2>Cursor Bridge</h2>
        <p className="meta">{bridge?.running ? `运行中：${bridge.baseUrl} → ${bridge.upstream}` : "未运行。配置 Cursor 时会自动启动。"}</p>
        {bridge?.running && (
          <p className="hint">Cursor 设置 → Models：开启 Override OpenAI Base URL 填 <code>{bridge.baseUrl}</code>，OpenAI API Key 填实例令牌 <code>{bridge.token}</code>，添加模型 <code>{bridge.model || model}</code>。Bridge 关闭后 Cursor 将无法请求。</p>
        )}
        <div className="row">
          <button onClick={toggleBridge} disabled={busy !== "" || (!bridge?.running && !ready)}>{bridge?.running ? "停止 Bridge" : "启动 Bridge"}</button>
          <label>
            <input type="checkbox" checked={keepBridge} onChange={(e) => {
              setKeepBridge(e.target.checked);
              api.savePreferences(e.target.checked, platform).catch(() => undefined);
            }} /> 关闭窗口时保持 Bridge 后台运行（再次打开应用恢复窗口）
          </label>
        </div>
      </section>

      <section className="panel">
        <h2>更新</h2>
        <div className="row">
          <button onClick={() => run("update", async () => setUpdate(await api.checkUpdate()))} disabled={busy !== ""}>检查更新</button>
          {update && <span className="meta">{update.message}</span>}
          {update?.hasUpdate && <a href={update.url} target="_blank" rel="noreferrer">打开下载页</a>}
        </div>
      </section>

      <section className="panel">
        <h2>操作日志</h2>
        {logs.length === 0 ? <p className="hint">暂无操作</p> : (
          <ul className="logs">
            {logs.map((l, i) => <li key={i} className={l.ok ? "" : "bad"}>[{l.time}] {l.text}</li>)}
          </ul>
        )}
      </section>
    </div>
  );
}
