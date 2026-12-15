package httpapi

import (
	"compress/gzip"
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"lr-bbs/internal/systemd"
)

// Run 按 tls 配置起服务。三种模式：
//
//	off   —— 明文，直接监听 listen（默认，前面什么都没有）
//	file  —— 自备证书，listen 只做跳转，listen_tls 上 HTTPS
//	auto  —— 进程内找 Let's Encrypt 签证书，落盘 data/certs，监听 80 上顺便应答 ACME 校验
//
// 三种都不需要 nginx：静态文件、压缩、缓存头、跳转全在进程里。
//
// 端口监听成功之后才调 onReady（systemd 下就是在这里发 READY=1），
// 然后阻塞到收到 SIGTERM/SIGINT：先停收新请求，给在处理的请求最多 20 秒收尾，
// 再让调用方关数据库。systemd stop 才不会把 WAL 留在半截上。
func (s *Server) Run(onReady func()) error {
	go s.autoPurge()
	h := s.canonicalHost(gzipMW(s.routes()))

	main := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	var (
		ln    net.Listener
		plain *http.Server
		err   error
	)

	switch s.Cfg.TLSMode {
	case "", "off":
		if ln, err = net.Listen("tcp", s.Cfg.Listen); err != nil {
			return err
		}
		log.Printf("明文监听 %s（tls 未开）", s.Cfg.Listen)

	case "file":
		if s.Cfg.TLSCert == "" || s.Cfg.TLSKey == "" {
			return fmt.Errorf("tls=file 需要同时配 tls_cert 和 tls_key")
		}
		cert, cerr := tls.LoadX509KeyPair(s.Cfg.TLSCert, s.Cfg.TLSKey)
		if cerr != nil {
			return fmt.Errorf("证书读不出来（%s / %s）: %w", s.Cfg.TLSCert, s.Cfg.TLSKey, cerr)
		}
		if ln, err = net.Listen("tcp", s.Cfg.ListenTLS); err != nil {
			return err
		}
		ln = tls.NewListener(ln, &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		})
		plain = &http.Server{Addr: s.Cfg.Listen, Handler: s.redirectHandler(), ReadHeaderTimeout: 10 * time.Second}
		log.Printf("HTTPS 监听 %s，明文 %s 只做跳转", s.Cfg.ListenTLS, s.Cfg.Listen)

	case "auto":
		hosts, primary := s.hosts.get()
		if len(hosts) == 0 {
			return fmt.Errorf("tls=auto 需要先在后台登记域名（或配 lr-bbs.conf 的 domain）")
		}
		m := &autocert.Manager{
			Prompt: autocert.AcceptTOS,
			Cache:  autocert.DirCache(s.certDir()),
			// 只给后台登记过的域名签证书，免得别人把域名解析过来白嫖 Let's Encrypt 配额
			HostPolicy: s.hostPolicy,
			Email:      s.Cfg.TLSEmail,
		}
		if ln, err = net.Listen("tcp", s.Cfg.ListenTLS); err != nil {
			return err
		}
		ln = tls.NewListener(ln, m.TLSConfig())
		// 80 端口同时干两件事：应答 ACME http-01 校验、把普通访问跳到 https
		plain = &http.Server{
			Addr:              s.Cfg.Listen,
			Handler:           m.HTTPHandler(s.redirectHandler()),
			ReadHeaderTimeout: 10 * time.Second,
		}
		log.Printf("HTTPS 监听 %s，证书自动签发（%s），明文 %s 做校验与跳转",
			s.Cfg.ListenTLS, primary, s.Cfg.Listen)

	default:
		return fmt.Errorf("tls 只能填 off / file / auto，当前是 %q", s.Cfg.TLSMode)
	}

	errc := make(chan error, 1)
	go func() { errc <- main.Serve(ln) }()
	if plain != nil {
		go func() {
			if err := plain.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Printf("明文端口 %s 退出：%v", plain.Addr, err)
			}
		}()
	}

	if onReady != nil {
		onReady()
	}
	log.Printf("%s 已在 %s 上服务", s.Cfg.SiteName, ln.Addr())

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sig)

	select {
	case err := <-errc:
		if err == nil || err == http.ErrServerClosed {
			return nil
		}
		return err

	case sg := <-sig:
		log.Printf("收到 %v，停止收新请求，等在处理的请求结束", sg)
		systemd.Stopping()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := main.Shutdown(ctx); err != nil {
			log.Printf("主端口关闭超时：%v", err)
		}
		if plain != nil {
			if err := plain.Shutdown(ctx); err != nil {
				log.Printf("明文端口关闭超时：%v", err)
			}
		}
		log.Printf("已停止")
		return nil
	}
}

// redirectHandler 只处理「没走 TLS」的请求：一律跳到 https。
// /api/health 放行，否则监控和探活会被 301 带走。
func (s *Server) redirectHandler() http.Handler {
	_, host := s.hosts.get()
	if host == "" {
		host = normHost(s.Cfg.Domain)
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

// certDir 是 Let's Encrypt 证书的落盘目录：配置了就用配置的，
// 没配就放在库文件旁边（同一份可变数据目录，备份时一起走）。
func (s *Server) certDir() string {
	if s.Cfg.CertDir != "" {
		return s.Cfg.CertDir
	}
	return filepath.Join(filepath.Dir(s.Cfg.DB), "certs")
}
