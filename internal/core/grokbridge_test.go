// Tests for the Grok Build local bridge, desktop patch/restore and state machine.
package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/http2"
)

// makeGrokFixture 建副本 state.vscdb + 假安装目录 + settings.json。
func makeGrokFixture(t *testing.T, e *Engine) (dbPath, appDir string) {
	t.Helper()
	home := e.HomeDir
	userDir := filepath.Join(home, "Library", "Application Support", "Cursor", "User")
	dbPath = filepath.Join(userDir, "globalStorage", "state.vscdb")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE ItemTable (key TEXT PRIMARY KEY, value BLOB)`); err != nil {
		t.Fatal(err)
	}
	// 真实库中账号键是 TEXT 存储类；以 string 种子（旧版以 []byte
	// 写入变成 blob 是真机 storage 损坏根因，单测必须覆盖类型）。
	seed := map[string]any{
		"cursorAuth/storedServerBackendUrl": "https://api2.cursor.sh",
		grokApplicationUserKey:              `{"cursorCreds":{"backendUrl":"https://api2.cursor.sh","telemBackendUrl":"https://api3.cursor.sh","agentBackendUrlPrivacy":{"default":"https://agent.api5.cursor.sh"}},"other":1}`,
		grokServerConfigKey:                 `{"backend":"https://api2.cursor.sh","telem":"https://api3.cursor.sh"}`,
		"cursorAuth/accessToken":            "REAL-LOGIN-TOKEN",
		"cursorAuth/stripeMembershipType":   "free",
		"composer.composerData":             `{"allComposers":[]}`,
		"blob.key":                          []byte{0x00, 0xff, 0x01},
		// refreshToken / stripeMembershipAuthId / cachedEmail 等故意缺失
	}
	for k, v := range seed {
		if _, err := db.Exec(`INSERT INTO ItemTable(key,value) VALUES(?,?)`, k, v); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	writeFile(t, filepath.Join(userDir, "settings.json"), "{\n  \"editor.fontSize\": 14\n}\n")

	appDir = filepath.Join(home, "Applications", "Cursor.app", "Contents", "Resources", "app")
	workbench := filepath.Join(appDir, "out", "vs", "workbench")
	if err := os.MkdirAll(workbench, 0o755); err != nil {
		t.Fatal(err)
	}
	desktopJS := `var backend="https://api2.cursor.sh";var other="https://api3.cursor.sh";var agent="https://agentn.api5.cursor.sh";class A{readStored(){return x.localMode?!0:y}}`
	glassJS := `fetch("https://api2.cursor.sh");class B{readStored(){return x.localMode?!0:y}}`
	writeFile(t, filepath.Join(workbench, "workbench.desktop.main.js"), desktopJS)
	writeFile(t, filepath.Join(workbench, "workbench.glass.main.js"), glassJS)
	product := map[string]any{
		"nameShort": "Cursor", "version": "3.36.4",
		"checksums": map[string]any{
			"vs/workbench/workbench.desktop.main.js": vscodeChecksum([]byte(desktopJS)),
			"vs/workbench/workbench.glass.main.js":   vscodeChecksum([]byte(glassJS)),
		},
	}
	data, _ := json.MarshalIndent(product, "", "  ")
	writeFile(t, filepath.Join(appDir, "product.json"), string(data)+"\n")

	// 3.34+ 门控文件（engine/daemon）官方形态。
	enginePath := filepath.Join(appDir, filepath.FromSlash(grokEngineRel))
	if err := os.MkdirAll(filepath.Dir(enginePath), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, enginePath, `function f(a){return a===void 0?"none":a.privateInference?"forced":a.privateInferenceSwitch===!0?"can-switch":"none"}function g(){};t=new Set,v="unknown",s=!0,;a=()=>e===null?"disabled":x;function h(o){let{membership:m,arms:r}=o;return m===null?{kind:"full"}:m.type==="express"?{kind:"restricted"}:m.type!=="free"||m.teamMember!==!1?{kind:"full"}:{kind:"locked",model:r.serverLock??k(r.known?r.lockedModelVariant:null)}}`)
	daemonPath := filepath.Join(appDir, filepath.FromSlash(grokDaemonRel))
	if err := os.MkdirAll(filepath.Dir(daemonPath), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, daemonPath, `let routing={readTeamEnablement:async()=>team,enrollmentUndecided:false};class D{async admitRun(identity2,request4,signal,{headers}={}){return signal?.throwIfAborted(),await this.call(identity2,void 0,options=>this.client.admitRun(request4,headers===void 0?options:{...options,headers}),{abortInFlight:false, fenceAfterResponse:false})}}`)

	e.GrokStateDBPath = dbPath
	e.GrokAppDir = appDir
	e.GrokProcessCheck = func() bool { return false }
	return dbPath, appDir
}

func readStateType(t *testing.T, dbPath, key string) string {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var typ string
	if err := db.QueryRow(`SELECT typeof(value) FROM ItemTable WHERE key=?`, key).Scan(&typ); err != nil {
		t.Fatal(err)
	}
	return typ
}

func readStateKey(t *testing.T, dbPath, key string) ([]byte, bool) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v []byte
	err = db.QueryRow(`SELECT value FROM ItemTable WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return nil, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return v, true
}

