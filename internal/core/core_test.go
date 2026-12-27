// Core unit tests: config merge, backup/restore, tool formats, mock upstreams.
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testEngine(t *testing.T) *Engine {
	t.Helper()
	home := t.TempDir()
	return &Engine{HomeDir: home, AppDir: filepath.Join(home, ".token-helper"), DisableKeyring: true}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var req = ApplyRequest{BaseURL: "https://ai.chongplus.plus/", APIKey: "sk-test-123", Model: "gpt-test"}

func TestApplyClaudeMergeAndRestore(t *testing.T) {
	e := testEngine(t)
	path := e.ConfigPath(ToolClaude)
	writeFile(t, path, `{"theme":"dark","env":{"OTHER":"keep","ANTHROPIC_BASE_URL":"https://old.example"},"permissions":{"allow":["Bash"]}}`)
	r := req
	r.Tool = ToolClaude
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	m, err := readJSONMap(path)
	if err != nil {
		t.Fatal(err)
	}
	if m["theme"] != "dark" {
		t.Fatal("用户其他设置被覆盖")
	}
	env := m["env"].(map[string]any)
	if env["OTHER"] != "keep" || env["ANTHROPIC_BASE_URL"] != "https://ai.chongplus.plus" ||
		env["ANTHROPIC_AUTH_TOKEN"] != "sk-test-123" || env["ANTHROPIC_MODEL"] != "gpt-test" {
		t.Fatalf("env 合并错误: %v", env)
	}
	if _, err := e.Restore(ToolClaude); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readFile(t, path), "old.example") {
		t.Fatal("恢复后应回到原始配置")
	}
}

