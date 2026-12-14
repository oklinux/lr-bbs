package config

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Listen      string
	DB          string
	Static      string
	Upload      string
	SiteName    string
	BaseURL     string
	Domain      string
	ListenTLS   string
	TLSMode     string
	TLSCert     string
	TLSKey      string
	TLSEmail    string
	SessionKey  string
	DevGroup    int64
	EditorGroup int64
	MaxUploadMB int64
}

func Default() Config {
	return Config{
		Listen:      "0.0.0.0:8087",
		DB:          "data/ofm.db",
		Static:      "web/dist",
		Upload:      "data/uploads",
		SiteName:    "Linux人社区",
		BaseURL:     "",
		Domain:      "",
		ListenTLS:   "0.0.0.0:443",
		TLSMode:     "off",
		TLSCert:     "",
		TLSKey:      "",
		TLSEmail:    "",
		SessionKey:  "data/session.key",
		DevGroup:    1,
		EditorGroup: 2,
		MaxUploadMB: 32,
	}
}

func Load(path string) (Config, error) {
	c := Default()
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			applyEnv(&c)
			return c, nil
		}
		return c, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "listen":
			c.Listen = v
		case "db":
			c.DB = v
		case "static":
			c.Static = v
		case "upload":
			c.Upload = v
		case "site_name":
			c.SiteName = v
		case "base_url":
			c.BaseURL = v
		case "domain":
			c.Domain = v
		case "listen_tls":
			c.ListenTLS = v
		case "tls":
			c.TLSMode = strings.ToLower(v)
		case "tls_cert":
			c.TLSCert = v
		case "tls_key":
			c.TLSKey = v
		case "tls_email":
			c.TLSEmail = v
		case "session_key":
			c.SessionKey = v
		case "dev_group":
			c.DevGroup, _ = strconv.ParseInt(v, 10, 64)
		case "editor_group":
			c.EditorGroup, _ = strconv.ParseInt(v, 10, 64)
		case "max_upload_mb":
			c.MaxUploadMB, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	applyEnv(&c)
	return c, sc.Err()
}

func applyEnv(c *Config) {
	m := map[string]string{
		"OFM_LISTEN":       "listen",
		"OFM_DB":           "db",
		"OFM_STATIC":       "static",
		"OFM_UPLOAD":       "upload",
		"OFM_SITE_NAME":    "site_name",
		"OFM_BASE_URL":     "base_url",
		"OFM_DOMAIN":       "domain",
		"OFM_LISTEN_TLS":   "listen_tls",
		"OFM_TLS":          "tls",
		"OFM_TLS_CERT":     "tls_cert",
		"OFM_TLS_KEY":      "tls_key",
		"OFM_TLS_EMAIL":    "tls_email",
		"OFM_SESSION_KEY":  "session_key",
		"OFM_DEV_GROUP":    "dev_group",
		"OFM_EDITOR_GROUP": "editor_group",
	}
	for env, key := range m {
		v := os.Getenv(env)
		if v == "" {
			continue
		}
		switch key {
		case "listen":
			c.Listen = v
		case "db":
			c.DB = v
		case "static":
			c.Static = v
		case "upload":
			c.Upload = v
		case "site_name":
			c.SiteName = v
		case "base_url":
			c.BaseURL = v
		case "session_key":
			c.SessionKey = v
		case "dev_group":
			c.DevGroup, _ = strconv.ParseInt(v, 10, 64)
		case "editor_group":
			c.EditorGroup, _ = strconv.ParseInt(v, 10, 64)
		case "domain":
			c.Domain = v
		case "listen_tls":
			c.ListenTLS = v
		case "tls":
			c.TLSMode = strings.ToLower(v)
		case "tls_cert":
			c.TLSCert = v
		case "tls_key":
			c.TLSKey = v
		case "tls_email":
			c.TLSEmail = v
		}
	}
	// 配了域名就顺手把绝对链接的基址拼出来，RSS 与分享链接要用
	if c.BaseURL == "" && c.Domain != "" {
		scheme := "https"
		if c.TLSMode == "off" || c.TLSMode == "" {
			scheme = "http"
		}
		c.BaseURL = scheme + "://" + c.Domain
	}
}
