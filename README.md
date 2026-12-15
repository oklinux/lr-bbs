# Linux人社区（lr-bbs）—— 论坛 / 博客 / Wiki 三合一

一个 Go 单二进制服务（HTTP + JSON API）、一个 Vue 3 单页前端、一个 SQLite 数据文件。
三种内容共用一套模型与权限：`Content`（forum/blog/wiki 用 `type` 区分）、`Reply`（只有论坛楼层用）、`Revision`（只有 Wiki 版本用）。

## 构建

```bash
# 后端（需要 Go 1.22+）
go build -o bin/lr-bbs ./cmd/lr-bbs

# 前端（需要 Node 18+）
cd web && npm install && npm run build
```

前端产物在 `web/dist`，由 Go 服务直接托管；同端口同源，`/api/*` 走 JSON，其余路径回退到 `index.html`。

## 运行

```bash
cp lr-bbs.conf.example lr-bbs.conf   # 按需改
./bin/lr-bbs serve
```

配置文件按顺序找：`$LRBBS_CONF` → 当前目录 `lr-bbs.conf` → `/etc/lr-bbs/lr-bbs.conf`。就地跑就用当前目录那份；装成包之后用 `/etc` 那份。

默认监听 `0.0.0.0:8087`，手机和电脑用同一个地址打开即可（页面按移动优先布局，底部固定导航）。

其他子命令：

```bash
./bin/lr-bbs admin                        # 命令行交互式后台（见下一节）
./bin/lr-bbs service install              # 装成 systemd 服务（见「systemd」一节）
./bin/lr-bbs migrate                      # 只跑迁移
./bin/lr-bbs rebuild                      # 按当前渲染规则重算所有正文 HTML
./bin/lr-bbs import discuz   data.jsonl   # 从 Discuz 侧导出的 JSONL 导入
./bin/lr-bbs import mediawiki data.jsonl  # 从 MediaWiki 侧导出的 JSONL 导入
```

## 安装（deb / rpm）

装成系统包后按 FHS 走，不走"程序目录里什么都塞一份"那套：

| 内容 | 位置 |
|---|---|
| 可执行文件 | `/usr/sbin/lr-bbs` |
| 配置 | `/etc/lr-bbs/lr-bbs.conf`（conffile，升级不覆盖） |
| 数据库 / 会话密钥 / 证书缓存 | `/var/lib/lr-bbs/` |
| 上传附件 | `/home/lr-bbs/data` |
| 前端产物 | `/usr/share/lr-bbs/dist/` |
| systemd unit | `/usr/lib/systemd/system/lr-bbs.service` |
| man | `/usr/share/man/man8/lr-bbs.8` |

服务用名为 `lr-bbs` 的系统用户跑（`/sbin/nologin`、home 指向 `/home/lr-bbs`），要直接监听 80/443 所以 unit 里给了 `CAP_NET_BIND_SERVICE`；`StateDirectory=lr-bbs` 让 systemd 自己把 `/var/lib/lr-bbs` 建好并授权。附件放在 `/home/lr-bbs/data`，所以 unit 里不开 `ProtectHome`（开了那个目录会被藏起来），改成显式 `ReadWritePaths=/var/lib/lr-bbs /home/lr-bbs`。

```bash
# Debian / Ubuntu（产物在 dist/）
packaging/build-deb.sh 0.1.0
sudo dpkg -i dist/lr-bbs_0.1.0_amd64.deb

# RHEL / Rocky（需要 rpm-build）
packaging/build-rpm.sh 0.1.0
sudo dnf install dist/lr-bbs-0.1.0-1.*.rpm
```

两个脚本都要求前端已经 `npm run build` 过——包里带的是 `web/dist` 的产物，不现场编译 Node。deb 用 `dpkg-deb` 直接组包，不依赖 debhelper。

装完 `systemctl status lr-bbs`，日志在 `journalctl -u lr-bbs`。想改监听端口、开 HTTPS、配 SMTP，都在 `/etc/lr-bbs/lr-bbs.conf` 里改，改完 `systemctl restart lr-bbs`。

