package httpapi

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// 域名白名单在内存里存一份，后台增删改时刷新。
// 不每次打库是因为每个静态资源请求都会过这里。
type hostCache struct {
	mu      sync.RWMutex
	hosts   []string
	primary string
	loaded  time.Time
}

func (c *hostCache) get() ([]string, string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.hosts, c.primary
}

func (c *hostCache) set(hosts []string, primary string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hosts, c.primary, c.loaded = hosts, primary, time.Now()
}

// normHost 统一成小写、去端口、去结尾点。带端口的 Host 在 :443 与非标端口时都会出现。
func normHost(h string) string {
	h = strings.TrimSpace(strings.ToLower(h))
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.TrimSuffix(h, ".")
}

// loadHosts 从 domains 表读一遍。表空时退回 lr-bbs.conf 的 domain，两边都空就不做域名校验。
func (s *Server) loadHosts() {
	rows, err := s.Store.DB.Query(`SELECT host, is_primary FROM domains ORDER BY is_primary DESC, id`)
	if err != nil {
		return
	}
	defer rows.Close()
	var hosts []string
	var primary string
	for rows.Next() {
		var h string
		var p int64
		if rows.Scan(&h, &p) == nil && h != "" {
			hosts = append(hosts, normHost(h))
			if p == 1 {
				primary = normHost(h)
			}
		}
	}
	if len(hosts) == 0 && s.Cfg.Domain != "" {
		hosts = []string{normHost(s.Cfg.Domain)}
		primary = normHost(s.Cfg.Domain)
	}
	// 表里有域名但没人被设成主域名时，拿第一个顶上，否则跳转没目标
	if primary == "" && len(hosts) > 0 {
		primary = hosts[0]
	}
	s.hosts.set(hosts, primary)
}

// hostAllowed 给 autocert 的 HostPolicy 用：只有登记过的域名才允许签证书，
// 否则任何人都能把域名解析过来让这台机器替他申请 Let's Encrypt 配额。
func (s *Server) hostAllowed(h string) bool {
	hosts, _ := s.hosts.get()
	if len(hosts) == 0 {
		return s.Cfg.Domain == "" || strings.EqualFold(normHost(h), normHost(s.Cfg.Domain))
	}
	h = normHost(h)
	for _, x := range hosts {
		if x == h {
			return true
		}
	}
	return false
}

func (s *Server) hostPolicy(_ context.Context, host string) error {
	if s.hostAllowed(host) {
		return nil
	}
	return fmt.Errorf("域名 %q 没有在后台登记，拒绝签发证书", host)
}

// canonicalHost 把没登记过的 Host 301 到主域名，同一个站不会因为域名不同被收两遍。
// 没配任何域名时整体放行，保持旧的明文 IP 访问行为。
func (s *Server) canonicalHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hosts, primary := s.hosts.get()
		if len(hosts) == 0 || primary == "" {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/api/health" {
			next.ServeHTTP(w, r)
			return
		}
		h := normHost(r.Host)
		// 本机回环永远放行：否则后台一登记域名，运维自己就被跳到那个域名上了，
		// 万一名词还没解析，就只能进服务器改库。systemd 的健康检查也走这里。
		if h == "localhost" || h == "127.0.0.1" || h == "::1" {
			next.ServeHTTP(w, r)
			return
		}
		// IP 直连和后台接口一律放行：登记了一个还没解析的域名当主域名时，
		// 如果连 IP 也 301 过去，整站和后台会一起锁死，只能上机器改库。
		if net.ParseIP(strings.Trim(h, "[]")) != nil || strings.HasPrefix(r.URL.Path, "/api/admin/") {
			next.ServeHTTP(w, r)
			return
		}
		for _, x := range hosts {
			if x == h {
				next.ServeHTTP(w, r)
				return
			}
		}
		scheme := "https"
		if s.Cfg.TLSMode == "" || s.Cfg.TLSMode == "off" {
			scheme = "http"
		}
		http.Redirect(w, r, scheme+"://"+primary+r.URL.RequestURI(), http.StatusMovedPermanently)
	})
}