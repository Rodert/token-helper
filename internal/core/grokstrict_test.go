// Strict Grok Build patch/status regression tests (2026-12-28 真机假阳性).
package core

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 状态假阳性回归：manifest 存在或 state 单键本地都不许报已修补。
func TestGrokStatusNoFalsePositive(t *testing.T) {
	e := testEngine(t)
	dbPath, _ := makeGrokFixture(t, e)

	// 只有 manifest（旧实现 OR 判定直接 Patched=true）。
	manifest := grokBundleManifest{AppDir: e.GrokAppDir, Version: "3.36.4"}
	raw, _ := json.Marshal(manifest)
	if err := os.MkdirAll(filepath.Dir(e.grokBundleManifestPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, e.grokBundleManifestPath(), string(raw))
	st := e.GrokDesktopStatus()
	if st.Patched {
		t.Fatalf("仅 manifest 存在不许报已修补: %+v", st)
	}
	if len(st.Issues) == 0 || !strings.Contains(st.Message, "未完全生效") {
		t.Fatalf("应逐项列明未生效: %+v", st)
	}

	// 只有 state 后端本地（真机拦截现状）同样不许报已修补。
	_ = os.Remove(e.grokBundleManifestPath())
	db, _ := sql.Open("sqlite", dbPath)
	_, _ = db.Exec(`UPDATE ItemTable SET value='http://127.0.0.1:18969' WHERE key='cursorAuth/storedServerBackendUrl'`)
	db.Close()
	st = e.GrokDesktopStatus()
	if st.Patched {
		t.Fatalf("仅 state 本地不许报已修补: %+v", st)
	}
	joined := strings.Join(st.Issues, "；")
	if !strings.Contains(joined, "workbench.desktop.main.js") ||
		!strings.Contains(joined, "workbench.glass.main.js") {
		t.Fatalf("未生效项应含双 workbench: %s", joined)
	}

	// 完整修补后才报已修补且无未生效项。
	if err := e.PatchGrokDesktop("th-testtoken", DefaultBridgePort, "gpt-x"); err != nil {
		t.Fatal(err)
	}
	st = e.GrokDesktopStatus()
	if !st.Patched || len(st.Issues) != 0 {
		t.Fatalf("完整修补应报已修补: %+v", st)
	}
	// 篡改校验和后立刻不再报已修补。
	productPath := filepath.Join(e.GrokAppDir, "product.json")
	var product map[string]any
	praw, _ := os.ReadFile(productPath)
	_ = json.Unmarshal(praw, &product)
	product["checksums"].(map[string]any)["vs/workbench/workbench.glass.main.js"] = "bogus"
	data, _ := json.MarshalIndent(product, "", "  ")
	writeFile(t, productPath, string(data))
	st = e.GrokDesktopStatus()
	if st.Patched || !strings.Contains(strings.Join(st.Issues, "；"), "校验和不一致") {
		t.Fatalf("校验和不一致不许报已修补: %+v", st)
	}
}

// 双文件必须都处理：glass 缺失时报错且 desktop 不被部分修补。
func TestGrokPatchRequiresBothWorkbenchFiles(t *testing.T) {
	e := testEngine(t)
	_, appDir := makeGrokFixture(t, e)
	desktopPath := filepath.Join(appDir, "out/vs/workbench/workbench.desktop.main.js")
	orig, _ := os.ReadFile(desktopPath)
	if err := os.Remove(filepath.Join(appDir, "out/vs/workbench/workbench.glass.main.js")); err != nil {
		t.Fatal(err)
	}
	err := e.PatchGrokDesktop("th-x", DefaultBridgePort, "m")
	if err == nil || !strings.Contains(err.Error(), "workbench.glass.main.js") {
		t.Fatalf("glass 缺失应明确报错: %v", err)
	}
	if now, _ := os.ReadFile(desktopPath); string(now) != string(orig) {
		t.Fatal("部分成功：desktop 被修补但整体报错未回滚")
	}
}

// 地址形态变体全替换 + 残留形态报错不改动。
func TestGrokBackendAddressVariants(t *testing.T) {
	in := []byte(strings.Join([]string{
		`a="https://api2.cursor.sh"`,
		`b="http://api2.cursor.sh:80/x"`,
		`c="https://api2.cursor.sh:443"`,
		`d="https:\/\/api2.cursor.sh"`,
		`e="api2.cursor.sh"`,
		`f=/api2\.cursor\.sh/`,
		`g="https://marketplace.cursor.sh"`,
	}, ";"))
	out, n := patchGrokBackendAddress(in, DefaultBridgePort)
	if n != 6 {
		t.Fatalf("变体替换处数应为 6，实际 %d: %s", n, out)
	}
	if grokOfficialResidual.Match(out) {
		t.Fatalf("替换后仍有官方残留: %s", out)
	}
	for _, want := range []string{
		`a="http://127.0.0.1:18969"`, `d="http:\/\/127.0.0.1:18969"`,
		`e="127.0.0.1:18969"`, `f=/127\.0\.0\.1:18969/`,
		`g="https://marketplace.cursor.sh"`, // 非后端子域不动
	} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("变体替换结果缺少 %q: %s", want, out)
		}
	}

	// 无法安全替换的编码形态：修补报错且文件不变。
	e := testEngine(t)
	_, appDir := makeGrokFixture(t, e)
	glassPath := filepath.Join(appDir, "out/vs/workbench/workbench.glass.main.js")
	writeFile(t, glassPath, `fetch("https://api2%2ecursor.sh")`)
	desktopPath := filepath.Join(appDir, "out/vs/workbench/workbench.desktop.main.js")
	orig, _ := os.ReadFile(desktopPath)
	if err := e.PatchGrokDesktop("th-x", DefaultBridgePort, "m"); err == nil {
		t.Fatal("残留官方形态应报错，不许报成功")
	}
	if now, _ := os.ReadFile(desktopPath); string(now) != string(orig) {
		t.Fatal("残留报错时 desktop 不应被改动")
	}
}

