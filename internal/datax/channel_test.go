package datax

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/auth"
)

func testIssuer(t *testing.T) *auth.TokenIssuer {
	t.Helper()
	ti, err := auth.NewTokenIssuer("0123456789abcdef0123456789abcdef0123456789")
	if err != nil {
		t.Fatal(err)
	}
	return ti
}

func appErrCode(t *testing.T, err error) string {
	t.Helper()
	ae, ok := err.(*apps.Error)
	if !ok {
		t.Fatalf("期望 *apps.Error，得到 %T: %v", err, err)
	}
	return ae.Code
}

func TestRenderFilter(t *testing.T) {
	cases := []struct {
		name    string
		f       Filter
		wantK   string
		wantV   string
		wantErr string
	}{
		{"eq", Filter{Col: "title", Op: "eq", Value: "abc"}, "title", "eq.abc", ""},
		{"like", Filter{Col: "title", Op: "like", Value: "*报告*"}, "title", "like.*报告*", ""},
		{"in普通", Filter{Col: "id", Op: "in", Value: []any{1, 2}}, "id", "in.(1,2)", ""},
		{"in特殊字符", Filter{Col: "title", Op: "in", Value: []any{"a,b", "c(d)"}}, "title", `in.("a,b","c(d)")`, ""},
		{"is null", Filter{Col: "done", Op: "is", Value: "null"}, "done", "is.null", ""},
		{"列名非法", Filter{Col: "Bad Col", Op: "eq", Value: 1}, "", "", "VALIDATION"},
		{"op非法", Filter{Col: "title", Op: "drop", Value: 1}, "", "", "VALIDATION"},
		{"in空数组", Filter{Col: "id", Op: "in", Value: []any{}}, "", "", "VALIDATION"},
		{"is非法值", Filter{Col: "done", Op: "is", Value: "yes"}, "", "", "VALIDATION"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k, v, err := RenderFilter(c.f)
			if c.wantErr != "" {
				if err == nil || appErrCode(t, err) != c.wantErr {
					t.Fatalf("期望错误 %s，得到 %v", c.wantErr, err)
				}
				return
			}
			if err != nil || k != c.wantK || v != c.wantV {
				t.Fatalf("得到 (%q,%q,%v)，期望 (%q,%q,nil)", k, v, err, c.wantK, c.wantV)
			}
		})
	}
}

func TestPgrstError(t *testing.T) {
	cases := []struct {
		status int
		body   string
		code   string
	}{
		{401, `{"message":"JWT expired"}`, "FORBIDDEN_APP"},
		{403, `{"message":"permission denied"}`, "FORBIDDEN_APP"},
		{404, `{"code":"PGRST205","message":"Could not find the table"}`, "NOT_FOUND"},
		{400, `{"message":"invalid input","details":"bad uuid"}`, "VALIDATION"},
	}
	for _, c := range cases {
		err := PgrstError(c.status, []byte(c.body))
		if appErrCode(t, err) != c.code {
			t.Fatalf("status %d 期望 %s，得到 %v", c.status, c.code, err)
		}
	}
	if err := PgrstError(400, []byte(`{"message":"m","details":"d"}`)); !strings.Contains(err.Error(), "（d）") {
		t.Fatalf("details 未拼接：%v", err)
	}
}

func TestCallHeadersAndCount(t *testing.T) {
	var gotPrefer, gotAcceptProfile, gotContentProfile, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPrefer = r.Header.Get("Prefer")
		gotAcceptProfile = r.Header.Get("Accept-Profile")
		gotContentProfile = r.Header.Get("Content-Profile")
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Range", "0-0/42")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`[{"id":1}]`))
	}))
	defer srv.Close()
	ti := testIssuer(t)
	client := srv.Client()

	// 不带 count：Prefer 与 M1 完全一致，total=-1。
	status, body, total, err := Call(context.Background(), client, srv.URL, ti, 7, "demo", http.MethodGet, "todos", url.Values{"limit": []string{"1"}}, nil)
	if err != nil || status != 200 || string(body) != `[{"id":1}]` || total != -1 {
		t.Fatalf("无 count 调用异常：%d %s total=%d err=%v", status, body, total, err)
	}
	if gotPrefer != "return=representation" || gotAcceptProfile != "app_demo" || gotContentProfile != "app_demo" || !strings.HasPrefix(gotAuth, "Bearer ") {
		t.Fatalf("头不符合契约：prefer=%q accept=%q content=%q auth=%q", gotPrefer, gotAcceptProfile, gotContentProfile, gotAuth)
	}

	// 带 count：Prefer 追加 count=exact，total 取自 Content-Range。
	status, _, total, err = Call(context.Background(), client, srv.URL, ti, 7, "demo", http.MethodGet, "todos", nil, nil, WithCount())
	if err != nil || status != 200 || total != 42 {
		t.Fatalf("count 调用异常：%d total=%d err=%v", status, total, err)
	}
	if gotPrefer != "return=representation, count=exact" {
		t.Fatalf("count Prefer 不符：%q", gotPrefer)
	}
}

func TestCallPGRST205Retry(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"code":"PGRST205","message":"schema cache"}`))
			return
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	start := time.Now()
	status, _, _, err := Call(context.Background(), srv.Client(), srv.URL, testIssuer(t), 7, "demo", http.MethodGet, "todos", nil, nil)
	if err != nil || status != 200 || hits.Load() != 2 {
		t.Fatalf("重试异常：status=%d hits=%d err=%v", status, hits.Load(), err)
	}
	if time.Since(start) < 150*time.Millisecond {
		t.Fatal("PGRST205 重试应有退避间隔")
	}
}

func TestParseContentRangeTotal(t *testing.T) {
	cases := map[string]int64{"0-19/123": 123, "*/0": 0, "": -1, "0-9/*": -1, "bad": -1}
	for in, want := range cases {
		if got := parseContentRangeTotal(in); got != want {
			t.Fatalf("%q 期望 %d，得到 %d", in, want, got)
		}
	}
}
