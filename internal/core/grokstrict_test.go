// Strict Grok Build patch/status regression tests (2026-12-28 真机假阳性).
package core

import (
	"database/sql"
	"encoding/json"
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
			`var backend="https://api2.cursor.sh";`)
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
			`var backend="https://api2.cursor.sh";`)
	}
	if e.HealGrokDesktopIfNeeded(s) {
		t.Fatal("桥手动关闭时不应自愈")
	}
}
