package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCanonicalHost(t *testing.T) {
	s := &Server{}
	s.hosts.set([]string{"a.example.com", "b.example.com"}, "a.example.com")
	h := s.canonicalHost(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	cases := []struct {
		host, path string
		want       int
	}{
		{"a.example.com", "/", 200},          // 主域名
		{"b.example.com", "/forum", 200},     // 登记过的别名
		{"unknown.example.com", "/", 301},    // 没登记的域名跳主域名
		{"47.236.139.20", "/", 200},          // IP 直连放行，避免把站锁死
		{"47.236.139.20:8080", "/", 200},     // 带端口也算 IP
		{"[2001:db8::1]", "/", 200},          // IPv6 字面量
		{"unknown.example.com", "/api/admin/overview", 200}, // 后台接口放行
		{"unknown.example.com", "/api/health", 200},         // 健康检查放行
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", "http://"+c.host+c.path, nil)
		req.Host = c.host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != c.want {
			t.Errorf("%s %s: got %d want %d", c.host, c.path, w.Code, c.want)
		}
	}
}

func TestCanonicalHostNoDomains(t *testing.T) {
	s := &Server{}
	s.hosts.set(nil, "")
	h := s.canonicalHost(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest("GET", "http://anything.example/", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("没配域名时应全放行，got %d", w.Code)
	}
}