## 备份

两档：周一份、月一份，目录里永远只有两个 `.tgz`——新包直接覆盖旧的同名文件，不堆历史。

```bash
./bin/lr-bbs backup            # 立刻做一份周备份
./bin/lr-bbs backup monthly    # 立刻做一份月备份
./bin/lr-bbs backup status     # 看两个包的生成时间和是否到期
```

`serve` 在跑就自动轮，每小时检查一次：周包距上次满 7 天就重做，月包跨了自然月就重做。所以不需要额外的 cron 或 systemd timer。不想要就把配置里 `backup` 设成 `off`。

包名固定 `lr-bbs-weekly.tgz` / `lr-bbs-monthly.tgz`，目录由 `backup_dir` 决定，打包安装后是 `/var/backups/lr-bbs`，就地跑默认落在库文件旁边的 `backup/`。权限 600。

包里三样东西：

- `db/lr-bbs.db`：用 `VACUUM INTO` 做的一致快照，不是直接拷文件。WAL 模式下直接拷会漏掉 `-wal` 里还没合并的页，恢复出来可能是坏库。
- `uploads/`：附件原样打包。
- `config/` + `BACKUP-INFO`：配置文件和时间戳、站点名。文件名里不带时间，看时间要开包或 `backup status`。

写盘顺序是先写 `.part` 再 `rename`，中途失败不会把上一份好的备份毁掉。生成成功后会扫一遍目录，把除这两个名字以外的 `.tgz` 全删掉——以前手工留的旧包也一并清掉，只删 `.tgz`，别的文件不碰。

恢复是手工三步（不提供 `restore` 子命令，避免一条命令误覆盖生产库）：

```bash
systemctl stop lr-bbs
tar xzf /var/backups/lr-bbs/lr-bbs-weekly.tgz -C /tmp/restore
install -o lr-bbs -g lr-bbs -m 644 /tmp/restore/db/lr-bbs.db /var/lib/lr-bbs/lr-bbs.db
rm -f /var/lib/lr-bbs/lr-bbs.db-wal /var/lib/lr-bbs/lr-bbs.db-shm   # 老 WAL 必须清掉
rsync -a /tmp/restore/uploads/ /home/lr-bbs/data/
systemctl start lr-bbs
```

## systemd

程序自己会写 unit，不需要手抄模板——工作目录、二进制路径、库和附件的可写目录都按现场算：

```bash
cd /opt/lr-bbs                     # 先站到部署目录，unit 里的 WorkingDirectory 就是它
sudo ./bin/lr-bbs service install  # 写 unit + daemon-reload + enable + start
sudo ./bin/lr-bbs service status   # systemctl status 的包装
sudo ./bin/lr-bbs service uninstall
./bin/lr-bbs service print         # 只看不装，想自己改 unit 时用这个
```

可选参数：`-dir` 工作目录、`-name` unit 名、`-user` 运行用户、`-watchdog 30` 开看门狗、`-no-start` 只装不起、`-dry-run` 只打印动作。

生成的 unit 是 `Type=notify`，靠进程自己喊一声才算起来：

- 端口真监听成功后才发 `READY=1`（带 `MAINPID`），systemd 不会在端口还没开时就认为服务好了。
- 收到 `SIGTERM` 先停止收新请求，给在处理的请求最多 20 秒，再关库——关闭前会 `wal_checkpoint(TRUNCATE)`，停下来那一刻库文件是完整的一份，不会留一个 `-wal` 在旁边。
- 配了 `WatchdogSec` 就按三分之一的周期发 `WATCHDOG=1`，进程卡死但不崩也会被重启。
- 日志走 journald：`journalctl -u lr-bbs -f`。

