package httpapi

import (
	"compress/gzip"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/acme/autocert"
)

// Run 按 tls 配置起服务。三种模式：
//   off   —— 明文，直接监听 listen（默认，前面什么都没有）
//   file  —— 自备证书，listen 只做跳转，listen_tls 上 HTTPS
//   auto  —— 进程内找 Let's Encrypt 签证书，落盘 data/certs，监听 80 上顺便应答 ACME 校验
//
// 三种都不需要 nginx：静态文件、压缩、缓存头、跳转全在进程里。
func (s *Server) Run() error {
	go s.autoPurge()
	h := s.canonicalHost(gzipMW(s.routes()))

	switch s.Cfg.TLSMode {
	case "", "off":
		log.Printf("明文监听 %s（tls 未开）", s.Cfg.Listen)
		return http.ListenAndServe(s.Cfg.Listen, h)

	case "file":
		if s.Cfg.TLSCert == "" || s.Cfg.TLSKey == "" {
			return fmt.Errorf("tls=file 需要同时配 tls_cert 和 tls_key")
		}
		go s.servePlain(s.Cfg.Listen, s.redirectHandler())
		log.Printf("HTTPS 监听 %s，明文 %s 只做跳转", s.Cfg.ListenTLS, s.Cfg.Listen)
		return http.ListenAndServeTLS(s.Cfg.ListenTLS, s.Cfg.TLSCert, s.Cfg.TLSKey, h)

	case "auto":
		if s.Cfg.Domain == "" {
			return fmt.Errorf("tls=auto 需要先配 domain（证书要按域名签）")
		}
		m := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			Cache:      autocert.DirCache("data/certs"),
			HostPolicy: autocert.HostWhitelist(s.Cfg.Domain),
			Email:      s.Cfg.TLSEmail,
		}
		// 80 端口同时干两件事：应答 ACME http-01 校验、把普通访问跳到 https
		go s.servePlain(s.Cfg.Listen, m.HTTPHandler(s.redirectHandler()))
		log.Printf("HTTPS 监听 %s，证书自动签发（%s），明文 %s 做校验与跳转",
			s.Cfg.ListenTLS, s.Cfg.Domain, s.Cfg.Listen)
		srv := &http.Server{
			Addr:              s.Cfg.ListenTLS,
			Handler:           h,
			TLSConfig:         m.TLSConfig(),
			ReadHeaderTimeout: 10 * time.Second,
		}
		return srv.ListenAndServeTLS("", "")

	default:
		return fmt.Errorf("tls 只能填 off / file / auto，当前是 %q", s.Cfg.TLSMode)
	}
}

func (s *Server) servePlain(addr string, h http.Handler) {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Printf("明文端口 %s 退出：%v", addr, err)
	}
}

// redirectHandler 只处理「没走 TLS」的请求：一律跳到 https。
// /api/health 放行，否则监控和探活会被 301 带走。
func (s *Server) redirectHandler() http.Handler {
	host := s.Cfg.Domain
	if host == "" {
		host = ""
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			s.routes().ServeHTTP(w, r)
			return
		}
		if host == "" {
			http.Error(w, "这个端口只接受 HTTPS", http.StatusUpgradeRequired)
			return
		}
		http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusMovedPermanently)
	})
}

// canonicalHost 把非规范域名 301 到 domain。开着 TLS 时才启用，否则明文用 IP 访问会被跳走。
func (s *Server) canonicalHost(next http.Handler) http.Handler {
	if s.Cfg.Domain == "" || s.Cfg.TLSMode == "" || s.Cfg.TLSMode == "off" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			next.ServeHTTP(w, r)
			return
		}
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if !strings.EqualFold(host, s.Cfg.Domain) {
			http.Redirect(w, r, "https://"+s.Cfg.Domain+r.URL.RequestURI(), http.StatusMovedPermanently)
			return
		}
		next.ServeHTTP(w, r)
	})
}

var compressibleTypes = []string{
	"text/html", "text/plain", "text/css", "text/xml", "text/javascript",
	"application/json", "application/javascript", "application/xml",
	"application/rss+xml", "image/svg+xml",
}

func compressible(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	for _, t := range compressibleTypes {
		if ct == t {
			return true
		}
	}
	return false
}

type gzipWriter struct {
	http.ResponseWriter
	gz       *gzip.Writer
	decided  bool
	compress bool
}

func (g *gzipWriter) decide() {
	if g.decided {
		return
	}
	g.decided = true
	if g.Header().Get("Content-Encoding") != "" || !compressible(g.Header().Get("Content-Type")) {
		return
	}
	g.compress = true
	g.Header().Del("Content-Length")
	g.Header().Set("Content-Encoding", "gzip")
	g.Header().Add("Vary", "Accept-Encoding")
	g.gz = gzip.NewWriter(g.ResponseWriter)
}

func (g *gzipWriter) WriteHeader(code int) {
	g.decide()
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipWriter) Write(b []byte) (int, error) {
	g.decide()
	if g.compress {
		return g.gz.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func (g *gzipWriter) Flush() {
	if g.gz != nil {
		g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipWriter) Close() {
	if g.gz != nil {
		g.gz.Close()
	}
}

// gzipMW 顺手替代 nginx 的 gzip：只压文本类，Range 请求和 HEAD 不压。
func gzipMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead ||
			r.Header.Get("Range") != "" ||
			!strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipWriter{ResponseWriter: w}
		defer gw.Close()
		next.ServeHTTP(gw, r)
	})
}