// Browser authorization login tests: state validation, one-time code
// exchange against a mock platform, expiry and replay rejection.
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// mockAuthPlatform 模拟授权小服务 + New API 账号接口。
func mockAuthPlatform(t *testing.T) *httptest.Server {
	t.Helper()
	used := map[string]bool{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/token-helper/exchange", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if used[in["code"]] {
			fmt.Fprint(w, `{"success":false,"message":"短码无效或已使用"}`)
			return
		}
		used[in["code"]] = true // 一次性：尝试即失效
		if in["code"] != "good-code" {
			fmt.Fprint(w, `{"success":false,"message":"短码已过期"}`)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":{"api_key":"sk-auth-key","base_url":"https://ai.silicogrove.com","model":"m1","session":{"user_id":7,"username":"alice","cookies":{"session":"sess-1"}}}}`)
	})
	mux.HandleFunc("/api/user/self", func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie("session")
		if err != nil || ck.Value != "sess-1" || r.Header.Get("New-Api-User") != "7" {
			fmt.Fprint(w, `{"success":false,"message":"unauthorized"}`)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":{"id":7,"username":"alice","quota":1000000,"used_quota":500000}}`)
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":500000,"quota_display_type":"CNY","usd_exchange_rate":7}}`)
	})
	return httptest.NewServer(mux)
}

func authTestEngine(t *testing.T) *Engine {
	t.Helper()
	dir := t.TempDir()
	return &Engine{HomeDir: dir, AppDir: dir + "/.token-helper", DisableKeyring: true}
}

func TestBrowserLoginFlow(t *testing.T) {
	srv := mockAuthPlatform(t)
	defer srv.Close()
	e := authTestEngine(t)

	start, err := e.StartBrowserLogin(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(start.URL)
	if u.Path != DefaultAuthPath || u.Query().Get("app") != "token-helper" ||
		!strings.HasPrefix(u.Query().Get("redirect_uri"), "http://127.0.0.1:") {
		t.Fatalf("授权 URL 不对: %s", start.URL)
	}
	state := u.Query().Get("state")
	if len(state) < 32 {
		t.Fatalf("state 熵不足: %q", state)
	}

	res, err := e.HandleDeeplink(context.Background(),
		"token-helper://auth?code=good-code&state="+state, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.APIKey != "sk-auth-key" || res.Account == nil || res.Account.Username != "alice" {
		t.Fatalf("授权结果不对: %+v", res)
	}
	if res.Account.Balance != 14 || res.Account.Used != 7 || res.Account.CurrencySymbol != "¥" {
		t.Fatalf("余额/累计换算不对: %+v", res.Account)
	}
	// 会话已建立：余额/令牌/分组走现有账号接口。
	if info, err := e.AccountSelf(context.Background()); err != nil || info.Username != "alice" {
		t.Fatalf("会话未建立: %v %+v", err, info)
	}
	// 同一回调重放：pending state 已消费，必须拒绝。
	if _, err := e.HandleDeeplink(context.Background(),
		"token-helper://auth?code=good-code&state="+state, ""); err == nil {
		t.Fatal("授权回调重放应被拒绝")
	}
}

func TestBrowserLoginStateMismatchAndExpiry(t *testing.T) {
	srv := mockAuthPlatform(t)
	defer srv.Close()
	e := authTestEngine(t)

	if _, err := e.StartBrowserLogin(srv.URL, "/custom/authorize"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.HandleDeeplink(context.Background(),
		"token-helper://auth?code=good-code&state=wrong-state-value", ""); err == nil ||
		!strings.Contains(err.Error(), "state") {
		t.Fatalf("state 不匹配应拒绝: %v", err)
	}

	start, err := e.StartBrowserLogin(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(start.URL)
	e.authMu.Lock()
	e.pendingAuth.expires = time.Now().Add(-time.Minute)
	e.authMu.Unlock()
	if _, err := e.HandleDeeplink(context.Background(),
		"token-helper://auth?code=good-code&state="+u.Query().Get("state"), ""); err == nil ||
		!strings.Contains(err.Error(), "超时") {
		t.Fatalf("授权超时应拒绝: %v", err)
	}

	// 过期/复用短码（服务端拒绝）透传可读错误。
	start, err = e.StartBrowserLogin(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ = url.Parse(start.URL)
	if _, err := e.HandleDeeplink(context.Background(),
		"token-helper://auth?code=expired-code&state="+u.Query().Get("state"), ""); err == nil ||
		!strings.Contains(err.Error(), "过期") {
		t.Fatalf("过期短码应报错: %v", err)
	}
}

func TestStartBrowserLoginValidation(t *testing.T) {
	e := authTestEngine(t)
	if _, err := e.StartBrowserLogin("http://evil.example.com", ""); err == nil {
		t.Fatal("非 https 平台应拒绝")
	}
	if _, err := e.StartBrowserLogin("https://ai.silicogrove.com", "https://evil.example.com/x"); err == nil {
		t.Fatal("绝对 URL 授权路径应拒绝")
	}
	start, err := e.StartBrowserLogin("", "")
	if err != nil || !strings.HasPrefix(start.URL, "https://ai.silicogrove.com/token-helper/authorize?") {
		t.Fatalf("默认平台应为 ai.silicogrove.com: %+v %v", start, err)
	}
	// auth 链接缺 state / 带明文 key 拒绝。
	for _, bad := range []string{
		"token-helper://auth?code=x",
		"token-helper://auth?code=x&state=abc&key=sk-secret",
	} {
		if _, err := ParseDeeplink(bad); err == nil {
			t.Fatalf("应拒绝: %s", bad)
		}
	}
}

func TestMigratePlatformURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                            DefaultPlatformURL,
		"https://ai.chongplus.plus":   DefaultPlatformURL,
		"https://api.chongplus.plus/": DefaultPlatformURL,
		"https://ai.silicogrove.com":  "https://ai.silicogrove.com",
		"https://example.com/custom/": "https://example.com/custom",
	} {
		if got := MigratePlatformURL(in); got != want {
			t.Errorf("MigratePlatformURL(%q)=%q want %q", in, got, want)
		}
	}
}

// 本地回环回调：授权页跳 127.0.0.1 随机端口，应用兑换后轮询拿到结果。
func TestBrowserLoginLoopbackCallback(t *testing.T) {
	srv := mockAuthPlatform(t)
	defer srv.Close()
	e := authTestEngine(t)
	start, err := e.StartBrowserLogin(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(start.URL)
	redirect := u.Query().Get("redirect_uri")
	state := u.Query().Get("state")
	resp, err := http.Get(redirect + "?code=good-code&state=" + state)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("回调应 200，得 %d", resp.StatusCode)
	}
	st := e.PollBrowserLogin()
	if !st.Done || st.Result == nil || st.Result.APIKey != "sk-auth-key" || st.Result.Account == nil {
		t.Fatalf("轮询应拿到兑换结果: %+v", st)
	}
	if e.PollBrowserLogin().Done {
		t.Fatal("结果应一次性消费")
	}
}