unit 里带了 `NoNewPrivileges`、`ProtectSystem=full`、`PrivateTmp`；工作目录之外还可能需要写的目录（库、附件、会话密钥指到别处时）会自动进 `ReadWritePaths`。用 `-user` 指定非 root 用户而站点又要监听 80/443 时，会自动补 `CAP_NET_BIND_SERVICE`。

在终端里手跑 `./bin/lr-bbs serve` 完全一样，只是没人收 `READY`，那几句通知静默丢掉。

## 配置（lr-bbs.conf）

| 键 | 说明 |
|---|---|
| `listen` | 监听地址，默认 `0.0.0.0:8087` |
| `db` | SQLite 文件路径，默认 `data/lr-bbs.db` |
| `static` | 前端产物目录，默认 `web/dist` |
| `upload` | 附件目录，默认 `data/uploads` |
| `site_name` | 站名 |
| `base_url` | 生成 RSS 用的外部地址，留空则按请求 Host 推 |
| `session_key` | 会话签名密钥文件，不存在时自动生成 32 字节 |
| `dev_group` / `editor_group` | 开发者组 / 编辑组的组 ID，不写死在代码里 |
| `max_upload_mb` | 单文件上限（MB），默认 2 |
| `domain` | 站点域名。配了以后绝对链接自动用它，TLS 开着时非规范域名 301 过来 |
| `tls` | `off` / `file` / `auto`，默认 `off` |
| `listen_tls` | HTTPS 监听地址，默认 `0.0.0.0:443` |
| `tls_cert` / `tls_key` | `file` 模式的证书与私钥路径 |
| `tls_email` | `auto` 模式的联系邮箱 |

同名环境变量 `LRBBS_*` 可覆盖配置。

## 域名与 HTTPS（不需要 nginx）

三种模式，都是进程自己干完，不需要前面挂反向代理：

| `tls` | 谁监听 | 证书 | 说明 |
|---|---|---|---|
| `off` | `listen` | 无 | 明文，默认。适合内网或还没域名的时候 |
| `file` | `listen_tls` 出 HTTPS，`listen` 只做 301 | 自己放 `tls_cert` / `tls_key` | 有证书文件就用这个 |
| `auto` | 同上 | 进程内找 Let's Encrypt 签，落盘 `data/certs` | 需要 `domain` 解析到这台机器、80 端口可达 |

`auto` 模式下 80 端口同时干两件事：应答 ACME 的 http-01 校验，以及把普通访问 301 到 https。`/api/health` 是例外，明文直通，免得监控跟探活被跳转带走。

域名在后台「域名」tab 里维护（表 `domains`），不写死在配置文件里。登记过的域名都能访问，没登记的一律 301 到主域名——这样搜索引擎不会把同一个站收两遍。`domain` 这个配置项只是兜底：表是空的时候才用它。

几条行为值得知道：

- 第一条添加的域名自动成为主域名；主域名只能有一个（部分唯一索引保证），删掉主域名时第二条自动顶上来
- `tls=auto` 只给这里登记过的域名签证书。否则谁把域名解析过来，这台机器就去替他申请 Let's Encrypt 配额了
- `localhost` / `127.0.0.1` / `::1` 永远放行。否则一登记域名，运维在服务器上 curl 自己就被跳到那个域名上，万一名词还没解析就只能进服务器改库
- 表是空的时候不做任何域名校验，IP 直连照旧可用

nginx 常干的另外三件事也一并接管了：

- **gzip**：只压文本类（html/css/js/json/xml/svg/rss），`HEAD` 与带 `Range` 的请求不压，`Vary: Accept-Encoding` 会带上
- **静态缓存**：`/assets/*` 带 hash，`max-age=31536000, immutable`；`index.html` 是 `no-cache`，发版后不会拿着旧引用去拉已删的 chunk
- **HTTP/2**：TLS 一开就是 h2，不用配

实测（自签证书，`tls=file`）：明文 301 到 https、`/api/health` 明文放行、非规范 Host 301、首页 gzip、Range 请求回 206 且不压、`index-DCt190X1.js` 长缓存、HTTP/2 生效。

