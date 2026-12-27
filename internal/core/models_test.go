package core

import "testing"

func TestDefaultToolModels(t *testing.T) {
	want := map[ToolID]string{
		ToolClaude: "claude-sonnet-5-5", ToolClaudeDesktop: "claude-sonnet-5-5",
		ToolCodex: "gpt-6.2-sol", ToolGemini: "gemini-4-neon", ToolDeepSeek: "deepseek-flash",
	}
	for tool, m := range want {
		if got := DefaultModelFor(tool); got != m {
			t.Errorf("%s default=%s want %s", tool, got, m)
		}
	}
	s := &Settings{ToolModels: map[string]string{"codex": "custom-x"}}
	if s.ResolveToolModel(ToolCodex) != "custom-x" {
		t.Fatal("user choice must win")
	}
	if s.ResolveToolModel(ToolGemini) != "gemini-4-neon" {
		t.Fatal("fallback to default")
	}
}

func TestResolveModelInList(t *testing.T) {
	list := []string{"a", "claude-sonnet-5-5"}
	if m, fb := ResolveModelInList(ToolClaude, "", list); m != "claude-sonnet-5-5" || fb {
		t.Fatal(m)
	}
	if m, fb := ResolveModelInList(ToolCodex, "a", list); m != "a" || fb {
		t.Fatal(m)
	}
	if m, fb := ResolveModelInList(ToolGemini, "", list); m != "a" || !fb {
		t.Fatal("must fallback first with flag")
	}
}

func TestMatchPreferredModel(t *testing.T) {
	list := []string{"moonshot/kimi-k3-0905", "x-ai/grok-4.7-fast", "zhipu/glm-5.3-air"}
	if MatchPreferredModel("kimi", list) != list[0] {
		t.Fatal("kimi")
	}
	if MatchPreferredModel("grok", list) != list[1] {
		t.Fatal("grok")
	}
	if MatchPreferredModel("glm", list) != list[2] {
		t.Fatal("glm")
	}
	if MatchPreferredModel("kimi", []string{"gpt-x"}) != "" {
		t.Fatal("none")
	}
}