// product.json 校验和缺键：报错回滚，不静默跳过。
func TestGrokPatchChecksumMustSync(t *testing.T) {
	e := testEngine(t)
	_, appDir := makeGrokFixture(t, e)
	productPath := filepath.Join(appDir, "product.json")
	var product map[string]any
	raw, _ := os.ReadFile(productPath)
	_ = json.Unmarshal(raw, &product)
	delete(product["checksums"].(map[string]any), "vs/workbench/workbench.glass.main.js")
	data, _ := json.MarshalIndent(product, "", "  ")
	writeFile(t, productPath, string(data))
	desktopPath := filepath.Join(appDir, "out/vs/workbench/workbench.desktop.main.js")
	orig, _ := os.ReadFile(desktopPath)
	err := e.PatchGrokDesktop("th-x", DefaultBridgePort, "m")
	if err == nil || !strings.Contains(err.Error(), "checksums") {
		t.Fatalf("校验和缺键应明确报错: %v", err)
	}
	if now, _ := os.ReadFile(desktopPath); string(now) != string(orig) {
		t.Fatal("校验和无法同步时不应改动 workbench")
	}
}

// settings.json 是 JSONC（注释+尾逗号）：修补保留注释、还原干净；
// 损坏 JSONC 明确报错并回滚 bundle/state。
func TestGrokSettingsJSONC(t *testing.T) {
	e := testEngine(t)
	dbPath, appDir := makeGrokFixture(t, e)
	settingsPath := grokUserSettingsPath(dbPath)
	writeFile(t, settingsPath, "{\n  // 用户注释保留\n  \"editor.fontSize\": 14,\n}\n")
	if err := e.PatchGrokDesktop("th-x", DefaultBridgePort, "m"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(settingsPath)
	if !strings.Contains(string(raw), "用户注释保留") ||
		!strings.Contains(string(raw), `"cursor.general.disableHttp2": true`) ||
		!strings.Contains(string(raw), `"http.proxySupport": "on"`) {
		t.Fatalf("JSONC 修补异常: %s", raw)
	}
	if err := e.RestoreGrokDesktop(); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(settingsPath)
	if strings.Contains(string(raw), "disableHttp2") || !strings.Contains(string(raw), "editor.fontSize") ||
		!strings.Contains(string(raw), "用户注释保留") {
		t.Fatalf("JSONC 还原异常: %s", raw)
	}
	if _, err := parseJSONCMap(raw); err != nil {
		t.Fatalf("还原后 settings 应可解析: %v\n%s", err, raw)
	}

	// 损坏 settings：报错且 bundle/state 回滚官方。
	writeFile(t, settingsPath, "{ not json !!")
	desktopPath := filepath.Join(appDir, "out/vs/workbench/workbench.desktop.main.js")
	orig, _ := os.ReadFile(desktopPath)
	err := e.PatchGrokDesktop("th-x", DefaultBridgePort, "m")
	if err == nil || !strings.Contains(err.Error(), "settings.json") {
		t.Fatalf("损坏 settings 应明确报错: %v", err)
	}
	if now, _ := os.ReadFile(desktopPath); string(now) != string(orig) {
		t.Fatal("settings 失败应回滚 bundle")
	}
	if v, _ := readStateKey(t, dbPath, "cursorAuth/storedServerBackendUrl"); string(v) != "https://api2.cursor.sh" {
		t.Fatalf("settings 失败应回滚 state: %s", v)
	}
}

// 私有推理 TOML 写失败：明确报错并回滚，不静默。
func TestGrokPrivateInferenceFailureRollsBack(t *testing.T) {
	e := testEngine(t)
	dbPath, appDir := makeGrokFixture(t, e)
	// TOML 路径占成目录，写入必失败。
	if err := os.MkdirAll(e.grokPrivateInferencePath(), 0o755); err != nil {
		t.Fatal(err)
	}
	desktopPath := filepath.Join(appDir, "out/vs/workbench/workbench.desktop.main.js")
	orig, _ := os.ReadFile(desktopPath)
	err := e.PatchGrokDesktop("th-x", DefaultBridgePort, "m")
	if err == nil || !strings.Contains(err.Error(), "私有推理 TOML") {
		t.Fatalf("TOML 失败应明确报错: %v", err)
	}
	if now, _ := os.ReadFile(desktopPath); string(now) != string(orig) {
		t.Fatal("TOML 失败应回滚 bundle")
	}
	if v, _ := readStateKey(t, dbPath, "cursorAuth/storedServerBackendUrl"); string(v) != "https://api2.cursor.sh" {
		t.Fatalf("TOML 失败应回滚 state: %s", v)
	}
}

// 桥日志启动即创建（零请求也可查）且含 bridge-start 事件。
func TestBridgeLogCreatedOnStart(t *testing.T) {
	upstream := mockUpstream(t)
	defer upstream.Close()
	e := testEngine(t)
	logPath := filepath.Join(e.AppDir, "logs", "grok-bridge.jsonl")
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatal("启动前日志不应存在")
	}
	startTestBridge(t, e, upstream.URL)
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("桥启动后日志文件应已创建: %v", err)
	}
	if !strings.Contains(string(data), "bridge-start") {
		t.Fatalf("日志应含 bridge-start 事件: %s", data)
	}
	if strings.Contains(string(data), "sk-mock") || strings.Contains(string(data), "th-testtoken") {
		t.Fatalf("启动日志泄露凭据: %s", data)
	}
}

