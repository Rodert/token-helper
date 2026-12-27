package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTokenUsageAccountScope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/usage/token/":
			if r.Header.Get("Authorization") != "Bearer sk-test" {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"code":true,"data":{"name":"t1","total_used":1000000,"total_available":2000000,"unlimited_quota":true,"user_quota":{"total_used":3500000,"total_available":7140000}}}`))
		case "/api/status":
			w.Write([]byte(`{"success":true,"data":{"quota_per_unit":500000,"quota_display_type":"CNY","usd_exchange_rate":1}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	info, err := TokenUsage(context.Background(), srv.URL, "sk-test")
	if err != nil {
		t.Fatal(err)
	}
	if !info.AccountScope || info.CurrencySymbol != "¥" {
		t.Fatalf("scope/currency: %+v", info)
	}
	if info.Balance != 14.28 || info.Used != 7 {
		t.Fatalf("balance/used: %v %v", info.Balance, info.Used)
	}
}

func TestTokenUsageTokenScopeAndFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/usage/token") {
			w.Write([]byte(`{"code":true,"data":{"name":"t2","total_used":500000,"total_available":1500000,"unlimited_quota":false}}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer srv.Close()
	info, err := TokenUsage(context.Background(), srv.URL, "sk-x")
	if err != nil || info.AccountScope || info.Balance != 3 || info.Used != 1 {
		t.Fatalf("token scope: %+v err=%v", info, err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer bad.Close()
	if _, err := TokenUsage(context.Background(), bad.URL, "sk-x"); err == nil {
		t.Fatal("expected error on 401 (caller stays silent)")
	}
}
