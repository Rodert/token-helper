// Phase-2 unit tests: bridge, deeplink, account login, keychain fallback, edge cases.
package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---- Bridge ----

func TestBridgeProxyAuthStreamAndTools(t *testing.T) {
	var gotAuth, gotBody string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"data":[{"id":"m1"}]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"c1\"}]}}]}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()

	e := testEngine(t)
	st, err := e.StartBridge(BridgeConfig{BaseURL: upstream.URL, APIKey: "sk-real", Model: "m1", Token: "th-token", Port: 0})
	// Port 0 走默认端口；测试环境可能占用，自动避让后以 st.Port 为准。
	if err != nil {
		t.Fatal(err)
	}
	defer e.StopBridge()
	base := fmt.Sprintf("http://127.0.0.1:%d", st.Port)

	// 未授权拒绝
	resp, _ := http.Post(base+"/v1/chat/completions", "application/json", strings.NewReader(`{}`))
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未授权应 401，实际 %d", resp.StatusCode)
	}
	resp.Body.Close()
	// 错误 Host 拒绝（模拟 DNS rebinding）
	req, _ := http.NewRequest("POST", base+"/v1/chat/completions", strings.NewReader(`{}`))
	req.Host = "evil.example"
	req.Header.Set("Authorization", "Bearer th-token")
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("错误 Host 应 403，实际 %d", resp.StatusCode)
	}
	resp.Body.Close()
	// 恶意 Origin 拒绝
	req, _ = http.NewRequest("POST", base+"/v1/chat/completions", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer th-token")
	req.Header.Set("Origin", "https://evil.example")
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("恶意 Origin 应 403，实际 %d", resp.StatusCode)
	}
	resp.Body.Close()
	// 正常流式 + 工具调用 + 图片透传
	payload := `{"model":"m1","stream":true,"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AA=="}}]}],"tools":[{"type":"function"}]}`
	req, _ = http.NewRequest("POST", base+"/v1/chat/completions", strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer th-token")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "tool_calls") || !strings.Contains(string(body), "[DONE]") {
		t.Fatalf("流式转发异常: %d %s", resp.StatusCode, body)
	}
	if gotAuth != "Bearer sk-real" {
		t.Fatalf("上游应换真实 Key，实际 %q", gotAuth)
	}
	if !strings.Contains(gotBody, "image_url") || !strings.Contains(gotBody, `"tools"`) {
		t.Fatalf("图片/工具应透传: %s", gotBody)
	}
	// models
	req, _ = http.NewRequest("GET", base+"/v1/models", nil)
	req.Header.Set("x-api-key", "th-token")
	resp, _ = http.DefaultClient.Do(req)
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "m1") {
		t.Fatalf("models 转发异常: %s", body)
	}
	// 未知路径 404
	req, _ = http.NewRequest("GET", base+"/admin", nil)
	req.Header.Set("Authorization", "Bearer th-token")
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("未知路径应 404，实际 %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestBridgePortAvoidanceAndHotUpdate(t *testing.T) {
	up1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"from":1}`) }))
	defer up1.Close()
	up2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"from":2}`) }))
	defer up2.Close()
	e1, e2 := testEngine(t), testEngine(t)
	st1, err := e1.StartBridge(BridgeConfig{BaseURL: up1.URL, APIKey: "k1", Token: "t1", Port: DefaultBridgePort})
	if err != nil {
		t.Fatal(err)
	}
	defer e1.StopBridge()
	st2, err := e2.StartBridge(BridgeConfig{BaseURL: up1.URL, APIKey: "k1", Token: "t1", Port: DefaultBridgePort})
	if err != nil {
		t.Fatal(err)
	}
	defer e2.StopBridge()
	if st1.Port == st2.Port {
		t.Fatalf("端口应自动避让: %d %d", st1.Port, st2.Port)
	}
	// 热更新上游，端口不变
	st1b, err := e1.StartBridge(BridgeConfig{BaseURL: up2.URL, APIKey: "k2", Token: "t1", Port: DefaultBridgePort})
	if err != nil || st1b.Port != st1.Port || st1b.Upstream != up2.URL {
		t.Fatalf("热更新异常: %+v %v", st1b, err)
	}
	if _, err := e1.StartBridge(BridgeConfig{}); err == nil {
		t.Fatal("缺节点/Key 应拒绝启动")
	}
}

