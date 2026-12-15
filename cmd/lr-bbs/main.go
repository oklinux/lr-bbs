package main

import (
	"crypto/rand"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"lr-bbs/internal/auth"
	"lr-bbs/internal/backup"
	"lr-bbs/internal/config"
	"lr-bbs/internal/httpapi"
	"lr-bbs/internal/importer"
	"lr-bbs/internal/mail"
	"lr-bbs/internal/model"
	"lr-bbs/internal/store"
	"lr-bbs/internal/systemd"
	"lr-bbs/internal/tui"
)

// version 由构建时 -ldflags "-X main.version=..." 覆盖，源码里留个默认值。
var version = "0.1.0"

func usage() {
	fmt.Printf("lr-bbs %s —— 论坛、博客、Wiki 三合一\n\n", version)
	fmt.Println("用法: lr-bbs <子命令> [参数]")
	fmt.Println("  serve              启动站点（systemd 下由单元启动，前台运行）")
	fmt.Println("  admin              命令行交互式后台（nano/tmux 风格）")
	fmt.Println("  service install|uninstall|print|status   管理 systemd 单元")
	fmt.Println("  backup weekly|monthly|status             手工备份与查看状态")
	fmt.Println("  migrate            执行数据库迁移（幂等）")
	fmt.Println("  rebuild            按当前渲染规则重算正文 HTML 与检索索引")
	fmt.Println("  reindex            只重灌检索索引（批量导入之后跑一次）")
	fmt.Println("  import [--fast] <discuz|mediawiki> <file.jsonl>   导入旧站数据（--fast 关刷盘，只用于首次全量）")
	fmt.Println("  version            打印版本")
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cfg, confPath := loadConfig()
	switch os.Args[1] {
	case "serve":
		serve(cfg, confPath)
	case "admin":
		admin(cfg)
	case "service":
		serviceCmd(cfg, os.Args[2:])
	case "backup":
		backupCmd(cfg, confPath, os.Args[2:])
	case "migrate":
		st, err := store.Open(cfg.DB)
		if err != nil {
			log.Fatal(err)
		}
		n, err := st.Migrate()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("migrations applied: %d\n", n)
	case "rebuild":
		st, err := store.Open(cfg.DB)
		if err != nil {
			log.Fatal(err)
		}
		defer st.Close()
		n, err := st.RebuildHTML()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("重新渲染 %d 条正文\n", n)
	case "help", "-h", "--help":
		usage()
	case "version", "-v", "--version":
		fmt.Printf("lr-bbs %s\n", version)
	case "reindex":
		st, err := store.Open(cfg.DB)
		if err != nil {
			log.Fatal(err)
		}
		defer st.Close()
		n, err := st.ReindexAll()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("已重建检索索引 %d 条\n", n)
	case "import":
		args := os.Args[2:]
		fast := false
		if len(args) > 0 && args[0] == "--fast" {
			fast = true
			args = args[1:]
		}
		if len(args) < 2 {
			fmt.Println("用法: lr-bbs import [--fast] <discuz|mediawiki> <file.jsonl>")
			os.Exit(2)
		}
		st, err := store.Open(cfg.DB)
		if err != nil {
			log.Fatal(err)
		}
		if _, err := st.Migrate(); err != nil {
			log.Fatal(err)
		}
		batch := 500
		if fast {
			st.FastMode()
			batch = 4000
		}
		start := time.Now()
		res, err := importer.RunBatch(st, args[0], args[1], batch)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("导入完成: %+v\n", res)
		fmt.Printf("耗时 %s\n", time.Since(start).Round(time.Second))
	default:
		fmt.Fprintf(os.Stderr, "未知子命令: %s\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

// loadConfig 依次找 LRBBS_CONF、当前目录的 lr-bbs.conf、/etc/lr-bbs/lr-bbs.conf。
// 打包安装后配置在 /etc 下，二进制在 /usr/sbin，谁也不该假设"配置文件就在脚边"；
// 就地跑（开发、临时目录）时当前目录那份优先，方便改完直接起。
func loadConfig() (config.Config, string) {
	path := findConfig()
	if path == "" {
		fmt.Fprintln(os.Stderr, "提示：没找到 lr-bbs.conf（当前目录与 /etc/lr-bbs 都没有），用内置默认值（listen 0.0.0.0:8087，库 data/lr-bbs.db）")
	}
	cfg, err := config.Load(path)
	if err != nil {
		log.Fatalf("读取配置失败: %v", err)
	}
	return cfg, path
}

func findConfig() string {
	if p := os.Getenv("LRBBS_CONF"); p != "" {
		return p
	}
	for _, p := range []string{"lr-bbs.conf", "/etc/lr-bbs/lr-bbs.conf"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func serve(cfg config.Config, confPath string) {
	st, err := store.Open(cfg.DB)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()
	if n, err := st.Migrate(); err != nil {
		log.Fatalf("迁移失败: %v", err)
	} else if n > 0 {
		log.Printf("应用了 %d 个迁移", n)
	}
	if err := st.Seed(); err != nil {
		log.Fatalf("初始化失败: %v", err)
	}

	key, err := loadOrCreateKey(cfg.SessionKey)
	if err != nil {
		log.Fatalf("会话密钥不可用: %v", err)
	}
	au := &auth.Service{DB: st.DB, Key: key, DevGroup: cfg.DevGroup, EditorGroup: cfg.EditorGroup, SessionTTL: 30 * 24 * time.Hour}
	if err := bootstrapAccounts(st, au); err != nil {
		log.Fatalf("账号初始化失败: %v", err)
	}
	if err := bootstrapDemo(st); err != nil {
		log.Fatalf("演示数据初始化失败: %v", err)
	}

	os.MkdirAll(cfg.Upload, 0o755)

	// 周/月备份：每小时看一眼该不该备，目录里永远只留两个 .tgz
	stopBackup := make(chan struct{})
	if cfg.BackupOn != 0 {
		go backup.Schedule(st.DB, backup.Options{
			DBPath:    cfg.DB,
			UploadDir: cfg.Upload,
			ConfPath:  confPath,
			Dir:       backupDir(cfg),
			SiteName:  cfg.SiteName,
		}, time.Hour, log.Printf, stopBackup)
	}

	srv := httpapi.New(cfg, st, au)
	// 端口真起来了才报 ready（systemd 的 Type=notify 就等这一句）；
	// 同一时刻起看门狗心跳，unit 里没配 WatchdogSec 时它自己就是空转。
	if err := srv.Run(func() {
		systemd.Ready()
		systemd.Watchdog()
	}); err != nil {
		log.Fatal(err)
	}
	close(stopBackup)
}

func loadOrCreateKey(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		return b, nil
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return nil, err
	}
	return b, nil
}

func bootstrapAccounts(st *store.Store, au *auth.Service) error {
	var n int
	if err := st.DB.QueryRow(`SELECT count(*) FROM users WHERE group_id IN (1,2)`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	if _, err := au.CreateUser("admin", "admin@example.com", "admin123", 1); err != nil {
		return err
	}
	if _, err := au.CreateUser("editor", "editor@example.com", "editor123", 2); err != nil {
		return err
	}
	if _, err := au.CreateUser("member", "member@example.com", "member123", 3); err != nil {
		return err
	}
	// 三个种子账号不是注册来的，直接算已验证；否则 require_activation=1 时连演示登录都进不去
	if _, err := st.DB.Exec(`UPDATE users SET email_verified=1 WHERE username IN ('admin','editor','member')`); err != nil {
		return err
	}
	return nil
}

// bootstrapDemo 建一批演示内容，保证首页不是空的。
func bootstrapDemo(st *store.Store) error {
	var n int
	if err := st.DB.QueryRow(`SELECT count(*) FROM content`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	var adminID, editorID int64 = 1, 2
	var general, tech, notes, docs int64
	st.DB.QueryRow(`SELECT id FROM categories WHERE type='forum' AND slug='general'`).Scan(&general)
	st.DB.QueryRow(`SELECT id FROM categories WHERE type='forum' AND slug='tech'`).Scan(&tech)
	st.DB.QueryRow(`SELECT id FROM categories WHERE type='blog' AND slug='notes'`).Scan(&notes)
	st.DB.QueryRow(`SELECT id FROM categories WHERE type='wiki' AND slug='docs'`).Scan(&docs)

	f1 := &model.Content{Type: "forum", Title: "站规与发帖须知", CategoryID: general, AuthorID: adminID,
		Body: "[b]先说三件事[/b]\n\n1. 技术贴发到「技术交流」，站务问题发这里；\n2. 贴代码用 [code] 标签包起来；\n3. 不许贴广告。\n\n有问题就在下面回帖。", IsPinned: true}
	if err := st.ContentCreate(f1); err != nil {
		return err
	}
	f2 := &model.Content{Type: "forum", Title: "Go 版论坛上线了，手机也能刷", CategoryID: tech, AuthorID: adminID,
		Body: "后端是 Go 单二进制，前端 Vue，数据库一个 SQLite 文件。\n\n手机浏览器直接打开首页就行，底部有导航栏。\n\n[code]go build ./cmd/lr-bbs[/code]"}
	if err := st.ContentCreate(f2); err != nil {
		return err
	}
	f3 := &model.Content{Type: "forum", Title: "贴代码的格式怎么用？", CategoryID: tech, AuthorID: editorID,
		Body: "想问下 [code] 标签能不能带语言，比如 [code=go]。"}
	if err := st.ContentCreate(f3); err != nil {
		return err
	}
	st.ReplyCreate(&model.Reply{ContentID: f3.ID, AuthorID: adminID, Body: "可以，写成 [code=go]...[/code]，渲染时会带上语言标记。"}, "forum")
	st.ReplyCreate(&model.Reply{ContentID: f3.ID, AuthorID: editorID, Body: "试了下，管用。"}, "forum")

	b1 := &model.Content{Type: "blog", Title: "为什么这个站用 SQLite", CategoryID: notes, AuthorID: editorID, Tags: "sqlite,go",
		Body: "## 一句话\n\n六十四万行的小库，单写者不是瓶颈。\n\n## 两个前提\n\n- 导入分批提交\n- WAL 打开\n\n真正要担心的是中文分词，不是并发。"}
	if err := st.ContentCreate(b1); err != nil {
		return err
	}
	b2 := &model.Content{Type: "blog", Title: "旧站编辑稿：写在迁移之前", CategoryID: notes, AuthorID: editorID, Tags: "迁移",
		Body: "门户那一千多篇要并入博客，旧编辑稿单独放一个分类根，不混进用户专栏。"}
	if err := st.ContentCreate(b2); err != nil {
		return err
	}

	w1 := &model.Content{Type: "wiki", Title: "首页", Slug: "home", CategoryID: docs, AuthorID: adminID,
		Body: "= 项目文档 =\n\n这里是 Wiki 首页。\n\n== 快速开始 ==\n\n* 装 Go 1.22 以上\n* go build ./cmd/lr-bbs\n* ./lr-bbs serve\n\n链接写法：[[部署说明|部署]]"}
	if err := st.ContentCreate(w1); err != nil {
		return err
	}
	st.RevisionCreate(w1.ID, adminID, w1.Body, "wikitext", "创建")
	w2 := &model.Content{Type: "wiki", Title: "部署说明", Slug: "deploy", CategoryID: docs, AuthorID: adminID,
		Body: "== 三件东西 ==\n\n* 一个二进制\n* 一份前端产物\n* 一个数据文件\n\n== 交叉编译 ==\n\nCGO_ENABLED=0 GOARCH=mips64le GOMIPS=softfloat 打龙芯包。"}
	if err := st.ContentCreate(w2); err != nil {
		return err
	}
	st.RevisionCreate(w2.ID, adminID, w2.Body, "wikitext", "创建")
	return nil
}

// admin 是命令行交互式后台，直接连库，不依赖 web 进程是否在跑。
// 布局学 nano（底部常驻快捷键行），窗口切换学 tmux（编号 + Tab）。
func admin(cfg config.Config) {
	st, err := store.Open(cfg.DB)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()
	if _, err := st.Migrate(); err != nil {
		log.Fatalf("迁移失败: %v", err)
	}
	// 空库直接进后台会卡在登录（还没有任何账号），所以这里把种子账号一起建上
	if err := st.Seed(); err != nil {
		log.Fatalf("初始化失败: %v", err)
	}
	key, err := loadOrCreateKey(cfg.SessionKey)
	if err != nil {
		log.Fatalf("会话密钥不可用: %v", err)
	}
	au := &auth.Service{DB: st.DB, Key: key, DevGroup: cfg.DevGroup, EditorGroup: cfg.EditorGroup,
		SessionTTL: 30 * 24 * time.Hour}
	if err := bootstrapAccounts(st, au); err != nil {
		log.Fatalf("建账号失败: %v", err)
	}
	mc := mail.Config{
		Mode: cfg.MailMode, Host: cfg.MailHost, Port: int(cfg.MailPort),
		User: cfg.MailUser, Pass: cfg.MailPass, From: cfg.MailFrom,
		FromName: cfg.MailFromName, Security: cfg.MailSecurity, RequireAct: cfg.RequireAct == 1,
	}
	if err := tui.Run(st, au, cfg, mc); err != nil {
		fmt.Fprintln(os.Stderr, "后台管理退出:", err)
		os.Exit(1)
	}
}