// 新旧名统一顺序：应用目录与状态库候选同为 Grok Build 在前，
// 且同名配对（不修错对象）。
func TestGrokInstallUnifiedOrder(t *testing.T) {
	for _, goos := range []string{"darwin", "windows", "linux"} {
		insts := grokInstallCandidates("/home/u", goos)
		if len(insts) != 2 || insts[0].Name != "Grok Build" || insts[1].Name != "Cursor" {
			t.Fatalf("%s 安装对象顺序应 Grok Build 在前: %+v", goos, insts)
		}
		for _, inst := range insts {
			if !strings.Contains(inst.DBPath, inst.Name) &&
				!(inst.Name == "Grok Build" && strings.Contains(inst.DBPath, "Grok Build")) {
				t.Fatalf("%s 状态库与安装名不配对: %+v", goos, inst)
			}
		}
		apps := grokAppDirCandidates("/home/u", goos)
		dbs := grokStateDBCandidates("/home/u", goos)
		if !strings.Contains(apps[0], "Grok Build") && goos != "linux" {
			t.Fatalf("%s 应用候选首个应为 Grok Build: %v", goos, apps)
		}
		if !strings.Contains(dbs[0], "Grok Build") {
			t.Fatalf("%s 状态库候选首个应为 Grok Build: %v", goos, dbs)
		}
	}
	// 启动二进制同名优先。
	name, _, env := grokLaunchCommand("darwin",
		"/Applications/Grok Build.app/Contents/Resources/app", 18969, "th-t", "/tmp/pi.toml", "3.36.4")
	if !strings.HasSuffix(name, filepath.Join("MacOS", "Grok Build")) {
		t.Fatalf("Grok Build 对象应先找同名二进制: %s", name)
	}
	if !strings.Contains(strings.Join(env, " "), "CURSOR_PRIVATE_INFERENCE_CONFIG=/tmp/pi.toml") {
		t.Fatalf("启动 env 应含私有推理指路: %v", env)
	}
}