func TestApplyCursorAndRestore(t *testing.T) {
	e := testEngine(t)
	// 预置终端版已有配置：[cli]/[marketplace]/用户自加模型必须保留。
	grokPath := e.ConfigPath(ToolCursor)
	if err := os.MkdirAll(filepath.Dir(grokPath), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := "[cli]\ntheme = \"dark\"\n\n[marketplace]\nenabled = true\n\n[model.\"my-own\"]\nmodel = \"my-own\"\nbase_url = \"https://example.com/v1\"\n"
	if err := os.WriteFile(grokPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	r := req
	r.Tool = ToolCursor
	res, err := e.Apply(r)
	if err != nil {
		t.Fatal(err)
	}
	content := readFile(t, res.ConfigPath)
	for _, want := range []string{
		`[cli]`, `theme = "dark"`, `[marketplace]`, `[model."my-own"]`,
		"[models]", `default = "gpt-test"`, `[model."gpt-test"]`,
		`base_url = "https://ai.chongplus.plus/v1"`, `api_backend = "chat_completions"`,
		`api_key = "sk-test-123"`,
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("grok config.toml 缺 %q: %s", want, content)
		}
	}
	// 桌面三件套摘要备好且不含真实 Key。
	summary := readFile(t, filepath.Join(e.AppDir, "cursor_config.json"))
	if !strings.Contains(summary, "https://ai.chongplus.plus/v1") || strings.Contains(summary, "sk-test-123") {
		t.Fatalf("桌面摘要异常: %s", summary)
	}
	for _, st := range e.Detect() {
		if st.ID == ToolCursor && (!st.Configured || !st.CanApply || st.CurrentModel != "gpt-test") {
			t.Fatalf("Grok Build 状态异常: %+v", st)
		}
	}
	// 换模型重配：旧托管段清理，用户段保留。
	r.Model = "gpt-test-2"
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	content = readFile(t, grokPath)
	if strings.Contains(content, `[model."gpt-test"]`) || !strings.Contains(content, `[model."my-own"]`) ||
		!strings.Contains(content, `default = "gpt-test-2"`) {
		t.Fatalf("换模型后托管段清理异常: %s", content)
	}
	if _, err := e.Restore(ToolCursor); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, grokPath); got != orig {
		t.Fatalf("恢复后应与原配置一致:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(e.AppDir, "cursor_config.json")); !os.IsNotExist(err) {
		t.Fatal("恢复后桌面摘要应删除")
	}
}

// ---- Deeplink ----

func TestParseDeeplink(t *testing.T) {
	ok, err := ParseDeeplink("token-helper://configure?code=abc123&node=https://ai.chongplus.plus")
	if err != nil || ok.Code != "abc123" || ok.Node != "https://ai.chongplus.plus" {
		t.Fatalf("正常链接解析失败: %+v %v", ok, err)
	}
	for _, bad := range []string{
		"https://configure?code=x",
		"token-helper://delete?code=x",
		"token-helper://configure",
		"token-helper://configure?code=x&key=sk-secret",
		"token-helper://configure?code=x&apiKey=sk-secret",
		"token-helper://configure?code=x&token=sk-secret",
		"token-helper://configure?code=x&node=http://evil.example",
		"token-helper://configure?code=" + strings.Repeat("a", 300),
	} {
		if _, err := ParseDeeplink(bad); err == nil {
			t.Fatalf("应拒绝: %s", bad)
		}
	}
}

func TestExchangeCodeMock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/token-helper/exchange" {
			w.WriteHeader(404)
			return
		}
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["code"] != "good" {
			fmt.Fprint(w, `{"success":false,"message":"code expired"}`)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":{"api_key":"sk-from-code","base_url":"https://ai.chongplus.plus/","model":"m1"}}`)
	}))
	defer srv.Close()
	res, err := ExchangeCode(context.Background(), srv.URL, &DeeplinkRequest{Code: "good"})
	if err != nil || res.APIKey != "sk-from-code" || res.BaseURL != "https://ai.chongplus.plus" {
		t.Fatalf("换取失败: %+v %v", res, err)
	}
	if _, err := ExchangeCode(context.Background(), srv.URL, &DeeplinkRequest{Code: "bad"}); err == nil {
		t.Fatal("过期短码应报错")
	}
	// 平台未实现端点 → 待对接提示
	srv404 := httptest.NewServer(http.NotFoundHandler())
	defer srv404.Close()
	_, err = ExchangeCode(context.Background(), srv404.URL, &DeeplinkRequest{Code: "x"})
	if err == nil || !strings.Contains(err.Error(), "待对接") {
		t.Fatalf("404 应提示待对接: %v", err)
	}
}