## 邮件（账号激活、密码重置）

发信能力做在进程里（标准库 `net/smtp`），不依赖 sendmail/msmtp/postfix。它只发不收，别当邮件服务器用。

三种模式：

| `mail_mode` | 做法 | 适用 |
|---|---|---|
| `off` | 不发信，注册即用（默认） | 内网、还没配邮箱 |
| `relay` | 走已有 SMTP 账号代发 | 绝大多数情况，推荐 |
| `direct` | 查收件域名的 MX 直投 | 自建机房且 25 出口放通，云主机基本不行 |

`mail_security` 三档对应端口习惯：`ssl`（465，一上来就 TLS）、`starttls`（587，明文开场再升级）、`plain`（25，全程明文）。非 ASCII 的标题和发件人名按 RFC 2047 做 Q 编码，中文主题不会乱码。

开了 `require_activation = 1` 之后：

- 注册不再直接给会话，只回一句「激活信已发」，登录时未验证会被挡下并提示去点链接
- 激活令牌 32 字节随机、库里只存 sha256，有效期 7 天；重置密码令牌 1 小时；同类令牌发新的会把旧的作废
- 忘记密码对「邮箱存不存在」返回同一句话，不泄露谁注册过；改密码成功后该账号所有会话失效
- 已有账号、导入进来的账号自动算已验证，不受这个开关影响——否则一开就把自己和导入的用户全锁在门外

后台「邮件」tab 能看当前配置、未验证人数、最近 50 封发送记录（成功/失败与错误原因），还能就地发一封测试信。配置本身在 `lr-bbs.conf`，改完重启生效。

## 权限（按用户组，不按 uid）

- `developer` 组：Wiki 的新建、编辑、回滚；`wiki_writable=1`
- `editor` 组：博客专栏与发文；`blog_writable=1`
- `member` 组：论坛发帖回帖
- `guest` 组：只读

两组不交叉：开发者组不自动拿到博客权限，编辑组不能改 Wiki。首次启动会建三个演示账号（`admin` / `editor` / `member`，密码见 `cmd/lr-bbs/main.go` 的 `bootstrapAccounts`），上线前请改掉。

## API

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | 健康检查 |
| POST | `/api/auth/login` `/api/auth/logout` `/api/auth/register` | 登录 / 退出 / 注册 |
| GET | `/api/auth/activate?token=` | 点邮件里的激活链接 |
| POST | `/api/auth/forgot` `/api/auth/reset` `/api/auth/resend-activation` | 申请重置 / 设置新密码 / 重发激活信 |
| GET | `/api/auth/me` | 当前用户与组权限 |
| GET | `/api/categories` | 分类，`?type=forum/blog/wiki` |
| GET | `/api/content` | 列表，`?type=&cat=&page=&size=` |
| POST / PUT / DELETE | `/api/content`、`/api/content/{id}` | 新建 / 修改 / 软删除 |
| GET | `/api/content/{id}` | 详情，论坛带楼层、Wiki 带版本 |
| GET | `/api/page` | 按 `?type=&slug=` 取页面 |
| GET / POST | `/api/reply` | 楼层列表 / 发楼层 |
| GET / POST | `/api/revision` | 版本列表 / 写版本 |
| POST | `/api/revision/rollback` | 回滚到某版本 |
| GET | `/api/search` | FTS5 全文搜索 |
| GET | `/api/stats` | 各类计数 |
| GET | `/api/feed` | RSS |
| POST | `/api/upload` | 附件上传，返回 `/uploads/<name>` |
| GET | `/api/admin/overview` | 后台概览：各类计数、待审数 |
| GET | `/api/admin/content` | 内容列表（含草稿/待审/已删），`?type=&status=&q=&page=` |
| POST | `/api/admin/content/{id}/status` | 改状态：`published` / `pending` / `draft` / `deleted` |
| POST | `/api/admin/content/{id}/pin` | 置顶 / 取消置顶 |
| DELETE | `/api/admin/content/{id}` | 彻底删除（连同回复与版本） |
| GET | `/api/admin/users` | 用户列表，`?q=` |
| POST | `/api/admin/users/{id}` | 改组 `{group_id}` / 封停 `{status}` |
| GET / POST | `/api/admin/categories` | 分类列表 / 新建 |
| PUT / DELETE | `/api/admin/categories/{id}` | 改名改父级 / 删除（有内容或子分类时拒绝） |
| GET | `/api/admin/groups` | 全部用户组与权限位 |
| GET / POST | `/api/admin/domains` | 域名列表 / 登记 |
| POST | `/api/admin/domains/{id}/primary` | 设为主域名 |
| DELETE | `/api/admin/domains/{id}` | 删除（主域名删掉时第二条顶上） |

