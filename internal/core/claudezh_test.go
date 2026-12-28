package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeZhApplyRestore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "frontend-zh-CN.json":
			_, _ = w.Write([]byte(`{"newChat":"新建对话"}`))
		case "desktop-zh-CN.json":
			_, _ = w.Write([]byte(`{"quit":"退出"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("TOKEN_HELPER_CLAUDE_ZH_BASE", srv.URL)

	home := t.TempDir()
	res := filepath.Join(home, "Claude.app", "Contents", "Resources")
	i18n := filepath.Join(res, "ion-dist", "i18n")
	if err := os.MkdirAll(i18n, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(i18n, "en-US.json"), []byte(`{"newChat":"New Chat","extra":"Extra"}`), 0o644)
	_ = os.WriteFile(filepath.Join(res, "en-US.json"), []byte(`{"quit":"Quit"}`), 0o644)
	bundle := filepath.Join(res, "ion-dist", "index.js")
	origBundle := `var langs=["en-US","de-DE","fr-FR","es-419"];`
	_ = os.WriteFile(bundle, []byte(origBundle), 0o644)

	running := false
	e := &Engine{HomeDir: home, AppDir: filepath.Join(home, ".token-helper"),
		ClaudeDesktopDir: home, ClaudeZhResourcesDir: res, ClaudeRunningOverride: &running}
	// config 原有 locale=en-US 与其他设置
	cfgPath := e.claudeZhConfigPath()
	_ = os.MkdirAll(filepath.Dir(cfgPath), 0o700)
	_ = os.WriteFile(cfgPath, []byte(`{"locale":"en-US","keep":1}`), 0o600)

	if st := e.ClaudeZhStatus(); !st.Installed || st.Applied {
		t.Fatalf("status before: %+v", st)
	}
	if _, err := e.ApplyClaudeZh(context.Background()); err != nil {
		t.Fatal(err)
	}
	zh, _ := os.ReadFile(filepath.Join(i18n, "zh-CN.json"))
	if !strings.Contains(string(zh), "新建对话") || !strings.Contains(string(zh), `"extra":"Extra"`) {
		t.Fatalf("merged zh: %s", zh)
	}
	b, _ := os.ReadFile(bundle)
	if !strings.Contains(string(b), `"zh-CN"`) {
		t.Fatalf("whitelist: %s", b)
	}
	cfg, _ := readJSONMap(cfgPath)
	if cfg["locale"] != "zh-CN" || cfg["keep"] == nil {
		t.Fatalf("config: %v", cfg)
	}
	if st := e.ClaudeZhStatus(); !st.Applied {
		t.Fatalf("status after: %+v", st)
	}
	// 运行中自动退出后还原（零手动）
	running = true
	if _, err := e.RestoreClaudeZh(); err != nil {
		t.Fatalf("running auto-quit restore: %v", err)
	}
	if running {
		t.Fatal("should auto-quit")
	}
	if _, err := os.Stat(filepath.Join(i18n, "zh-CN.json")); !os.IsNotExist(err) {
		t.Fatal("zh file should be removed")
	}
	b, _ = os.ReadFile(bundle)
	if string(b) != origBundle {
		t.Fatalf("bundle restored: %s", b)
	}
	cfg, _ = readJSONMap(cfgPath)
	if cfg["locale"] != "en-US" {
		t.Fatalf("locale restored: %v", cfg)
	}
}

// 失败必须明确报错并落日志，禁止静默无反应（2026-12-27 真机反馈）。
func TestClaudeZhFailureSurfaces(t *testing.T) {
	home := t.TempDir()
	res := filepath.Join(home, "Claude.app", "Contents", "Resources")
	i18n := filepath.Join(res, "ion-dist", "i18n")
	if err := os.MkdirAll(i18n, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(i18n, "en-US.json"), []byte(`{}`), 0o644)
	running := true
	e := &Engine{HomeDir: home, AppDir: filepath.Join(home, ".token-helper"),
		ClaudeDesktopDir: home, ClaudeZhResourcesDir: res, ClaudeRunningOverride: &running}
	// 运行中自动退出（零手动），随后下载失败明确报错
	t.Setenv("TOKEN_HELPER_CLAUDE_ZH_BASE", "http://127.0.0.1:1/resources")
	if _, err := e.ApplyClaudeZh(context.Background()); err == nil || !strings.Contains(err.Error(), "下载中文翻译资源失败") {
		t.Fatalf("auto-quit then fetch failure: %v", err)
	}
	if running {
		t.Fatal("should auto-quit Claude")
	}
	// 资源下载失败（无缓存）明确报错
	running = false
	t.Setenv("TOKEN_HELPER_CLAUDE_ZH_BASE", "http://127.0.0.1:1/resources")
	if _, err := e.ApplyClaudeZh(context.Background()); err == nil || !strings.Contains(err.Error(), "下载中文翻译资源失败") {
		t.Fatalf("fetch failure: %v", err)
	}
	logData, err := os.ReadFile(filepath.Join(e.AppDir, "logs", "claude-zh.log"))
	if err != nil || !strings.Contains(string(logData), "apply failed") {
		t.Fatalf("log missing: %v %s", err, logData)
	}
	// 资源目录只读 -> 权限预检明确报错（root 绕过权限位，跳过）
	if os.Geteuid() == 0 {
		return
	}
	if err := os.Chmod(i18n, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(i18n, 0o755)
	if _, err := e.ApplyClaudeZh(context.Background()); err == nil || !strings.Contains(err.Error(), "权限") {
		t.Fatalf("permission preflight: %v", err)
	}
}

// 假阳性回归：zh 文件+locale 已写但白名单没中文时不得报已汉化；
// bundle 在 ion-dist/assets 子目录也要能修补。
func TestClaudeZhWhitelistStrict(t *testing.T) {
	home := t.TempDir()
	res := filepath.Join(home, "Claude.app", "Contents", "Resources")
	i18n := filepath.Join(res, "ion-dist", "i18n")
	assets := filepath.Join(res, "ion-dist", "assets")
	_ = os.MkdirAll(i18n, 0o755)
	_ = os.MkdirAll(assets, 0o755)
	_ = os.WriteFile(filepath.Join(i18n, "zh-CN.json"), []byte(`{}`), 0o644)
	// 别处有 zh-CN 字符串但语言数组没有 -> 不算白名单
	_ = os.WriteFile(filepath.Join(assets, "index.js"), []byte(`var x="zh-CN";var langs=["en-US","de-DE","fr-FR","es-419"];`), 0o644)
	running := false
	e := &Engine{HomeDir: home, AppDir: filepath.Join(home, ".token-helper"),
		ClaudeDesktopDir: home, ClaudeZhResourcesDir: res, ClaudeRunningOverride: &running}
	cfgPath := e.claudeZhConfigPath()
	_ = os.MkdirAll(filepath.Dir(cfgPath), 0o700)
	_ = os.WriteFile(cfgPath, []byte(`{"locale":"zh-CN"}`), 0o600)
	st := e.ClaudeZhStatus()
	if st.Applied || !strings.Contains(st.Message, "未生效") {
		t.Fatalf("false positive: %+v", st)
	}
	m, _ := e.claudeZhManifest()
	patched, err := e.patchLanguageWhitelist(m, res)
	if err != nil || patched == "" {
		t.Fatalf("patch nested: %q %v", patched, err)
	}
	if st := e.ClaudeZhStatus(); !st.Applied {
		t.Fatalf("after patch: %+v", st)
	}
}

// 真机回归（2026-12-28）：白名单含 es-419（数字）旧正则漏匹配；
// 单引号与同文件多处数组也要修补；asar 布局明确报错不误写目录。
func TestClaudeZhWhitelistRealBundle(t *testing.T) {
	home := t.TempDir()
	res := filepath.Join(home, "Resources")
	assets := filepath.Join(res, "ion-dist", "assets", "v1")
	_ = os.MkdirAll(filepath.Join(res, "ion-dist", "i18n"), 0o755)
	_ = os.MkdirAll(assets, 0o755)
	_ = os.WriteFile(filepath.Join(res, "ion-dist", "i18n", "en-US.json"), []byte(`{}`), 0o644)
	bundle := filepath.Join(assets, "index.js")
	_ = os.WriteFile(bundle, []byte(`var a=["en-US","de-DE","fr-FR","ko-KR","ja-JP","es-419","es-ES","it-IT","hi-IN","pt-BR","id-ID"];var b=['en-US','de-DE','es-419'];`), 0o644)
	running := false
	e := &Engine{HomeDir: home, AppDir: filepath.Join(home, ".token-helper"), ClaudeDesktopDir: home, ClaudeZhResourcesDir: res, ClaudeRunningOverride: &running}
	m, _ := e.claudeZhManifest()
	patched, err := e.patchLanguageWhitelist(m, res)
	if err != nil || patched == "" {
		t.Fatalf("patch real bundle: %q %v", patched, err)
	}
	data, _ := os.ReadFile(bundle)
	if strings.Count(string(data), "zh-CN") != 2 || !e.claudeZhWhitelisted(res) {
		t.Fatalf("both arrays patched: %s", data)
	}
	// asar 布局：无 en-US 目录资源 + ion-dist.asar -> 状态与 apply 明确报错
	res2 := filepath.Join(home, "Resources2")
	_ = os.MkdirAll(res2, 0o755)
	_ = os.WriteFile(filepath.Join(res2, "ion-dist.asar"), []byte("asar"), 0o644)
	e.ClaudeZhResourcesDir = res2
	if st := e.ClaudeZhStatus(); st.Applied || !strings.Contains(st.Message, "ion-dist.asar") {
		t.Fatalf("asar status: %+v", st)
	}
	if _, err := e.ApplyClaudeZh(context.Background()); err == nil || !strings.Contains(err.Error(), "asar") {
		t.Fatalf("asar apply: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res2, "ion-dist")); !os.IsNotExist(err) {
		t.Fatal("must not create stray ion-dist dir")
	}
}

// asar 布局：解包修补重打包、完整性哈希同步、还原逐字恢复。
func TestClaudeZhAsarApplyRestore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "frontend-zh-CN.json":
			_, _ = w.Write([]byte(`{"newChat":"新建对话"}`))
		case "desktop-zh-CN.json":
			_, _ = w.Write([]byte(`{"quit":"退出"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("TOKEN_HELPER_CLAUDE_ZH_BASE", srv.URL)
	home := t.TempDir()
	res := filepath.Join(home, "Claude.app", "Contents", "Resources")
	src := filepath.Join(home, "src")
	_ = os.MkdirAll(filepath.Join(src, "i18n"), 0o755)
	_ = os.MkdirAll(filepath.Join(src, "assets"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "i18n", "en-US.json"), []byte(`{"newChat":"New Chat"}`), 0o644)
	_ = os.WriteFile(filepath.Join(src, "assets", "index-abc.js"), []byte(`var l=["en-US","de-DE","es-419"];`), 0o644)
	_ = os.MkdirAll(res, 0o755)
	asarPath := filepath.Join(res, "ion-dist.asar")
	if err := buildAsar(src, asarPath, nil, nil); err != nil {
		t.Fatal(err)
	}
	origAsar, _ := os.ReadFile(asarPath)
	arc, _ := readAsar(asarPath)
	plist := filepath.Join(home, "Claude.app", "Contents", "Info.plist")
	_ = os.WriteFile(plist, []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>ElectronAsarIntegrity</key><dict><key>Resources/ion-dist.asar</key><dict><key>algorithm</key><string>SHA256</string><key>hash</key><string>`+arc.headerHash()+`</string></dict></dict></dict></plist>`), 0o644)
	_ = os.WriteFile(filepath.Join(res, "en-US.json"), []byte(`{"quit":"Quit"}`), 0o644)
	running := false
	e := &Engine{HomeDir: home, AppDir: filepath.Join(home, ".token-helper"),
		ClaudeDesktopDir: home, ClaudeZhResourcesDir: res, ClaudeRunningOverride: &running}
	cfgPath := e.claudeZhConfigPath()
	_ = os.MkdirAll(filepath.Dir(cfgPath), 0o700)
	_ = os.WriteFile(cfgPath, []byte(`{"locale":"en-US"}`), 0o600)
	if st := e.ClaudeZhStatus(); st.Applied || !strings.Contains(st.Message, "ion-dist.asar") {
		t.Fatalf("status before: %+v", st)
	}
	if _, err := e.ApplyClaudeZh(context.Background()); err != nil {
		t.Fatal(err)
	}
	arc2, err := readAsar(asarPath)
	if err != nil || !strings.Contains(string(arc2.entry("i18n/zh-CN.json")), "新建对话") ||
		!strings.Contains(string(arc2.entry("i18n/en-US.json")), "新建对话") ||
		!strings.Contains(string(arc2.entry("assets/index-abc.js")), `"zh-CN"`) {
		t.Fatalf("patched asar: %v", err)
	}
	plistData, _ := os.ReadFile(plist)
	if !strings.Contains(string(plistData), arc2.headerHash()) {
		t.Fatal("plist integrity hash not synced")
	}
	if st := e.ClaudeZhStatus(); !st.Applied {
		t.Fatalf("status after: %+v", st)
	}
	if _, err := e.RestoreClaudeZh(); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(asarPath)
	if string(restored) != string(origAsar) {
		t.Fatal("asar not restored verbatim")
	}
}