func TestGrokPatchAndRestoreVerbatim(t *testing.T) {
	e := testEngine(t)
	dbPath, appDir := makeGrokFixture(t, e)
	desktopPath := filepath.Join(appDir, "out/vs/workbench/workbench.desktop.main.js")
	origJS, _ := os.ReadFile(desktopPath)
	origProduct, _ := os.ReadFile(filepath.Join(appDir, "product.json"))
	settingsPath := grokUserSettingsPath(dbPath)

	if err := e.PatchGrokDesktop("th-testtoken", DefaultBridgePort, "gpt-x"); err != nil {
		t.Fatal(err)
	}
	// state 键组合
	if v, _ := readStateKey(t, dbPath, "cursorAuth/storedServerBackendUrl"); string(v) != "http://127.0.0.1:18969" {
		t.Fatalf("backend 键未指向本地桥: %s", v)
	}
	if v, _ := readStateKey(t, dbPath, "cursorAuth/accessToken"); !validLocalAccountToken(string(v), "th-testtoken") {
		t.Fatalf("本地令牌校验失败: %s", v)
	}
	for _, k := range grokPatchKeys {
		if typ := readStateType(t, dbPath, k); typ != "text" {
			t.Fatalf("修补键 %s 存储类型应为 text，实际 %s（blob 会让客户端 storage 初始化失败）", k, typ)
		}
	}
	if v, _ := readStateKey(t, dbPath, "cursorAuth/stripeMembershipType"); string(v) != "ultra" {
		t.Fatalf("会员键: %s", v)
	}
	if v, ok := readStateKey(t, dbPath, "composer.composerData"); !ok || string(v) != `{"allComposers":[]}` {
		t.Fatal("无关键被改动")
	}
	// bundle JS + product.json 校验和
	js, _ := os.ReadFile(desktopPath)
	if strings.Contains(string(js), "api2.cursor.sh") || !strings.Contains(string(js), "http://127.0.0.1:18969") {
		t.Fatalf("workbench 未修补: %s", js)
	}
	var product map[string]any
	raw, _ := os.ReadFile(filepath.Join(appDir, "product.json"))
	_ = json.Unmarshal(raw, &product)
	sums := product["checksums"].(map[string]any)
	if sums["vs/workbench/workbench.desktop.main.js"] != vscodeChecksum(js) {
		t.Fatal("product.json 校验和未同步")
	}
	// settings.json
	m, err := readJSONMap(settingsPath)
	if err != nil || m["cursor.general.disableHttp2"] != true || m["http.proxySupport"] != "on" || m["editor.fontSize"] == nil {
		t.Fatalf("settings 修补异常: %v %v", m, err)
	}
	// 私有推理 TOML
	if _, err := os.Stat(e.grokPrivateInferencePath()); err != nil {
		t.Fatal("私有推理 TOML 未写")
	}
	// 重复修补幂等（不覆盖首次快照）
	if err := e.PatchGrokDesktop("th-testtoken", DefaultBridgePort, "gpt-x"); err != nil {
		t.Fatal(err)
	}

	// 一键还原逐字
	if err := e.RestoreGrokDesktop(); err != nil {
		t.Fatal(err)
	}
	if v, _ := readStateKey(t, dbPath, "cursorAuth/storedServerBackendUrl"); string(v) != "https://api2.cursor.sh" {
		t.Fatalf("backend 未还原官方: %s", v)
	}
	if typ := readStateType(t, dbPath, "cursorAuth/accessToken"); typ != "text" {
		t.Fatalf("还原后 accessToken 类型应为 text，实际 %s", typ)
	}
	if v, _ := readStateKey(t, dbPath, "cursorAuth/accessToken"); string(v) != "REAL-LOGIN-TOKEN" {
		t.Fatalf("真实令牌未逐字还原: %s", v)
	}
	if v, _ := readStateKey(t, dbPath, "cursorAuth/stripeMembershipType"); string(v) != "free" {
		t.Fatalf("会员键未还原: %s", v)
	}
	for _, k := range []string{"cursorAuth/refreshToken", "cursorAuth/stripeMembershipAuthId", "cursorAuth/cachedEmail", "cursorAuth/stripeSubscriptionStatus", "cursorAuth/cachedSignUpType"} {
		if _, ok := readStateKey(t, dbPath, k); ok {
			t.Fatalf("原本缺失的键 %s 还原后应删除", k)
		}
	}
	if v, ok := readStateKey(t, dbPath, "blob.key"); !ok || !bytes.Equal(v, []byte{0x00, 0xff, 0x01}) {
		t.Fatal("blob 键被改动")
	}
	if js2, _ := os.ReadFile(desktopPath); !bytes.Equal(js2, origJS) {
		t.Fatal("workbench JS 未逐字还原")
	}
	if p2, _ := os.ReadFile(filepath.Join(appDir, "product.json")); !bytes.Equal(p2, origProduct) {
		t.Fatal("product.json 未逐字还原")
	}
	m, _ = readJSONMap(settingsPath)
	if _, ok := m["cursor.general.disableHttp2"]; ok || m["editor.fontSize"] == nil {
		t.Fatalf("settings 未还原: %v", m)
	}
	if _, err := os.Stat(e.grokPrivateInferencePath()); !os.IsNotExist(err) {
		t.Fatal("私有推理 TOML 应删除")
	}
}