func TestApplyCodexPreservesToml(t *testing.T) {
	e := testEngine(t)
	path := e.ConfigPath(ToolCodex)
	orig := "# 我的注释\nmodel = \"old-model\"\napproval_policy = \"never\"\n\n[mcp_servers.foo]\ncommand = \"foo\"\n\n[model_providers.token-helper]\nbase_url = \"https://old.example/v1\"\n"
	writeFile(t, path, orig)
	r := req
	r.Tool = ToolCodex
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, path)
	for _, want := range []string{
		"# 我的注释", `approval_policy = "never"`, "[mcp_servers.foo]",
		`model = "gpt-test"`, `model_provider = "token-helper"`,
		`base_url = "https://ai.chongplus.plus/v1"`, `wire_api = "responses"`,
		`experimental_bearer_token = "sk-test-123"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺少 %q\n---\n%s", want, got)
		}
	}
	if strings.Contains(got, "old.example") || strings.Contains(got, "old-model") {
		t.Fatalf("旧值未替换\n%s", got)
	}
	// 再次配置（换模型）不应重复段落，且备份仍是最初原始配置。
	r.Model = "gpt-test-2"
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	got = readFile(t, path)
	if strings.Count(got, "[model_providers.token-helper]") != 1 {
		t.Fatalf("段落重复\n%s", got)
	}
	if _, err := e.Restore(ToolCodex); err != nil {
		t.Fatal(err)
	}
	if readFile(t, path) != orig {
		t.Fatal("恢复后应与原始文件逐字一致")
	}
}

func TestApplyWorkBuddyKeepsUserModels(t *testing.T) {
	e := testEngine(t)
	path := e.ConfigPath(ToolWorkBuddy)
	writeFile(t, path, `[{"id":"my-model","name":"my-model","vendor":"Custom","url":"https://mine.example/v1","apiKey":"sk-mine"}]`)
	r := req
	r.Tool = ToolWorkBuddy
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	entries, objectForm, err := e.readWorkBuddy(path)
	if err != nil || objectForm {
		t.Fatalf("解析失败 objectForm=%v err=%v", objectForm, err)
	}
	if len(entries) != 2 {
		t.Fatalf("应有 2 条，实际 %d", len(entries))
	}
	if entries[0]["id"] != "token-helper:gpt-test" || entries[0]["url"] != "https://ai.chongplus.plus/v1" {
		t.Fatalf("托管条目应置顶: %v", entries[0])
	}
	if entries[1]["id"] != "my-model" {
		t.Fatal("用户手动模型被删")
	}
	// 换模型再配：旧托管条目应被清理，不堆积。
	r.Model = "claude-test"
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	entries, _, _ = e.readWorkBuddy(path)
	if len(entries) != 2 || entries[0]["id"] != "token-helper:claude-test" {
		t.Fatalf("托管条目未清理: %v", entries)
	}
}

func TestApplyWorkBuddyObjectFormAndLegacyPath(t *testing.T) {
	e := testEngine(t)
	legacy := filepath.Join(e.HomeDir, ".workbuddy-ai", "models.json")
	writeFile(t, legacy, `{"version":1,"models":[{"id":"keep","name":"keep"}]}`)
	if got := e.ConfigPath(ToolWorkBuddy); got != legacy {
		t.Fatalf("应兼容历史路径，实际 %s", got)
	}
	r := req
	r.Tool = ToolWorkBuddy
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	m, err := readJSONMap(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(m["version"]) != "1" {
		t.Fatal("对象形态其他字段被覆盖")
	}
}

func TestApplyGeminiAndOpenCode(t *testing.T) {
	e := testEngine(t)
	gpath := e.ConfigPath(ToolGemini)
	writeFile(t, gpath, "# comment\nOTHER_KEY=keep\nGEMINI_API_KEY=old\n")
	r := req
	r.Tool = ToolGemini
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, gpath)
	if !strings.Contains(got, "# comment") || !strings.Contains(got, "OTHER_KEY=keep") ||
		!strings.Contains(got, "GEMINI_API_KEY=sk-test-123") ||
		!strings.Contains(got, "GOOGLE_GEMINI_BASE_URL=https://ai.chongplus.plus") {
		t.Fatalf(".env 合并错误\n%s", got)
	}

	opath := e.ConfigPath(ToolOpenCode)
	writeFile(t, opath, `{"theme":"opencode","provider":{"other":{"npm":"x"}}}`)
	r.Tool = ToolOpenCode
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	m, _ := readJSONMap(opath)
	prov := m["provider"].(map[string]any)
	if prov["other"] == nil || m["theme"] != "opencode" {
		t.Fatal("OpenCode 用户配置被覆盖")
	}
	th := prov["token-helper"].(map[string]any)
	opts := th["options"].(map[string]any)
	if opts["baseURL"] != "https://ai.chongplus.plus/v1" || m["model"] != "token-helper/gpt-test" {
		t.Fatalf("OpenCode 托管配置错误: %v", th)
	}
}

func TestRestoreWhenFileDidNotExist(t *testing.T) {
	e := testEngine(t)
	r := req
	r.Tool = ToolClaude
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	path := e.ConfigPath(ToolClaude)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("配置应已创建")
	}
	if _, err := e.Restore(ToolClaude); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("原本不存在的文件恢复后应被删除")
	}
	if _, err := e.Restore(ToolClaude); err == nil {
		t.Fatal("无备份时恢复应报错")
	}
}

func TestApplyValidationAndCursor(t *testing.T) {
	e := testEngine(t)
	for _, bad := range []ApplyRequest{
		{Tool: ToolClaude, BaseURL: "ftp://x", APIKey: "k", Model: "m"},
		{Tool: ToolClaude, BaseURL: "https://x", APIKey: "", Model: "m"},
		{Tool: ToolClaude, BaseURL: "https://x", APIKey: "k", Model: ""},
		{Tool: "unknown", BaseURL: "https://x", APIKey: "k", Model: "m"},
	} {
		if _, err := e.Apply(bad); err == nil {
			t.Fatalf("应拒绝: %+v", bad)
		}
	}
}

func TestDetectSummaryNoKeyLeak(t *testing.T) {
	e := testEngine(t)
	r := req
	r.Tool = ToolClaude
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	for _, st := range e.Detect() {
		raw, _ := json.Marshal(st)
		if strings.Contains(string(raw), "sk-test-123") {
			t.Fatalf("探测结果泄露 Key: %s", raw)
		}
		if st.ID == ToolClaude && (!st.Configured || !st.HasKey || st.CurrentModel != "gpt-test") {
			t.Fatalf("Claude 摘要错误: %+v", st)
		}
		if st.ID == ToolCursor && !st.CanApply {
			t.Fatal("Cursor 应可通过 Bridge 一键配置")
		}
	}
}

func TestSettingsPerm0600(t *testing.T) {
	e := testEngine(t)
	if err := e.SaveSettings(&Settings{BaseURL: "https://x", APIKey: "sk-secret", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(e.settingsPath())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("settings 权限应为 0600，实际 %o", info.Mode().Perm())
	}
	if strings.Contains(readFile(t, e.settingsPath()), "sk-secret") {
		t.Fatal("settings.json 不应含明文 Key")
	}
	s, err := e.LoadSettings()
	if err != nil || s.APIKey != "sk-secret" {
		t.Fatalf("读取设置失败: %+v %v", s, err)
	}
}

// mockServer 模拟 OpenAI/Anthropic 兼容接口，禁止用真实 Key 测试。
func mockServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test-123" {
			w.WriteHeader(401)
			fmt.Fprintf(w, `{"error":{"message":"invalid api key %s"}}`, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"gpt-test"},{"id":"claude-test"}]}`)
	})
	stream := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"1\"}\n\ndata: [DONE]\n")
	}
	mux.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "sk-test-123" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":{"message":"bad key"}}`)
			return
		}
		stream(w, r)
	})
	mux.HandleFunc("/v1/responses", stream)
	mux.HandleFunc("/v1/chat/completions", stream)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestAPIWithMock(t *testing.T) {
	srv := mockServer(t)
	ctx := context.Background()

	ping := PingNode(ctx, srv.URL)
	if !ping.Reachable {
		t.Fatalf("测速应可达: %+v", ping)
	}
	models, err := FetchModels(ctx, srv.URL, "sk-test-123")
	if err != nil || len(models) != 2 {
		t.Fatalf("模型列表错误: %v %v", models, err)
	}
	if _, err := FetchModels(ctx, srv.URL, "wrong-key"); err == nil ||
		strings.Contains(err.Error(), "wrong-key") {
		t.Fatalf("错误信息不应回显 Key: %v", err)
	}
	for _, tool := range []ToolID{ToolClaude, ToolCodex, ToolWorkBuddy, ToolGemini, ToolOpenCode} {
		res := TestConnection(ctx, tool, srv.URL, "sk-test-123", "gpt-test")
		if !res.OK {
			t.Fatalf("%s 连通性测试失败: %+v", tool, res)
		}
	}
	res := TestConnection(ctx, ToolClaude, srv.URL, "wrong", "gpt-test")
	if res.OK || res.Status != 401 {
		t.Fatalf("错误 Key 应返回 401: %+v", res)
	}
}