// 客户端更新覆盖修补后自愈：bundle 回官方、manifest 在、客户端
// 未运行 → Heal 重跑修补恢复严格已修补。
func TestGrokSelfHealAfterClientUpdate(t *testing.T) {
	e := testEngine(t)
	_, appDir := makeGrokFixture(t, e)
	if err := e.PatchGrokDesktop("th-testtoken", DefaultBridgePort, "gpt-x"); err != nil {
		t.Fatal(err)
	}
	// 模拟客户端更新：双 workbench 回官方 + 校验和回官方。
	for _, rel := range grokWorkbenchFiles {
		writeFile(t, filepath.Join(appDir, filepath.FromSlash(rel)),
			`var backend="https://api2.cursor.sh";class A{readStored(){return x.localMode?!0:y}}`)
	}
	productPath := filepath.Join(appDir, "product.json")
	var product map[string]any
	raw, _ := os.ReadFile(productPath)
	_ = json.Unmarshal(raw, &product)
	for _, rel := range grokWorkbenchFiles {
		data, _ := os.ReadFile(filepath.Join(appDir, filepath.FromSlash(rel)))
		product["checksums"].(map[string]any)[strings.TrimPrefix(rel, "out/")] = vscodeChecksum(data)
	}
	product["version"] = "3.37.0"
	data, _ := json.MarshalIndent(product, "", "  ")
	writeFile(t, productPath, string(data))
	if e.GrokDesktopStatus().Patched {
		t.Fatal("更新覆盖后不应报已修补")
	}
	s, _ := e.LoadSettings()
	s.BridgeToken = "th-testtoken"
	s.Model = "gpt-x"
	if !e.HealGrokDesktopIfNeeded(s) {
		t.Fatal("自愈应重跑修补")
	}
	if st := e.GrokDesktopStatus(); !st.Patched {
		t.Fatalf("自愈后应严格已修补: %+v", st)
	}
	// 已修补时不重复自愈；手动关桥时不自愈。
	if e.HealGrokDesktopIfNeeded(s) {
		t.Fatal("已修补不应重复自愈")
	}
	off := false
	s.BridgeEnabled = &off
	for _, rel := range grokWorkbenchFiles {
		writeFile(t, filepath.Join(appDir, filepath.FromSlash(rel)),
			`var backend="https://api2.cursor.sh";class A{readStored(){return x.localMode?!0:y}}`)
	}
	if e.HealGrokDesktopIfNeeded(s) {
		t.Fatal("桥手动关闭时不应自愈")
	}
}

// 域名全集：api/api3/api4/api5/agent/origin/repo42 全部替换，
// livePreviewUrl loopback 示例不算已接管。
func TestGrokAllOfficialDomainsPatched(t *testing.T) {
	in := []byte(strings.Join([]string{
		`a="https://api.cursor.sh"`, `b="https://api3.cursor.sh"`,
		`c="https://api4.cursor.sh"`, `d="https://api5.cursor.sh"`,
		`e="https://agent.api5.cursor.sh"`, `f="https://agentn.api5.cursor.sh"`,
		`g="https://api.cursor.com"`, `h="https://api.origin.cursor.com"`,
		`i="https://api.origin-staging.cursor.com"`, `j="https://repo42.cursor.sh"`,
		`k="https://agentx-gcpp-1.cursor.sh"`, `l="https://marketplace.cursor.sh"`,
	}, ";"))
	out, _ := patchGrokBackendAddress(in, DefaultBridgePort)
	if grokOfficialResidual.Match(out) {
		t.Fatalf("域名全集替换后仍有残留: %s", out)
	}
	if !strings.Contains(string(out), "marketplace.cursor.sh") {
		t.Fatalf("非后端子域不应替换: %s", out)
	}
	if grokHasLocalBackend([]byte(`livePreviewUrl:"http://127.0.0.1:18969/preview"`), DefaultBridgePort) {
		t.Fatal("livePreviewUrl 示例不算已接管后端")
	}
}

