-- 000001: 主表。论坛/博客/Wiki 共用 Content，回复走 Reply，版本走 Revision。
CREATE TABLE IF NOT EXISTS groups (
  id          INTEGER PRIMARY KEY,
  name        TEXT NOT NULL UNIQUE,      -- developer / editor / member / guest
  title       TEXT NOT NULL,
  wiki_writable  INTEGER NOT NULL DEFAULT 0,
  blog_writable  INTEGER NOT NULL DEFAULT 0,
  is_staff    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS users (
  id            INTEGER PRIMARY KEY,
  username      TEXT NOT NULL UNIQUE,
  email         TEXT NOT NULL DEFAULT '',
  pass_hash     TEXT NOT NULL,
  salt          TEXT NOT NULL,
  group_id      INTEGER NOT NULL REFERENCES groups(id),
  avatar        TEXT NOT NULL DEFAULT '',
  status        TEXT NOT NULL DEFAULT 'active',
  created_at    INTEGER NOT NULL,
  last_seen_at  INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS categories (
  id          INTEGER PRIMARY KEY,
  type        TEXT NOT NULL,             -- forum / blog / wiki
  parent_id   INTEGER NOT NULL DEFAULT 0,
  name        TEXT NOT NULL,
  slug        TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  sort_no     INTEGER NOT NULL DEFAULT 0,
  post_count  INTEGER NOT NULL DEFAULT 0,
  is_system   INTEGER NOT NULL DEFAULT 0  -- 门户旧编辑稿这类系统分类根
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_categories_slug ON categories(type, slug);

CREATE TABLE IF NOT EXISTS content (
  id            INTEGER PRIMARY KEY,
  type          TEXT NOT NULL,            -- forum / blog / wiki
  parent_id     INTEGER NOT NULL DEFAULT 0,
  sort_no       INTEGER NOT NULL DEFAULT 0,
  slug          TEXT NOT NULL DEFAULT '',
  title         TEXT NOT NULL,
  body          TEXT NOT NULL DEFAULT '', -- 原始正文（BBCode / Markdown / wikitext）
  body_html     TEXT NOT NULL DEFAULT '',
  format        TEXT NOT NULL DEFAULT 'md',
  author_id     INTEGER NOT NULL REFERENCES users(id),
  category_id   INTEGER NOT NULL DEFAULT 0,
  status        TEXT NOT NULL DEFAULT 'published', -- published / pending / draft / deleted
  is_pinned     INTEGER NOT NULL DEFAULT 0,
  view_count    INTEGER NOT NULL DEFAULT 0,
  reply_count   INTEGER NOT NULL DEFAULT 0,
  tags          TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  last_reply_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS ix_content_type_cat ON content(type, category_id, status, is_pinned, last_reply_at);
CREATE INDEX IF NOT EXISTS ix_content_slug ON content(type, slug);
CREATE INDEX IF NOT EXISTS ix_content_author ON content(author_id);

CREATE TABLE IF NOT EXISTS reply (
  id          INTEGER PRIMARY KEY,
  content_id  INTEGER NOT NULL REFERENCES content(id),
  position    INTEGER NOT NULL,
  is_first    INTEGER NOT NULL DEFAULT 0,
  body        TEXT NOT NULL DEFAULT '',
  body_html   TEXT NOT NULL DEFAULT '',
  author_id   INTEGER NOT NULL REFERENCES users(id),
  invisible   INTEGER NOT NULL DEFAULT 0,
  created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_reply_content ON reply(content_id, position);

CREATE TABLE IF NOT EXISTS revision (
  id          INTEGER PRIMARY KEY,
  content_id  INTEGER NOT NULL REFERENCES content(id),
  rev_no      INTEGER NOT NULL,
  body        TEXT NOT NULL,
  format      TEXT NOT NULL DEFAULT 'md',
  editor_id   INTEGER NOT NULL REFERENCES users(id),
  comment     TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_revision_no ON revision(content_id, rev_no);

CREATE TABLE IF NOT EXISTS sessions (
  id          TEXT PRIMARY KEY,          -- 随机 32 hex
  user_id     INTEGER NOT NULL REFERENCES users(id),
  csrf        TEXT NOT NULL,
  created_at  INTEGER NOT NULL,
  expires_at  INTEGER NOT NULL,
  ip          TEXT NOT NULL DEFAULT '',
  ua          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS ix_sessions_user ON sessions(user_id);

CREATE TABLE IF NOT EXISTS attachments (
  id          INTEGER PRIMARY KEY,
  content_id  INTEGER NOT NULL DEFAULT 0,
  name        TEXT NOT NULL,
  path        TEXT NOT NULL,
  size        INTEGER NOT NULL DEFAULT 0,
  mime        TEXT NOT NULL DEFAULT '',
  uploader    INTEGER NOT NULL DEFAULT 0,
  created_at  INTEGER NOT NULL
);

-- 中文检索：trigram 分词器，支持子串匹配
CREATE VIRTUAL TABLE IF NOT EXISTS content_fts USING fts5(
  title, body, tokenize='trigram'
);

INSERT INTO groups (id,name,title,wiki_writable,blog_writable,is_staff) VALUES
  (1,'developer','开发者',1,0,1),
  (2,'editor','编辑',0,1,1),
  (3,'member','会员',0,0,0),
  (4,'guest','访客',0,0,0)
ON CONFLICT(id) DO NOTHING;
