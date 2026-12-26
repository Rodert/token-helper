import { useCallback, useEffect, useMemo, useState } from "react";
import { api, NodeInfo, PingResult, ToolStatus } from "./api";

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

  const ready = effectiveBase !== "" && apiKey.trim() !== "" && model.trim() !== "";

  return (
    <div className="layout">
      <header>
        <h1>token-helper</h1>
        <p>一键把 API 配置进 Claude Code、Codex、WorkBuddy 等工具，不用手改配置文件。Key 只保存在本机。</p>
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