// state 路由：cursorCreds 全字段 + serverConfig 指向本地，还原逐字。
func TestGrokStateRoutesPatchAndRestore(t *testing.T) {
	e := testEngine(t)
	dbPath, _ := makeGrokFixture(t, e)
	origUser, _ := readStateKey(t, dbPath, grokApplicationUserKey)
	origCfg, _ := readStateKey(t, dbPath, grokServerConfigKey)
	if err := e.PatchGrokDesktop("th-x", DefaultBridgePort, "m"); err != nil {
		t.Fatal(err)
	}
	user, _ := readStateKey(t, dbPath, grokApplicationUserKey)
	if present, patched := grokApplicationUserRoutesState(string(user), "http://127.0.0.1:18969"); !present || !patched {
		t.Fatalf("cursorCreds 路由未全部指向本地: %s", user)
	}
	if !strings.Contains(string(user), `"other":1`) {
		t.Fatalf("applicationUser 无关字段被破坏: %s", user)
	}
	cfg, _ := readStateKey(t, dbPath, grokServerConfigKey)
	if strings.Contains(string(cfg), "cursor.sh") || !strings.Contains(string(cfg), "127.0.0.1:18969") {
		t.Fatalf("serverConfig 未指向本地: %s", cfg)
	}
	if st := e.GrokDesktopStatus(); !st.Patched {
		t.Fatalf("全组合应严格已修补: %+v", st)
	}
	if err := e.RestoreGrokDesktop(); err != nil {
		t.Fatal(err)
	}
	if v, _ := readStateKey(t, dbPath, grokApplicationUserKey); string(v) != string(origUser) {
		t.Fatalf("applicationUser 未逐字还原: %s", v)
	}
	if v, _ := readStateKey(t, dbPath, grokServerConfigKey); string(v) != string(origCfg) {
		t.Fatalf("serverConfig 未逐字还原: %s", v)
	}
}

// 门控：engine/daemon/workbench 强制开启，还原逐字；形态未识别报错。
func TestGrokGatePatchAndRestore(t *testing.T) {
	e := testEngine(t)
	_, appDir := makeGrokFixture(t, e)
	enginePath := filepath.Join(appDir, filepath.FromSlash(grokEngineRel))
	daemonPath := filepath.Join(appDir, filepath.FromSlash(grokDaemonRel))
	origEngine, _ := os.ReadFile(enginePath)
	origDaemon, _ := os.ReadFile(daemonPath)
	if err := e.PatchGrokDesktop("th-x", DefaultBridgePort, "m"); err != nil {
		t.Fatal(err)
	}
	engine, _ := os.ReadFile(enginePath)
	for _, want := range []string{`return "forced"`, `v="forced"`, `"enabled"`, `{kind:"full"}`} {
		if !strings.Contains(string(engine), want) {
			t.Fatalf("engine 门控缺少 %q: %s", want, engine)
		}
	}
	daemon, _ := os.ReadFile(daemonPath)
	if !strings.Contains(string(daemon), `readTeamEnablement:async()=>"enabled"`) ||
		!strings.Contains(string(daemon), `usageUuid:"token-helper-"`) {
		t.Fatalf("daemon 门控未强制: %s", daemon)
	}
	desktop, _ := os.ReadFile(filepath.Join(appDir, "out/vs/workbench/workbench.desktop.main.js"))
	if !strings.Contains(string(desktop), "readStored(){return!0}") {
		t.Fatalf("workbench 私有推理开关未强制: %s", desktop)
	}
	if err := e.RestoreGrokDesktop(); err != nil {
		t.Fatal(err)
	}
	if v, _ := os.ReadFile(enginePath); string(v) != string(origEngine) {
		t.Fatal("engine 未逐字还原")
	}
	if v, _ := os.ReadFile(daemonPath); string(v) != string(origDaemon) {
		t.Fatal("daemon 未逐字还原")
	}

	// 形态未识别（未知构建）明确报错，不报部分成功。
	writeFile(t, enginePath, `function unknown(){}`)
	if err := e.PatchGrokDesktop("th-x", DefaultBridgePort, "m"); err == nil ||
		!strings.Contains(err.Error(), "门控形态未识别") {
		t.Fatalf("未知门控形态应报错: %v", err)
	}
}