写请求要带 `X-CSRF` 头（登录接口返回的 `csrf`），会话是 HttpOnly cookie + SameSite=Lax。

## 后台

入口在「我的」页，只有 `groups.is_staff=1` 的组看得到，页面是 `/admin`。六个 tab：

- **概览**：各类型发布/待审/草稿计数、用户数、回复数
- **内容**：按类型与状态筛选，逐条通过 / 转待审 / 下架 / 置顶 / 彻底删除
- **用户**：改组、封停（封停会立刻删掉该用户的登录会话，下次登录也进不来）
- **版块**：新建、改名、删除分类；分类下还有内容或子分类时拒绝删除，避免帖子变成孤儿
- **域名**：登记主域名与子域名、切换主域名、删除。这里登记什么，`tls=auto` 就给什么签证书
- **邮件**：发信配置体检、未验证人数、最近 50 封发送记录、就地发测试信；用户页还能手动把人标成已验证

服务端每个 `/api/admin/*` 都走 `requireStaff`，判定是 `groups.is_staff`，不写死 uid。两条保护写死在接口里：不能封停自己（否则当场把自己锁在外面），不能把自己降出管理员组。

## 命令行后台（`lr-bbs admin`）

服务器上没有浏览器、或者只想 ssh 上去改点东西时用这个：

```sh
lr-bbs admin
```

直接在终端里跑，必须是真的 TTY（管道、`docker run` 不带 `-t`、systemd 里跑都不行，会明确报错退出）。启动后先用 staff 账号登录，口令不回显；登录成功后进主界面。

**它直接连数据库**，不经过 HTTP，所以 web 进程挂了一样能管理。SQLite 是 WAL 模式，两边同时读写没问题（写会排队，`busy_timeout` 5 秒）。唯一要注意的是域名：web 进程里有域名缓存，在命令行改完要重启 `lr-bbs` 服务才生效，界面上也写了这一句。

界面参考了两个东西：

- 布局学 **nano**：正文占满屏幕，倒数第二行是状态/提示，最后一行永远是快捷键提示。屏幕太窄时先丢快捷键的描述、保留键名，再窄就只留 `^G 帮助` 和 `^X 退出`，不至于退不出去
- 分页学 **tmux**：六个窗口按编号切，主体再垂直切成左右两栏，标题贴在边框上

| 窗口 | 键 | 能做什么 |
|---|---|---|
| 概览 | — | 总量、待审、回复、用户数；按类型拆开发布/待审/草稿；下半屏是待审队列 |
| 内容 | `a` `p` `o` `t` `D` | 通过 / 转待审 / 下架 / 置顶 / 彻底删除；`f` 切类型、`s` 切状态、`/` 搜标题 |
| 用户 | `b` `v` `w` | 封停解封 / 标记邮箱已验证 / 改组；`/` 搜用户名与邮箱 |
| 版块 | `n` `e` `d` `t` | 新建 / 改名 / 删除 / 切新建时的类型 |
| 域名 | `n` `m` `d` | 新增 / 设为主域名 / 删除 |
| 邮件 | `t` `r` | 发测试信 / 刷新记录 |