// ---- Account (New API mock) ----

func mockNewAPI(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch in["username"] {
		case "captcha-user":
			fmt.Fprint(w, `{"success":false,"message":"captcha required"}`)
		case "bad":
			fmt.Fprint(w, `{"success":false,"message":"用户名或密码错误"}`)
		default:
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "sess-1", Path: "/"})
			fmt.Fprint(w, `{"success":true,"data":{"id":7,"username":"alice","quota":1000000,"used_quota":500000}}`)
		}
	})
	mux.HandleFunc("/api/user/self", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("session"); err != nil || c.Value != "sess-1" {
			fmt.Fprint(w, `{"success":false,"message":"未登录"}`)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":{"id":7,"username":"alice","quota":1000000,"used_quota":500000}}`)
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		// 人民币平台：quota_display_type=CNY，汇率 7 → 余额 ¥14、累计 ¥7
		fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":500000,"quota_display_type":"CNY","usd_exchange_rate":7}}`)
	})
	mux.HandleFunc("/api/user/self/groups", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"success":true,"data":{"codex-pro":{"ratio":1.5,"desc":"Codex 高速"},"default":{"ratio":1,"desc":"默认"}}}`)
	})
	mux.HandleFunc("/api/token/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/token/" {
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in["group"] != "codex-pro" || in["model_limits"] != "gpt-5.6-sol" {
				fmt.Fprint(w, `{"success":false,"message":"字段丢失"}`)
				return
			}
			fmt.Fprint(w, `{"success":true,"message":""}`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/token/3" {
			fmt.Fprint(w, `{"success":true,"data":{"id":3,"name":"token-helper","status":1,"group":"default","unlimited_quota":true,"remain_quota":0,"expired_time":-1,"model_limits_enabled":true,"model_limits":"gpt-5.6-sol","allow_ips":""}}`)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/token/" {
			fmt.Fprint(w, `{"success":true,"message":""}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/key") {
			fmt.Fprint(w, `{"success":true,"data":{"key":"sk-token-plain"}}`)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":[{"id":3,"name":"token-helper","key":"sk-****","status":1,"group":"default","unlimited_quota":true,"remain_quota":0}]}`)
	})
	return httptest.NewServer(mux)
}

func TestAccountLoginTokensCreateMock(t *testing.T) {
	srv := mockNewAPI(t)
	defer srv.Close()
	e := testEngine(t)
	info, err := e.Login(context.Background(), srv.URL, "alice", "pw")
	if err != nil || info.Username != "alice" || info.Balance != 14 || info.Used != 7 || info.CurrencySymbol != "¥" {
		t.Fatalf("登录/余额/累计换算异常: %+v %v", info, err)
	}
	groups, err := e.ListGroups(context.Background())
	if err != nil || len(groups) != 2 || groups[0].Name != "codex-pro" || groups[0].Ratio != 1.5 {
		t.Fatalf("分组列表异常: %+v %v", groups, err)
	}
	if err := e.SwitchTokenGroup(context.Background(), 3, "codex-pro"); err != nil {
		t.Fatalf("切换分组失败（应保留原有限制字段）: %v", err)
	}
	// 会话已存密钥存储，新 Engine 可恢复
	e2 := &Engine{HomeDir: e.HomeDir, AppDir: e.AppDir, DisableKeyring: true}
	info2, err := e2.AccountSelf(context.Background())
	if err != nil || info2.UserID != 7 {
		t.Fatalf("会话恢复失败: %+v %v", info2, err)
	}
	tokens, err := e.ListTokens(context.Background())
	if err != nil || len(tokens) != 1 || tokens[0].KeyMasked != "sk-****" {
		t.Fatalf("令牌列表异常: %+v %v", tokens, err)
	}
	key, err := e.FetchTokenKey(context.Background(), 3)
	if err != nil || key != "sk-token-plain" {
		t.Fatalf("取明文失败: %q %v", key, err)
	}
	key, err = e.CreateToken(context.Background(), "token-helper")
	if err != nil || key != "sk-token-plain" {
		t.Fatalf("创建令牌失败: %q %v", key, err)
	}
	e.Logout()
	if _, err := e.AccountSelf(context.Background()); err == nil {
		t.Fatal("退出后应无会话")
	}
}

