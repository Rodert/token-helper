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
	e.ClaudeDesktopDir = filepath.Join(e.HomeDir, "AppSupport")
	r := req
	r.Tool = ToolClaudeDesktop
	r.BridgeToken, r.BridgePort = "th-bridge", DefaultBridgePort
	if _, err := e.Apply(r); err != nil {
		t.Fatal(err)
	}
	// 一键直接写入 3P profile 生效，零手动步骤。
	profile := readFile(t, e.claudeDesktopProfilePath())
	for _, want := range []string{
		`"inferenceProvider": "gateway"`,
		`"inferenceGatewayBaseUrl": "http://127.0.0.1:18969"`,
		`"inferenceGatewayApiKey": "th-bridge"`,
		`"labelOverride": "gpt-test"`,
	} {
		if !strings.Contains(profile, want) {
			t.Fatalf("3P profile missing %s:\n%s", want, profile)
		}
	}
	if content := readFile(t, e.ConfigPath(ToolClaudeDesktop)); !strings.Contains(content, `"deploymentMode": "3p"`) {
		t.Fatalf("deploymentMode 未写: %s", content)
	}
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
	if _, err := e.Restore(ToolClaudeDesktop); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.claudeDesktopProfilePath()); !os.IsNotExist(err) {
		t.Fatal("restore should remove 3P profile")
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