通用：`1`–`6` 或 `Tab` 切窗口，`↑↓` 或 `j k` 移动，`PgUp PgDn` 翻页，`g G` 首末行，`^S` 全部重读，`^L` 重画，`^G` 帮助，`^X` 退出。

几条行为值得知道：

- 危险操作（彻底删除、封停、删版块、删域名）一律二次确认，按 `y` 才算数
- 封停会顺手删掉该用户的会话；`b` 在已封停的人身上是解封
- 「不能封停自己」「不能把自己降出管理员组」两条保护在命令行里同样生效
- 空库第一次跑 `lr-bbs admin` 会自动建表并建好种子账号，不会卡在「没有账号可登录」
- 全程 raw 模式，退出、按 `^X`、`kill`、收到 `SIGTERM` 都会还原终端（备用屏、光标、termios 三样）；只有 `kill -9` 救不回来，那种情况执行一次 `reset` 即可

## 正文格式

发文页正文框下面有「插入图片 / 附件」：选完立即上传，并按当前入口自动插入对应标记（论坛 `[img]`、博客 `![名](url)`、Wiki `[[File:文件名|说明]]`），不用手工复制链接。允许 png jpg gif webp pdf zip txt md，单文件上限 `max_upload_mb`（默认 2MB，超了返回 400「文件过大」），落在 `upload` 目录。

附件的落盘位置跟着帖子走：每篇有附件的帖子一个目录 `data/<帖子ID>/`，删帖时整目录一起删，也不会让几万个文件挤在同一个平铺目录里。发帖前先传的图还没有 ID，先进 `data/tmp/`，正文落库那一刻搬进该帖目录，正文里的地址同步从 `/uploads/tmp/x.png` 改成 `/uploads/<ID>/x.png`。编辑帖子、回帖时上传的图因为 ID 已经知道，直接落进对应目录。`/uploads/` 只放行三种路径——老数据的裸文件名、`tmp/<名>`、`<帖子ID>/<名>`，带 `..` 和多余层级的请求一律 404。

回复框和发文框下面都有表情面板（😀 按钮），点一下插到光标处，6 组近百个 emoji 加颜文字，选完自动收起。帖子的回复框还有「发图」：选图上传后自动插 `[img]…[/img]`，非图片附件插 `[url=…]` 链接。楼层和正文里的图片点一下是浏览器全屏看图，再点关掉；图片走 `loading="lazy"`，一屏多图不会同时下载。

| 类型 | format | 语法 |
|---|---|---|
| forum | `bbcode` | `[b] [i] [u] [s] [url] [img] [quote] [code=lang] [list][*]` |
| blog | `md` | CommonMark（goldmark，禁裸 HTML） |
| wiki | `wikitext` | `== 标题 ==`、`'''粗体'''`、`''斜体''`、`[[页面\|显示]]`、`* 列表` |

渲染在写入时落库成 `body_html`，改转换器后跑 `lr-bbs rebuild` 重算。

## 导入格式

导入器不直连 MySQL：在源库侧把数据导成 JSONL（每行一个对象），`lr-bbs import` 只做字段映射与分批提交（每 500 行一个事务）。

Discuz 侧 `kind`：`user` / `forum` / `topic` / `reply` / `article`；MediaWiki 侧：`page` / `revision`。
每条记录都带 `site`（源库名）和 `id`（源站主键），导入时落成 `source` 列，形如 `discuz:107`。重复导入就按 `source` 判重，可以反复跑；同一份 JSONL 跑十遍结果不变。

`source` 也承担定位作用：回复按 `topic_id` 找 `content.source = <site>:<tid>`，不再靠标题猜。两个版块有同名主题、或者两个 MediaWiki 源的 page_id 都从 1 起，都不会互相顶掉。老 JSONL 没有 `site` / `topic_id` 时退回原来的标题匹配与 `type+slug+title` 判重，对不上会打告警。

几处约定：