func TestAccountLoginErrors(t *testing.T) {
	srv := mockNewAPI(t)
	defer srv.Close()
	e := testEngine(t)
	if _, err := e.Login(context.Background(), srv.URL, "captcha-user", "pw"); err == nil || !strings.Contains(err.Error(), "验证码") {
		t.Fatalf("验证码场景应可读提示: %v", err)
	}
	if _, err := e.Login(context.Background(), srv.URL, "bad", "pw"); err == nil {
		t.Fatal("密码错误应报错")
	}
	if _, err := e.Login(context.Background(), srv.URL, "", ""); err == nil {
		t.Fatal("空凭据应报错")
	}
}

// ---- Secrets / keyring fallback ----

type fakeKV struct {
	m    map[string]string
	fail bool
}

func (f *fakeKV) Get(k string) (string, error) {
	if f.fail {
		return "", errors.New("keyring unavailable")
	}
	v, ok := f.m[k]
	if !ok {
		return "", ErrSecretNotFound
	}
	return v, nil
}
func (f *fakeKV) Set(k, v string) error {
	if f.fail {
		return errors.New("keyring unavailable")
	}
	if f.m == nil {
		f.m = map[string]string{}
	}
	if v == "" {
		delete(f.m, k)
	} else {
		f.m[k] = v
	}
	return nil
}
func (f *fakeKV) Delete(k string) error { return f.Set(k, "") }

func TestKeyringPreferredAndFallback(t *testing.T) {
	home := t.TempDir()
	kv := &fakeKV{}
	e := &Engine{HomeDir: home, AppDir: filepath.Join(home, ".token-helper"), Keyring: kv}
	if err := e.SaveSettings(&Settings{APIKey: "sk-in-keyring"}); err != nil {
		t.Fatal(err)
	}
	if kv.m[secretAPIKey] != "sk-in-keyring" {
		t.Fatal("Key 应存钥匙串")
	}
	if _, err := os.Stat(filepath.Join(e.AppDir, "secrets.json")); !os.IsNotExist(err) {
		t.Fatal("钥匙串可用时不应写回退文件")
	}
	if backend, _ := e.SecretStatus(); backend != "keyring" {
		t.Fatalf("后端应为 keyring: %s", backend)
	}

	// 钥匙串不可用 → 回退 0600 文件 + 警告
	home2 := t.TempDir()
	e2 := &Engine{HomeDir: home2, AppDir: filepath.Join(home2, ".token-helper"), Keyring: &fakeKV{fail: true}}
	if err := e2.SaveSettings(&Settings{APIKey: "sk-fallback"}); err != nil {
		t.Fatal(err)
	}
	backend, warning := e2.SecretStatus()
	if backend != "file" || warning == "" {
		t.Fatalf("应回退文件并警告: %s %q", backend, warning)
	}
	info, err := os.Stat(filepath.Join(e2.AppDir, "secrets.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("回退文件权限应 0600: %v %v", info, err)
	}
	s, _ := e2.LoadSettings()
	if s.APIKey != "sk-fallback" || s.SecretBackend != "file" {
		t.Fatalf("回退读取异常: %+v", s)
	}
}

func TestLegacySettingsKeyMigration(t *testing.T) {
	e := testEngine(t)
	writeFile(t, e.settingsPath(), `{"baseUrl":"https://x","apiKey":"sk-legacy","model":"m"}`)
	s, err := e.LoadSettings()
	if err != nil || s.APIKey != "sk-legacy" {
		t.Fatalf("迁移读取失败: %+v %v", s, err)
	}
	if strings.Contains(readFile(t, e.settingsPath()), "sk-legacy") {
		t.Fatal("迁移后 settings.json 不应含明文")
	}
}

// ---- Nodes / update ----

func TestValidateNodes(t *testing.T) {
	got := ValidateNodes([]Node{
		{Name: "A", BaseURL: "https://a.example/v1/"},
		{Name: "A2", BaseURL: "https://a.example"},
		{Name: "http外网", BaseURL: "http://b.example"},
		{Name: "", BaseURL: "https://c.example"},
		{Name: "本机", BaseURL: "http://127.0.0.1:8080"},
		{Name: "坏", BaseURL: "not a url"},
	})
	if len(got) != 2 || got[0].BaseURL != "https://a.example" {
		t.Fatalf("校验结果异常: %+v", got)
	}
}

func TestNodesOffAndRemoteDefault(t *testing.T) {
	e := testEngine(t)
	_ = e.SaveSettings(&Settings{NodesURL: "off"})
	if got := e.Nodes(context.Background()); len(got) != 2 {
		t.Fatalf("off 应回退内置: %v", got)
	}
	if !strings.Contains(RemoteNodesURL, "Rodert/token-helper/main/nodes.json") {
		t.Fatalf("默认远程节点地址异常: %s", RemoteNodesURL)
	}
}

func TestCompareVersionAndCheckUpdateMock(t *testing.T) {
	if CompareVersion("v0.3.0", "0.2.0") != 1 || CompareVersion("0.2.0", "0.2.0") != 0 || CompareVersion("0.1.9", "0.2.0") != -1 {
		t.Fatal("版本比较异常")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v99.0.0","html_url":"https://example.com/rel"}`)
	}))
	defer srv.Close()
	old := releasesAPIURL
	releasesAPIURL = srv.URL
	defer func() { releasesAPIURL = old }()
	info := CheckUpdate(context.Background())
	if !info.HasUpdate || info.Latest != "99.0.0" || info.URL != "https://example.com/rel" {
		t.Fatalf("更新检查异常: %+v", info)
	}
}