func TestGrokPatchAutoQuitsAndRelaunchesClient(t *testing.T) {
	e := testEngine(t)
	makeGrokFixture(t, e)
	running := true
	launched := 0
	e.GrokProcessCheck = func() bool { return running }
	e.GrokQuitOverride = func() error { running = false; return nil }
	e.GrokLaunchOverride = func() { launched++; running = true }
	if err := e.PatchGrokDesktop("th-x", DefaultBridgePort, "m"); err != nil {
		t.Fatalf("运行中应自动退出后修补: %v", err)
	}
	if launched != 1 {
		t.Fatalf("修补后应自动重开，launched=%d", launched)
	}
	if err := e.RestoreGrokDesktop(); err != nil {
		t.Fatalf("运行中应自动退出后还原: %v", err)
	}
	if launched != 2 {
		t.Fatalf("还原后应自动重开，launched=%d", launched)
	}
}

func TestGrokRestoreWithoutSnapshotRemovesInjection(t *testing.T) {
	// 用户真机现状：只改了 backend 键被拦截、无快照。还原应解除拦截。
	e := testEngine(t)
	dbPath, _ := makeGrokFixture(t, e)
	db, _ := sql.Open("sqlite", dbPath)
	_, _ = db.Exec(`UPDATE ItemTable SET value='http://127.0.0.1:8969' WHERE key='cursorAuth/storedServerBackendUrl'`)
	db.Close()
	if err := e.RestoreGrokDesktop(); err != nil {
		t.Fatal(err)
	}
	if v, _ := readStateKey(t, dbPath, "cursorAuth/storedServerBackendUrl"); string(v) != "https://api2.cursor.sh" {
		t.Fatalf("无快照还原未回官方: %s", v)
	}
}

func TestConnectFrameAndProtoRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	msg := encodeProto([]protoField{
		protoString(1, "hello"),
		{Num: 2, Wire: 0, Varint: 300},
		protoNested(3, []protoField{protoString(1, "nested")}),
	})
	if err := writeConnectFrame(&buf, connectFrame{Payload: msg}); err != nil {
		t.Fatal(err)
	}
	if err := writeConnectFrame(&buf, connectFrame{Flags: connectFlagEndStream, Payload: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	f1, err := readConnectFrame(&buf)
	if err != nil || !bytes.Equal(f1.Payload, msg) {
		t.Fatalf("帧往返失败: %v", err)
	}
	fields, err := decodeProto(f1.Payload)
	if err != nil || len(fields) != 3 || string(fields[0].Bytes) != "hello" || fields[1].Varint != 300 {
		t.Fatalf("proto 解码失败: %+v %v", fields, err)
	}
	if re := encodeProto(fields); !bytes.Equal(re, msg) {
		t.Fatal("proto 重编码不逐字一致")
	}
	f2, _ := readConnectFrame(&buf)
	if f2.Flags&connectFlagEndStream == 0 {
		t.Fatal("end-stream flag 丢失")
	}
}

func mockUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-mock" {
			t.Errorf("上游应收到真实 Key")
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "ping") {
			t.Errorf("上游未收到提示文本: %s", body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"pong \"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"c1\",\"function\":{\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"a.go\\\"}\"}}]}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
}

func startTestBridge(t *testing.T, e *Engine, upstream string) *BridgeStatus {
	t.Helper()
	// 测试用随机高位端口避免与本机 18969 冲突；生产固定 18969。
	for port := 18969; port < 19069; port++ {
		st, err := e.StartBridge(BridgeConfig{
			BaseURL: upstream, APIKey: "sk-mock", Model: "gpt-x",
			Models: []string{"gpt-x", "claude-y"}, Token: "th-testtoken", Port: port,
		})
		if err == nil {
			t.Cleanup(func() { e.StopBridge() })
			return st
		}
	}
	t.Fatal("无法启动测试桥")
	return nil
}

func TestBridgeGetMeModelsAndRun(t *testing.T) {
	upstream := mockUpstream(t)
	defer upstream.Close()
	e := testEngine(t)
	st := startTestBridge(t, e, upstream.URL)
	base := fmt.Sprintf("http://127.0.0.1:%d", st.Port)
	client := &http.Client{Transport: &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}}

	post := func(path string, body []byte, auth string) (int, []connectFrame) {
		req, _ := http.NewRequest("POST", base+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/connect+proto")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var frames []connectFrame
		for {
			f, err := readConnectFrame(resp.Body)
			if err != nil {
				break
			}
			frames = append(frames, f)
			if f.Flags&connectFlagEndStream != 0 {
				break
			}
		}
		return resp.StatusCode, frames
	}
	frameBody := func(payload []byte) []byte {
		var buf bytes.Buffer
		_ = writeConnectFrame(&buf, connectFrame{Payload: payload})
		_ = writeConnectFrame(&buf, connectFrame{Flags: connectFlagEndStream, Payload: []byte("{}")})
		return buf.Bytes()
	}

	// GetMe：可用账号状态
	code, frames := post("/aiserver.v1.DashboardService/GetMe", frameBody(encodeProto(nil)), "")
	if code != 200 || len(frames) < 1 || !strings.Contains(string(frames[0].Payload), "local-user") {
		t.Fatalf("GetMe 异常: %d %+v", code, frames)
	}
	// AvailableModels：注入用户模型
	code, frames = post("/aiserver.v1.AiService/AvailableModels", frameBody(encodeProto(nil)), "")
	if code != 200 || !strings.Contains(string(frames[0].Payload), "gpt-x") || !strings.Contains(string(frames[0].Payload), "claude-y") {
		t.Fatalf("AvailableModels 异常: %d %s", code, frames[0].Payload)
	}
	// Run 未授权拒绝（消耗额度端点强制实例令牌）
	prompt := encodeProto([]protoField{protoNested(1, []protoField{protoString(1, "ping please")})})
	code, _ = post("/agent.v1.AgentService/Run", frameBody(prompt), "wrong")
	if code != http.StatusUnauthorized {
		t.Fatalf("Run 未授权应 401: %d", code)
	}
	// Run 本地令牌：流式文本+推理+工具调用翻译
	code, frames = post("/agent.v1.AgentService/Run", frameBody(prompt), localAccountToken("th-testtoken", "access"))
	if code != 200 {
		t.Fatalf("Run 状态: %d", code)
	}
	joined := ""
	for _, f := range frames {
		joined += string(f.Payload)
	}
	for _, want := range []string{"pong", "thinking", "read_file"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Run 回帧缺少 %q: %q", want, joined)
		}
	}
	// 未知 Connect 端点：空流不硬失败 + 脱敏日志
	code, _ = post("/aiserver.v1.SomeService/Whatever", frameBody(encodeProto(nil)), "sk-should-not-log")
	if code != 200 {
		t.Fatalf("未知端点应空流 200: %d", code)
	}
	logData, err := os.ReadFile(filepath.Join(e.AppDir, "logs", "grok-bridge.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(logData), "sk-mock") || strings.Contains(string(logData), "th-testtoken") ||
		strings.Contains(string(logData), "sk-should-not-log") {
		t.Fatalf("日志泄露凭据: %s", logData)
	}
	if !strings.Contains(string(logData), "unknown-endpoint") {
		t.Fatal("未知端点未记录日志")
	}
}

func TestBridgeEnabledStateMachine(t *testing.T) {
	upstream := mockUpstream(t)
	defer upstream.Close()
	e := testEngine(t)
	dbPath, _ := makeGrokFixture(t, e)

	// 默认开启：无设置文件时 BridgeEnabledOrDefault=true
	s, _ := e.LoadSettings()
	if !s.BridgeEnabledOrDefault() {
		t.Fatal("桥应默认开启")
	}
	// 未配置节点/Key 时 AutoStart 静默不启动
	if st, err := e.AutoStartBridge(); st != nil || err != nil {
		t.Fatalf("未配置不应自启: %+v %v", st, err)
	}
	// 保存配置后 AutoStart 启动（固定端口可能被占则跳过断言）
	s.BaseURL, s.APIKey, s.Model = upstream.URL, "sk-mock", "gpt-x"
	if err := e.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	st, err := e.AutoStartBridge()
	if err != nil {
		t.Skipf("固定端口被占，跳过自启断言: %v", err)
	}
	if st == nil || !st.Running || st.Port != DefaultBridgePort {
		t.Fatalf("自启异常: %+v", st)
	}
	// 一键配置修补桌面
	if _, warning, err := e.ConfigureGrokBridge(upstream.URL, "sk-mock", "gpt-x"); err != nil || warning != "" {
		t.Fatalf("Configure 异常: %q %v", warning, err)
	}
	if v, _ := readStateKey(t, dbPath, "cursorAuth/storedServerBackendUrl"); string(v) != "http://127.0.0.1:18969" {
		t.Fatalf("修补后 backend: %s", v)
	}
	// 手动关：还原官方 + 停桥 + 持久化
	st, err = e.SetGrokBridgeEnabled(false)
	if err != nil || st.Running {
		t.Fatalf("手动关异常: %+v %v", st, err)
	}
	if v, _ := readStateKey(t, dbPath, "cursorAuth/storedServerBackendUrl"); string(v) != "https://api2.cursor.sh" {
		t.Fatalf("关闭后应还原官方: %s", v)
	}
	s, _ = e.LoadSettings()
	if s.BridgeEnabledOrDefault() {
		t.Fatal("关闭状态未持久化")
	}
	// 关后 AutoStart 不启动
	if st, err := e.AutoStartBridge(); st != nil || err != nil {
		t.Fatalf("手动关后不应自启: %+v %v", st, err)
	}
	// 再开启：启动 + 修补
	st, err = e.SetGrokBridgeEnabled(true)
	if err != nil || !st.Running {
		t.Fatalf("再开启异常: %+v %v", st, err)
	}
	defer e.StopBridge()
	if v, _ := readStateKey(t, dbPath, "cursorAuth/storedServerBackendUrl"); string(v) != "http://127.0.0.1:18969" {
		t.Fatalf("再开启后 backend: %s", v)
	}
	// 客户端运行中手动关：自动退出客户端后还原并重开
	running := true
	e.GrokProcessCheck = func() bool { return running }
	e.GrokQuitOverride = func() error { running = false; return nil }
	e.GrokLaunchOverride = func() { running = true }
	if _, err := e.SetGrokBridgeEnabled(false); err != nil {
		t.Fatalf("运行中关闭应自动退出后还原: %v", err)
	}
	e.GrokProcessCheck = func() bool { return false }
	_ = e.RestoreGrokDesktop()
}

func TestGrokStrategyAndLaunchCommand(t *testing.T) {
	if !strings.Contains(grokStrategy("3.36.4"), "private-inference") {
		t.Fatal("3.34+ 策略应含私有推理")
	}
	if !strings.Contains(grokStrategy("3.31.15"), "launch-flag") {
		t.Fatal("≤3.31 策略应含启动参数")
	}
	_, args, env := grokLaunchCommand("darwin", "/Applications/Cursor.app/Contents/Resources/app",
		18969, "th-t", "/tmp/pi.toml", "3.31.15")
	if len(args) != 2 || args[0] != "--test-backend-url" {
		t.Fatalf("旧版应带启动参数: %v", args)
	}
	joined := strings.Join(env, " ")
	if !strings.Contains(joined, "MOLTEN_GLASS_BACKEND_URL=http://127.0.0.1:18969") ||
		!strings.Contains(joined, "CURSOR_PRIVATE_INFERENCE_CONFIG=/tmp/pi.toml") {
		t.Fatalf("启动环境异常: %s", joined)
	}
	_, args, _ = grokLaunchCommand("darwin", "/Applications/Cursor.app/Contents/Resources/app",
		18969, "th-t", "", "3.36.4")
	if len(args) != 0 {
		t.Fatalf("3.34+ 不应带已被忽略的启动参数: %v", args)
	}
}

func TestProcessListHasGrok(t *testing.T) {
	if !processListHasGrok("/Applications/Cursor.app/Contents/MacOS/Cursor\n/usr/bin/zsh\n") {
		t.Fatal("应识别 Cursor 主进程")
	}
	if !processListHasGrok("\"Cursor.exe\",\"1234\"\n\"chrome.exe\",\"5\"\n") {
		t.Fatal("应识别 tasklist Cursor.exe")
	}
	if processListHasGrok("/usr/bin/zsh\ntoken-helper\n") {
		t.Fatal("不应误报")
	}
}

func TestSanitizeBridgeLog(t *testing.T) {
	in := "Authorization: Bearer abc.def sk-1234567890abcdef th-0123456789abcdef0123 key=sk-mock"
	out := sanitizeBridgeLog(in, "sk-mock")
	for _, leak := range []string{"abc.def", "sk-1234567890abcdef", "th-0123456789abcdef0123", "sk-mock"} {
		if strings.Contains(out, leak) {
			t.Fatalf("脱敏失败 %q: %s", leak, out)
		}
	}
}

func TestToolKeyResolveFallbackAndStorage(t *testing.T) {
	e := testEngine(t)
	s, _ := e.LoadSettings()
	if got := s.ResolveToolKey(ToolClaude, "sk-generic"); got != "sk-generic" {
		t.Fatalf("无专属应回退通用: %s", got)
	}
	if err := e.SaveToolKey(ToolClaude, "sk-claude-own-1234"); err != nil {
		t.Fatal(err)
	}
	s, _ = e.LoadSettings()
	if got := s.ResolveToolKey(ToolClaude, "sk-generic"); got != "sk-claude-own-1234" {
		t.Fatalf("专属应优先: %s", got)
	}
	if got := s.ResolveToolKey(ToolCodex, "sk-generic"); got != "sk-generic" {
		t.Fatalf("其他工具应回退通用: %s", got)
	}
	if masked := s.ToolKeysMasked[string(ToolClaude)]; masked != "sk-c••••1234" {
		t.Fatalf("脱敏展示异常: %s", masked)
	}
	// settings.json 不含明文专属 Key
	if err := e.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(e.AppDir, "settings.json"))
	if strings.Contains(string(raw), "sk-claude-own") {
		t.Fatal("settings.json 泄露专属 Key 明文")
	}
	// 清除后回退通用
	if err := e.SaveToolKey(ToolClaude, ""); err != nil {
		t.Fatal(err)
	}
	s, _ = e.LoadSettings()
	if got := s.ResolveToolKey(ToolClaude, "sk-generic"); got != "sk-generic" {
		t.Fatalf("清除后应回退通用: %s", got)
	}
	if err := e.SaveToolKey(ToolID("nope"), "x"); err == nil {
		t.Fatal("未知工具应报错")
	}
}

func TestClaudeDesktopDirectWriteAndRestore(t *testing.T) {
	e := testEngine(t)
	e.ClaudeDesktopDir = filepath.Join(e.HomeDir, "AppSupport")
	mainConfig := filepath.Join(e.ClaudeDesktopDir, "Claude", "claude_desktop_config.json")
	writeFile(t, mainConfig, "{\n  \"mcpServers\": {\"x\": {\"command\": \"y\"}}\n}\n")

	// 角色模型直连节点
	if _, err := e.Apply(ApplyRequest{Tool: ToolClaudeDesktop, BaseURL: "https://ai.example.com", APIKey: "sk-real", Model: "claude-sonnet-4-5"}); err != nil {
		t.Fatal(err)
	}
	profile, err := readJSONMap(e.claudeDesktopProfilePath())
	if err != nil {
		t.Fatal(err)
	}
	if profile["inferenceProvider"] != "gateway" || profile["inferenceGatewayBaseUrl"] != "https://ai.example.com" ||
		profile["inferenceGatewayApiKey"] != "sk-real" || profile["inferenceGatewayAuthScheme"] != "bearer" {
		t.Fatalf("3P profile 异常: %v", profile)
	}
	meta, _ := readJSONMap(filepath.Join(e.ClaudeDesktopDir, "Claude-3p", "configLibrary", "_meta.json"))
	if meta["appliedId"] != claudeDesktopProfileID {
		t.Fatalf("_meta appliedId 异常: %v", meta)
	}
	for _, p := range []string{mainConfig, e.claudeDesktopConfigPath()} {
		m, _ := readJSONMap(p)
		if m["deploymentMode"] != "3p" {
			t.Fatalf("%s deploymentMode 未写 3p: %v", p, m)
		}
	}
	if m, _ := readJSONMap(mainConfig); m["mcpServers"] == nil {
		t.Fatal("主配置 mcpServers 被破坏")
	}
	// 探测摘要
	for _, st := range e.Detect() {
		if st.ID == ToolClaudeDesktop && (!st.Configured || st.CurrentModel != "claude-sonnet-4-5") {
			t.Fatalf("摘要异常: %+v", st)
		}
	}
	// 恢复逐字：主配置回原样，3P 文件删除
	if _, err := e.Restore(ToolClaudeDesktop); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(mainConfig)
	if !strings.Contains(string(raw), "mcpServers") || strings.Contains(string(raw), "deploymentMode") {
		t.Fatalf("主配置未还原: %s", raw)
	}
	for _, p := range []string{e.claudeDesktopConfigPath(), e.claudeDesktopProfilePath(),
		filepath.Join(e.ClaudeDesktopDir, "Claude-3p", "configLibrary", "_meta.json")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("还原后 %s 应删除", p)
		}
	}
}

