package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// mock New API: session cookie + New-Api-User header required.
func mockNewAPI(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	authed := func(r *http.Request) bool {
		ck, err := r.Cookie("session")
		return err == nil && ck.Value == "sess-1" && r.Header.Get("New-Api-User") == "7"
	}
	mux.HandleFunc("/api/user/self", func(w http.ResponseWriter, r *http.Request) {
		if !authed(r) {
			fmt.Fprint(w, `{"success":false,"message":"unauthorized"}`)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":{"id":7,"username":"alice","quota":1000000,"used_quota":500000}}`)
	})
	mux.HandleFunc("/api/token/", func(w http.ResponseWriter, r *http.Request) {
		if !authed(r) {
			fmt.Fprint(w, `{"success":false,"message":"unauthorized"}`)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":[{"id":3,"name":"token-helper","key":"sk-****","status":1,"group":"codex"}]}`)
	})
	mux.HandleFunc("/api/token/3/key", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"success":true,"data":{"key":"sk-real-key"}}`)
	})
	return httptest.NewServer(mux)
}

func testServer(newAPI string) *server {
	return &server{
		cfg:     config{newAPI: newAPI, publicBase: "https://ai.example.com", defaultModel: "m1", loginPath: "/login", codeTTL: 5 * time.Minute},
		store:   newCodeStore(),
		limiter: &limiter{hits: map[string][]time.Time{}, limit: 100, window: time.Minute, now: time.Now},
		client:  &http.Client{Timeout: 5 * time.Second},
	}
}

func confirm(t *testing.T, srv *httptest.Server, state string, withCookie bool) (int, map[string]any) {
	t.Helper()
	body := fmt.Sprintf(`{"state":%q,"app":"token-helper","user_id":7}`, state)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/token-helper/authorize/confirm", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if withCookie {
		req.AddCookie(&http.Cookie{Name: "session", Value: "sess-1"})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func exchange(t *testing.T, srv *httptest.Server, code, state string) (int, map[string]any) {
	t.Helper()
	body := fmt.Sprintf(`{"code":%q,"state":%q,"app":"token-helper"}`, code, state)
	resp, err := http.Post(srv.URL+"/api/token-helper/exchange", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func codeFromRedirect(t *testing.T, out map[string]any) string {
	t.Helper()
	redirect, _ := out["redirect"].(string)
	if !strings.HasPrefix(redirect, "token-helper://auth?code=") {
		t.Fatalf("redirect 不合法: %v", out)
	}
	if strings.Contains(redirect, "sk-") {
		t.Fatal("deeplink 不得含明文 Key")
	}
	parts := strings.SplitN(strings.SplitN(redirect, "code=", 2)[1], "&", 2)
	return parts[0]
}

func TestAuthorizeExchangeFlow(t *testing.T) {
	api := mockNewAPI(t)
	defer api.Close()
	srv := httptest.NewServer(testServer(api.URL).routes())
	defer srv.Close()

	state := "state-0123456789abcdef"
	status, out := confirm(t, srv, state, true)
	if status != http.StatusOK {
		t.Fatalf("confirm 应成功: %d %v", status, out)
	}
	code := codeFromRedirect(t, out)

	status, out = exchange(t, srv, code, state)
	if status != http.StatusOK || out["success"] != true {
		t.Fatalf("exchange 应成功: %d %v", status, out)
	}
	data := out["data"].(map[string]any)
	if data["api_key"] != "sk-real-key" || data["base_url"] != "https://ai.example.com" {
		t.Fatalf("兑换内容不对: %v", data)
	}
	sess := data["session"].(map[string]any)
	if sess["user_id"].(float64) != 7 || sess["username"] != "alice" {
		t.Fatalf("会话内容不对: %v", sess)
	}

	// 复用同一短码必须拒绝（一次性）。
	status, _ = exchange(t, srv, code, state)
	if status == http.StatusOK {
		t.Fatal("短码复用应被拒绝")
	}
}

func TestExchangeStateMismatchAndExpiry(t *testing.T) {
	api := mockNewAPI(t)
	defer api.Close()
	s := testServer(api.URL)
	srv := httptest.NewServer(s.routes())
	defer srv.Close()

	state := "state-0123456789abcdef"
	_, out := confirm(t, srv, state, true)
	code := codeFromRedirect(t, out)
	if status, _ := exchange(t, srv, code, "wrong-state-0123456789"); status == http.StatusOK {
		t.Fatal("state 不匹配应被拒绝")
	}
	// 失败尝试后短码即失效，正确 state 也不能再用。
	if status, _ := exchange(t, srv, code, state); status == http.StatusOK {
		t.Fatal("失败尝试后短码应失效")
	}

	// 过期短码拒绝。
	_, out = confirm(t, srv, state, true)
	code = codeFromRedirect(t, out)
	s.store.mu.Lock()
	for _, g := range s.store.grants {
		g.expires = time.Now().Add(-time.Minute)
	}
	s.store.mu.Unlock()
	if status, _ := exchange(t, srv, code, state); status == http.StatusOK {
		t.Fatal("过期短码应被拒绝")
	}
}

func TestConfirmRequiresLogin(t *testing.T) {
	api := mockNewAPI(t)
	defer api.Close()
	srv := httptest.NewServer(testServer(api.URL).routes())
	defer srv.Close()
	if status, _ := confirm(t, srv, "state-0123456789abcdef", false); status != http.StatusUnauthorized {
		t.Fatalf("未登录 confirm 应 401，得 %d", status)
	}
}

// Current New API: no session cookie reaches /confirm (refresh cookie is
// HttpOnly and path-scoped to /api/user/auth); the page refreshes and
// sends a Bearer access token instead. Confirm must accept that alone.
func TestConfirmWithBearerOnly(t *testing.T) {
	mux := http.NewServeMux()
	authed := func(r *http.Request) bool {
		return r.Header.Get("Authorization") == "Bearer jwt-1" && r.Header.Get("New-Api-User") == ""
	}
	mux.HandleFunc("/api/user/self", func(w http.ResponseWriter, r *http.Request) {
		if !authed(r) {
			fmt.Fprint(w, `{"success":false,"message":"unauthorized"}`)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":{"id":7,"username":"alice"}}`)
	})
	mux.HandleFunc("/api/token/", func(w http.ResponseWriter, r *http.Request) {
		if !authed(r) {
			fmt.Fprint(w, `{"success":false,"message":"unauthorized"}`)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":[{"id":3,"name":"token-helper","key":"sk-real-key","status":1}]}`)
	})
	api := httptest.NewServer(mux)
	defer api.Close()
	srv := httptest.NewServer(testServer(api.URL).routes())
	defer srv.Close()

	state := "state-bearer-0123456789"
	body := fmt.Sprintf(`{"state":%q,"app":"token-helper","access_token":"jwt-1"}`, state)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/token-helper/authorize/confirm", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "new_api_has_session", Value: "1"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Bearer confirm 应成功: %d %v", resp.StatusCode, out)
	}
	code := codeFromRedirect(t, out)
	status, out := exchange(t, srv, code, state)
	if status != http.StatusOK {
		t.Fatalf("exchange 应成功: %d %v", status, out)
	}
	sess := out["data"].(map[string]any)["session"].(map[string]any)
	if sess["access_token"] != "jwt-1" {
		t.Fatalf("会话应带 access_token 供应用查余额/分组: %v", sess)
	}
}

func TestValidRedirectURI(t *testing.T) {
	for _, ok := range []string{"token-helper://auth", "http://127.0.0.1:49152/auth", "http://localhost:8080/auth"} {
		if !validRedirectURI(ok) {
			t.Errorf("应允许 %s", ok)
		}
	}
	for _, bad := range []string{"https://evil.example/auth", "http://127.0.0.1:8080/other", "http://127.0.0.1/auth", "http://127.0.0.1:8080/auth?x=1", "token-helper://configure"} {
		if validRedirectURI(bad) {
			t.Errorf("应拒绝 %s", bad)
		}
	}
}
