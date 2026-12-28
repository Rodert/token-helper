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
	// 优先级链：Gemini 无 Neon 时按链序选 Sonnet 5.5，不回退首个。
	if m, fb := ResolveModelInList(ToolGemini, "", list); m != "claude-sonnet-5-5" || fb {
		t.Fatal("must follow priority chain", m, fb)
	}
	// Claude 无 Sonnet 5.5、只有 GPT 时选 GPT 6.2 Sol（用户原话场景）。
	if m, fb := ResolveModelInList(ToolClaude, "claude-sonnet-5-5",
		[]string{"x", "openai/gpt-6.2-sol"}); m != "openai/gpt-6.2-sol" || fb {
		t.Fatal("claude without sonnet must pick gpt 6.2 sol", m, fb)
	}
	// 工具默认最高优先：Codex 列表同时有 Sonnet 与 GPT 时选 GPT。
	if m, _ := ResolveModelInList(ToolCodex, "",
		[]string{"claude-sonnet-5-5", "gpt-6.2-sol"}); m != "gpt-6.2-sol" {
		t.Fatal("tool default must win", m)
	}
	// 链序回退：DeepSeek 无 Flash 时依次 Gemini Neon 优先于 Kimi K3。
	if m, _ := ResolveModelInList(ToolDeepSeek, "",
		[]string{"moonshot/kimi-k3", "gemini-4-neon"}); m != "gemini-4-neon" {
		t.Fatal("chain order", m)
	}
	// 家族默认也在链内：只有 GLM-5.3 时选它（模糊匹配变体）。
	if m, fb := ResolveModelInList(ToolClaude, "",
		[]string{"zhipu/glm-5.3-air"}); m != "zhipu/glm-5.3-air" || fb {
		t.Fatal("glm in chain", m, fb)
	}
	// 全没有才回退列表首个并置 fellBack。
	if m, fb := ResolveModelInList(ToolClaude, "",
		[]string{"foo", "bar"}); m != "foo" || !fb {
		t.Fatal("must fallback first with flag", m, fb)
	}
	// 用户手动选的非默认模型保留，不被优先级链覆盖。
	if m, _ := ResolveModelInList(ToolClaude, "my-custom",
		[]string{"my-custom", "claude-sonnet-5-5"}); m != "my-custom" {
		t.Fatal("manual choice must win", m)
	}
	// 空列表回工具默认。
	if m, fb := ResolveModelInList(ToolGemini, "", nil); m != "gemini-4-neon" || fb {
		t.Fatal("empty list", m, fb)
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