func TestClaudeDesktopMappedViaBridge(t *testing.T) {
	e := testEngine(t)
	e.ClaudeDesktopDir = filepath.Join(e.HomeDir, "AppSupport")
	// 非角色模型经本地桥映射
	if _, err := e.Apply(ApplyRequest{Tool: ToolClaudeDesktop, BaseURL: "https://ai.example.com",
		APIKey: "sk-real", Model: "gpt-x", BridgeToken: "th-bridge", BridgePort: 18969}); err != nil {
		t.Fatal(err)
	}
	profile, _ := readJSONMap(e.claudeDesktopProfilePath())
	if profile["inferenceGatewayBaseUrl"] != "http://127.0.0.1:18969" || profile["inferenceGatewayApiKey"] != "th-bridge" {
		t.Fatalf("映射模式应指向本地桥: %v", profile)
	}
	models := profile["inferenceModels"].([]any)
	if len(models) != 3 {
		t.Fatalf("应写三角色模型: %v", models)
	}
	// 桥改写 messages 模型名
	out := rewriteMessagesModel([]byte(`{"model":"claude-sonnet-4-5","messages":[]}`), "gpt-x")
	if !strings.Contains(string(out), `"model":"gpt-x"`) {
		t.Fatalf("模型改写失败: %s", out)
	}
}