// ---- Edge cases ----

func TestCorruptConfigUntouched(t *testing.T) {
	e := testEngine(t)
	claudePath := e.ConfigPath(ToolClaude)
	writeFile(t, claudePath, "{not json")
	r := req
	r.Tool = ToolClaude
	if _, err := e.Apply(r); err == nil {
		t.Fatal("损坏 JSON 应报错")
	}
	if readFile(t, claudePath) != "{not json" {
		t.Fatal("损坏配置不应被改动")
	}
	wbPath := e.ConfigPath(ToolWorkBuddy)
	writeFile(t, wbPath, `{"models": "oops"}`)
	r.Tool = ToolWorkBuddy
	// models 非数组时按空列表处理或报错均可，但原文件不得被静默清空：
	// 当前实现 toEntries 返回空并写入托管条目，属可恢复（有备份）。
	if _, err := e.Apply(r); err != nil {
		t.Logf("WorkBuddy 异常形态报错（可接受）: %v", err)
	}
	if !e.HasBackup(ToolWorkBuddy) {
		t.Fatal("写入前应有备份")
	}
}

func TestRestoreNoBackupAndReadonlyDir(t *testing.T) {
	e := testEngine(t)
	if _, err := e.Restore(ToolClaude); err == nil {
		t.Fatal("无备份恢复应报错")
	}
	// 配置路径父目录是文件 → 写入失败且不 panic
	writeFile(t, filepath.Join(e.HomeDir, ".claude"), "i am a file")
	r := req
	r.Tool = ToolClaude
	if _, err := e.Apply(r); err == nil {
		t.Fatal("父路径为文件时应报错")
	}
}

func TestNormalizeBaseEdge(t *testing.T) {
	cases := map[string]string{
		"https://x.example/v1/": "https://x.example",
		"https://x.example/v1":  "https://x.example",
		" https://x.example/ ":  "https://x.example",
		"https://x.example/api": "https://x.example/api",
		"":                      "",
	}
	for in, want := range cases {
		if got := NormalizeBase(in); got != want {
			t.Fatalf("NormalizeBase(%q)=%q want %q", in, got, want)
		}
	}
}
