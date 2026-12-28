// Group-selected per-tool key creation against a mock New API platform.
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 选分组自动建 Key：首次创建专属令牌并存专属 Key；再次选同组复用不
// 重复创建；换组切换同一令牌分组；手动改 Key 后分组记录清除。
func TestEnsureToolGroupKeyMock(t *testing.T) {
	type tok struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Group  string `json:"group"`
		Status int    `json:"status"`
	}
	var tokens []tok
	creates := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "sess-1", Path: "/"})
		fmt.Fprint(w, `{"success":true,"data":{"id":7,"username":"alice","quota":1000000,"used_quota":0}}`)
	})
	mux.HandleFunc("/api/user/self", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"success":true,"data":{"id":7,"username":"alice","quota":1000000,"used_quota":0}}`)
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":500000,"quota_display_type":"USD"}}`)
	})
	mux.HandleFunc("/api/token/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/token/":
			var in struct {
				Name  string `json:"name"`
				Group string `json:"group"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			creates++
			tokens = append(tokens, tok{ID: int64(len(tokens) + 1), Name: in.Name, Group: in.Group, Status: 1})
			fmt.Fprint(w, `{"success":true,"message":""}`)
		case r.Method == http.MethodPut && r.URL.Path == "/api/token/":
			var in struct {
				ID    int64  `json:"id"`
				Group string `json:"group"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			for i := range tokens {
				if tokens[i].ID == in.ID {
					tokens[i].Group = in.Group
				}
			}
			fmt.Fprint(w, `{"success":true,"message":""}`)
		case strings.HasSuffix(r.URL.Path, "/key"):
			fmt.Fprint(w, `{"success":true,"data":{"key":"sk-group-key-1234"}}`)
		case r.Method == http.MethodGet && r.URL.Path != "/api/token/":
			// 令牌详情（SwitchTokenGroup 保留字段用）
			fmt.Fprint(w, `{"success":true,"data":{"id":1,"name":"token-helper-claude-code","status":1,"group":"default","unlimited_quota":true,"remain_quota":0,"expired_time":-1,"model_limits_enabled":false,"model_limits":"","allow_ips":""}}`)
		default:
			raw, _ := json.Marshal(tokens)
			fmt.Fprintf(w, `{"success":true,"data":%s}`, raw)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	e := testEngine(t)
	if _, err := e.Login(context.Background(), srv.URL, "alice", "pw"); err != nil {
		t.Fatal(err)
	}
	r1, err := e.EnsureToolGroupKey(context.Background(), ToolClaude, "codex-pro")
	if err != nil || !r1.Created || r1.Group != "codex-pro" || r1.TokenName != "token-helper-claude-code" {
		t.Fatalf("首次选分组应创建专属令牌: %+v %v", r1, err)
	}
	if strings.Contains(r1.KeyMasked, "group-key") {
		t.Fatalf("结果不应含明文 Key: %+v", r1)
	}
	s, _ := e.LoadSettings()
	if s.ToolKeys["claude-code"] != "sk-group-key-1234" || s.ToolGroups["claude-code"] != "codex-pro" || s.ToolTokenIDs["claude-code"] != r1.TokenID {
		t.Fatalf("专属 Key/分组/令牌 ID 应持久化: %+v", s)
	}
	r2, err := e.EnsureToolGroupKey(context.Background(), ToolClaude, "codex-pro")
	if err != nil || r2.Created || creates != 1 || r2.TokenID != r1.TokenID {
		t.Fatalf("再次选同组应复用不重复创建: %+v creates=%d %v", r2, creates, err)
	}
	r3, err := e.EnsureToolGroupKey(context.Background(), ToolClaude, "default")
	if err != nil || r3.Created || creates != 1 || tokens[0].Group != "default" {
		t.Fatalf("换组应切换同一令牌分组: %+v tokens=%+v %v", r3, tokens, err)
	}
	if _, err := e.EnsureToolGroupKey(context.Background(), ToolID("nope"), "default"); err == nil {
		t.Fatal("未知工具应报错")
	}
	// 手动改专属 Key 后分组记录清除，界面不再误示分组来源。
	if err := e.SaveToolKey(ToolClaude, "sk-manual-9999"); err != nil {
		t.Fatal(err)
	}
	s, _ = e.LoadSettings()
	if s.ToolGroups["claude-code"] != "" || s.ToolTokenIDs["claude-code"] != 0 {
		t.Fatalf("手动 Key 后分组记录应清除: %+v", s.ToolGroups)
	}
}

func TestDefaultBaseURLFixed(t *testing.T) {
	if DefaultBaseURL != "https://ai.silicogrove.com" || len(BuiltinNodes) != 1 || BuiltinNodes[0].BaseURL != DefaultBaseURL {
		t.Fatalf("接入点应固定 silicogrove: %s %+v", DefaultBaseURL, BuiltinNodes)
	}
}
