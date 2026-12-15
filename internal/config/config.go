package config

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Listen       string
	DB           string
	Static       string
	Upload       string
	SiteName     string
	BaseURL      string
	Domain       string
	ListenTLS    string
	TLSMode      string
	TLSCert      string
	TLSKey       string
	TLSEmail     string
	CertDir      string
	BackupDir    string
	BackupOn     int64
	MailMode     string
	MailHost     string
	MailPort     int64
	MailUser     string
	MailPass     string
	MailFrom     string
	MailFromName string
	MailSecurity string
	RequireAct   int64
	SessionKey   string
	DevGroup     int64
	EditorGroup  int64
	MaxUploadMB  int64
}

func Default() Config {
	return Config{
		Listen:       "0.0.0.0:8087",
		DB:           "data/lr-bbs.db",
		Static:       "web/dist",
		Upload:       "data/uploads",
		SiteName:     "Linux人社区",
		BaseURL:      "",
		Domain:       "",
		ListenTLS:    "0.0.0.0:443",
		TLSMode:      "off",
		TLSCert:      "",
		TLSKey:       "",
		TLSEmail:     "",
		MailMode:     "off",
		MailHost:     "",
		MailPort:     587,
		MailUser:     "",
		MailPass:     "",
		MailFrom:     "",
		MailFromName: "",
		MailSecurity: "starttls",
		RequireAct:   0,
		SessionKey:   "data/session.key",
		CertDir:      "",
		BackupDir:    "",
		BackupOn:     1,
		DevGroup:     1,
		EditorGroup:  2,
		MaxUploadMB:  32,
	}
}

func Load(path string) (Config, error) {
	c := Default()
	if path == "" {
		applyEnv(&c)
		return c, nil
	}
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
		case "cert_dir":
			c.CertDir = v
		case "backup_dir":
			c.BackupDir = v
		case "backup":
			c.BackupOn = boolInt(v)
		case "mail_mode":
			c.MailMode = strings.ToLower(v)
		case "mail_host":
			c.MailHost = v
		case "mail_port":
			c.MailPort, _ = strconv.ParseInt(v, 10, 64)
		case "mail_user":
			c.MailUser = v
		case "mail_pass":
			c.MailPass = v
		case "mail_from":
			c.MailFrom = v
		case "mail_from_name":
			c.MailFromName = v
		case "mail_security":
			c.MailSecurity = strings.ToLower(v)
		case "require_activation":
			c.RequireAct, _ = strconv.ParseInt(v, 10, 64)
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
		"LRBBS_LISTEN":             "listen",
		"LRBBS_DB":                 "db",
		"LRBBS_STATIC":             "static",
		"LRBBS_UPLOAD":             "upload",
		"LRBBS_SITE_NAME":          "site_name",
		"LRBBS_BASE_URL":           "base_url",
		"LRBBS_DOMAIN":             "domain",
		"LRBBS_LISTEN_TLS":         "listen_tls",
		"LRBBS_TLS":                "tls",
		"LRBBS_TLS_CERT":           "tls_cert",
		"LRBBS_TLS_KEY":            "tls_key",
		"LRBBS_TLS_EMAIL":          "tls_email",
		"LRBBS_CERT_DIR":           "cert_dir",
		"LRBBS_BACKUP_DIR":         "backup_dir",
		"LRBBS_BACKUP":             "backup",
		"LRBBS_MAIL_MODE":          "mail_mode",
		"LRBBS_MAIL_HOST":          "mail_host",
		"LRBBS_MAIL_PORT":          "mail_port",
		"LRBBS_MAIL_USER":          "mail_user",
		"LRBBS_MAIL_PASS":          "mail_pass",
		"LRBBS_MAIL_FROM":          "mail_from",
		"LRBBS_MAIL_SECURITY":      "mail_security",
		"LRBBS_REQUIRE_ACTIVATION": "require_activation",
		"LRBBS_SESSION_KEY":        "session_key",
		"LRBBS_DEV_GROUP":          "dev_group",
		"LRBBS_EDITOR_GROUP":       "editor_group",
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
		case "cert_dir":
			c.CertDir = v
		case "backup_dir":
			c.BackupDir = v
		case "backup":
			c.BackupOn = boolInt(v)
		case "mail_mode":
			c.MailMode = strings.ToLower(v)
		case "mail_host":
			c.MailHost = v
		case "mail_port":
			c.MailPort, _ = strconv.ParseInt(v, 10, 64)
		case "mail_user":
			c.MailUser = v
		case "mail_pass":
			c.MailPass = v
		case "mail_from":
			c.MailFrom = v
		case "mail_from_name":
			c.MailFromName = v
		case "mail_security":
			c.MailSecurity = strings.ToLower(v)
		case "require_activation":
			c.RequireAct, _ = strconv.ParseInt(v, 10, 64)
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

// boolInt 把 on/off、true/false、1/0 都认，写配置时不用记到底要哪个词。
func boolInt(v string) int64 {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "true", "yes", "1":
		return 1
	default:
		return 0
	}
}
