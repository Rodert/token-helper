// Claude Desktop / DeepSeek Harness card tests: merge, backup, restore.
package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyClaudeDesktopAndRestore(t *testing.T) {
	e := testEngine(t)
	r := req
	r.Tool = ToolClaudeDesktop
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	path := e.ConfigPath(ToolClaudeDesktop)
	content := readFile(t, path)
	for _, want := range []string{
		`"inferenceProvider": "gateway"`,
		`"inferenceGatewayBaseUrl": "https://ai.chongplus.plus"`,
		`"inferenceGatewayApiKey": "sk-test-123"`,
		`"model": "gpt-test"`,
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("gateway config missing %s:\n%s", want, content)
		}
	}
	// 不误写 MCP 配置文件。
	if _, err := os.Stat(filepath.Join(e.HomeDir, "claude_desktop_config.json")); !os.IsNotExist(err) {
		t.Fatal("must not write claude_desktop_config.json")
	}
	// 摘要不回传明文 Key。
	for _, st := range e.Detect() {
		if st.ID == ToolClaudeDesktop {
			if !st.Configured || !st.HasKey || st.CurrentModel != "gpt-test" {
				t.Fatalf("bad summary: %+v", st)
			}
		}
		if strings.Contains(st.CurrentBase+st.CurrentModel+st.Note, "sk-test-123") {
			t.Fatal("summary leaks key")
		}
	}
	if ProtocolFor(ToolClaudeDesktop) != "anthropic-messages" {
		t.Fatal("claude desktop must test via anthropic-messages")
	}
	// 原本不存在：恢复即删除。
	if _, err := e.Restore(ToolClaudeDesktop); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("restore should remove generated gateway config")
	}
}

func TestApplyDeepSeekHarnessMergeAndRestore(t *testing.T) {
	e := testEngine(t)
	t.Setenv("DSH_HOME", filepath.Join(e.HomeDir, ".dsh"))
	patch := e.ConfigPath(ToolDeepSeek)
	original := "# my patch\nllm-pi-ai:\n  providers:\n    mine:\n      displayName: \"Mine\"\n      baseURL: \"https://example.com/v1\"\n\nother-section:\n  keep: true\n"
	writeFile(t, patch, original)
	cred := e.dshCredentialsPath()
	credOriginal := "version: 1\nrefs:\n  MY_KEY: \"keep-me\"\n"
	writeFile(t, cred, credOriginal)

	r := req
	r.Tool = ToolDeepSeek
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	content := readFile(t, patch)
	for _, want := range []string{
		"# my patch", "mine:", "other-section:", "keep: true",
		"token-helper:", `api: "openai-completions"`,
		`baseURL: "https://ai.chongplus.plus/v1"`,
		`apiKeyEnv: "TOKEN_HELPER_API_KEY"`,
		"agent-default-model:", `model: "gpt-test"`,
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("patch missing %s:\n%s", want, content)
		}
	}
	if strings.Count(content, "llm-pi-ai:") != 1 {
		t.Fatalf("duplicate llm-pi-ai section:\n%s", content)
	}
	credContent := readFile(t, cred)
	if !strings.Contains(credContent, `MY_KEY: "keep-me"`) ||
		!strings.Contains(credContent, `TOKEN_HELPER_API_KEY: "sk-test-123"`) {
		t.Fatalf("credentials merge wrong:\n%s", credContent)
	}
	// 换模型重复配置：不留旧托管块、不重复 provider。
	r.Model = "gpt-test-2"
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	content = readFile(t, patch)
	if strings.Count(content, "token-helper:") != 1 || strings.Contains(content, `"gpt-test"`) {
		t.Fatalf("re-apply left residue:\n%s", content)
	}
	for _, st := range e.Detect() {
		if st.ID == ToolDeepSeek && (!st.Configured || st.CurrentModel != "gpt-test-2") {
			t.Fatalf("bad summary: %+v", st)
		}
	}
	// 恢复：两个文件逐字回到原样。
	if _, err := e.Restore(ToolDeepSeek); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, patch); got != original {
		t.Fatalf("patch restore mismatch:\n%s", got)
	}
	if got := readFile(t, cred); got != credOriginal {
		t.Fatalf("credentials restore mismatch:\n%s", got)
	}
}

func TestApplyDeepSeekHarnessFreshAndRestore(t *testing.T) {
	e := testEngine(t)
	t.Setenv("DSH_HOME", filepath.Join(e.HomeDir, "custom-dsh"))
	r := req
	r.Tool = ToolDeepSeek
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, e.dshCredentialsPath()); !strings.HasPrefix(got, "version: 1\nrefs:\n") {
		t.Fatalf("fresh credentials wrong:\n%s", got)
	}
	if _, err := e.Restore(ToolDeepSeek); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.ConfigPath(ToolDeepSeek)); !os.IsNotExist(err) {
		t.Fatal("restore should remove created patch file")
	}
	if _, err := os.Stat(e.dshCredentialsPath()); !os.IsNotExist(err) {
		t.Fatal("restore should remove created credentials file")
	}
}