- `forum` 带 `parent_name` 而不是源站 `parentid`。两边 id 体系不同，直接搬会把子版块挂到错的父级上；导出侧保证父版块先于子版块输出。
- `reply` 带 `topic_id`（首选，按源站主题 id 定位）与 `topic_title`（兜底）；导入后统一回算 `content.reply_count` 与 `last_reply_at`，逐条累加在重跑和乱序时会算错。
- 主题与回复都会过滤 `displayorder < 0`（被删）和 `invisible < 0`（审核中/被删），导出脚本里 `DZ_INCLUDE_DELETED=1` 可以放开。

`tools/` 下有两个导出脚本，只用源站上已有的 `mysql` 命令行客户端，不装 Python 驱动；密码走 `~/.my.cnf` 或 `MYSQL_PWD`，不进命令行。两者都只读，不对源库做任何写操作。

```bash
# Discuz：用户在 / 版块 / 主题首帖 / 门户文章
DZ_DB=discuz python3 tools/discuz_export.py
lr-bbs import discuz discuz.jsonl

# MediaWiki：页面当前版本 + 历史版本
MW_DB=wiki python3 tools/mediawiki_export.py
lr-bbs import mediawiki mediawiki.jsonl
```

用环境变量调参，不设位置参数：

| 变量 | 默认 | 说明 |
|---|---|---|
| `DZ_DB` / `MW_DB` | 必填 | 源库名 |
| `DZ_HOST` `DZ_PORT` `DZ_USER` `DZ_PASS` | 留空 / 3306 / root / 空 | 连接信息。`DZ_HOST` 留空时走 mysql 客户端的默认连接（socket 或 my.cnf），本机 root 只有 unix_socket 认证时只能这么连 |
| `DZ_PREFIX` | `pre_` | 表前缀 |
| `DZ_OUT` | `discuz.jsonl` | 输出文件 |
| `DZ_ARTICLE_CAT` | `旧站编辑稿` | 门户文章统一归到的博客分类根 |
| `DZ_BATCH` | 2000 | 分页大小（按 tid / aid 游标翻页） |
| `DZ_INCLUDE_DELETED` | 关 | 设为 1 时连 `displayorder=-1` 的帖一起导 |
| `MW_PREFIX` | 空 | 表前缀 |
| `MW_ALL_NS` | 关 | 设为 1 时连模板/帮助等命名空间一起导 |
| `MW_HISTORY` | 开 | 设为 0 时不导历史版本 |

导出的正文会做清理：`[attach]` 类附件标记、`{:2_25:}` 表情码、`[hide]` `[free]` 等权限标记被剥掉（目标站表达不了），其余 BBCode 原样保留；脚本结束会打印剥掉了多少处。

## 目录

```
cmd/lr-bbs/        入口（serve / admin / service / migrate / rebuild / import）
internal/httpapi   路由表、中间件、JSON、各入口 handler
internal/model     Content / Reply / Revision / User / Group / Category
internal/store     database/sql、手写 SQL、migration（go:embed）
internal/auth      PBKDF2 口令、会话、组判定
internal/render    BBCode / Markdown / wikitext → HTML
internal/importer  Discuz 与 MediaWiki 的 JSONL 导入
internal/tui       命令行后台：终端 raw 模式、字符矩阵渲染、六个窗口
internal/systemd   sd_notify（READY/STOPPING/WATCHDOG）与 unit 生成
internal/store/migrations  000001 建八表与 FTS5
packaging/         deb / rpm 打包：unit、安装态配置、man、两个构建脚本
tools/             源库导出脚本（discuz_export.py / mediawiki_export.py）
web/               Vue 3 + Vite；shoot.mjs 手机视口截图，e2e.mjs 端到端用例
```

## 已知边界

- SQLite 单写者：批量导入必须分批提交，不追高并发写。
- FTS5 用 trigram 分词，中文子串可搜；两个字的短词靠 LIKE 兜底。
- 附件只做类型白名单与大小限制，不做图片二次压缩。