// 桥端点面：模型目录 proto 字段、unary 端点、BidiAppend+RunSSE。
func TestBridgeEndpointSurface(t *testing.T) {
	upstream := mockUpstream(t)
	defer upstream.Close()
	e := testEngine(t)
	st := startTestBridge(t, e, upstream.URL)
	base := st.BaseURL[:len(st.BaseURL)-len("/v1")]
	post := func(path, ct string, body []byte, auth string) (int, string, []byte) {
		req, _ := http.NewRequest("POST", base+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", ct)
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), data
	}

	// AvailableModels 裸 proto：含模型名与 namedModelSectionIndex 字段 38。
	code, ct, data := post("/aiserver.v1.AiService/AvailableModels", "application/proto", nil, "")
	if code != 200 || ct != "application/proto" || !bytes.Contains(data, []byte("gpt-x")) {
		t.Fatalf("AvailableModels proto 异常: %d %s %q", code, ct, data)
	}
	fields, err := decodeProto(data)
	if err != nil {
		t.Fatal(err)
	}
	has38 := false
	for _, f := range fields {
		if f.Num == 2 {
			inner, _ := decodeProto(f.Bytes)
			for _, in := range inner {
				if in.Num == 38 {
					has38 = true
				}
			}
		}
	}
	if !has38 {
		t.Fatal("AvailableModel 缺 namedModelSectionIndex(38)，选择器不展示")
	}
	// GetUsableModels JSON + GetDefaultModel + server config + stripe。
	if code, _, data = post("/agent.v1.AgentService/GetUsableModels", "application/json", []byte("{}"), ""); code != 200 || !bytes.Contains(data, []byte("gpt-x")) {
		t.Fatalf("GetUsableModels 异常: %d %s", code, data)
	}
	if code, _, data = post("/aiserver.v1.AiService/GetDefaultModel", "application/json", []byte("{}"), ""); code != 200 || !bytes.Contains(data, []byte("gpt-x")) {
		t.Fatalf("GetDefaultModel 异常: %d %s", code, data)
	}
	for _, path := range []string{
		"/aiserver.v1.AiService/GetServerConfig",
		"/aiserver.v1.NetworkService/IsConnected",
		"/aiserver.v1.DashboardService/GetMe",
		"/auth/stripe_profile",
	} {
		if code, _, _ = post(path, "application/json", []byte("{}"), ""); code != 200 {
			t.Fatalf("%s 应本地应答 200，实际 %d", path, code)
		}
	}

	// BidiAppend 存提示 -> RunSSE 取会话流式回帧（含 heartbeat/文本）。
	bidi := encodeProto([]protoField{
		protoNested(2, []protoField{protoString(1, "req-1")}),
		{Num: 4, Wire: 2, Bytes: encodeProto([]protoField{
			protoNested(1, []protoField{protoString(1, "ping please")}),
		})},
	})
	if code, _, _ = post("/aiserver.v1.BidiService/BidiAppend", "application/proto", bidi, ""); code != 200 {
		t.Fatalf("BidiAppend 异常: %d", code)
	}
	runReq := encodeProto([]protoField{protoNested(2, []protoField{protoString(1, "req-1")})})
	code, _, data = post("/agent.v1.AgentService/RunSSE", "application/connect+proto", runReq,
		localAccountToken("th-testtoken", "access"))
	if code != 200 || !bytes.Contains(data, []byte("pong")) {
		t.Fatalf("RunSSE 应流式回上游文本: %d %q", code, data)
	}
}