func TestNodesFallback(t *testing.T) {
	e := testEngine(t)
	if got := e.Nodes(context.Background()); len(got) != 2 {
		t.Fatalf("默认应为内置 2 节点: %v", got)
	}
	// 远程地址不可达时回退内置列表。
	_ = e.SaveSettings(&Settings{NodesURL: "http://127.0.0.1:1/nodes.json"})
	if got := e.Nodes(context.Background()); len(got) != 2 {
		t.Fatalf("远程失败应回退内置: %v", got)
	}
	// 远程正常时使用远程列表。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name":"节点A","baseUrl":"https://a.example/"},{"name":"坏","baseUrl":""}]`)
	}))
	defer srv.Close()
	_ = e.SaveSettings(&Settings{NodesURL: srv.URL})
	got := e.Nodes(context.Background())
	if len(got) != 1 || got[0].BaseURL != "https://a.example" {
		t.Fatalf("远程节点解析错误: %v", got)
	}
}

func TestNormalizeBase(t *testing.T) {
	cases := map[string]string{
		"https://ai.chongplus.plus/":   "https://ai.chongplus.plus",
		"https://ai.chongplus.plus/v1": "https://ai.chongplus.plus",
		" https://x.example/v1/ ":      "https://x.example",
	}
	for in, want := range cases {
		if got := NormalizeBase(in); got != want {
			t.Fatalf("NormalizeBase(%q)=%q want %q", in, got, want)
		}
	}
}
