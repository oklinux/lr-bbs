-- 000004: 邮箱验证与邮件令牌。激活账号、找回密码都靠一次性令牌，不存明文。

ALTER TABLE users ADD COLUMN email_verified INTEGER NOT NULL DEFAULT 0;

-- 这列之前就存在的账号一律当作已验证：他们不是走注册流程来的，
-- 不这么做的话，一开 require_activation 连管理员都登不进去，后台直接锁死。
UPDATE users SET email_verified = 1;

CREATE TABLE IF NOT EXISTS email_tokens (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id),
  token_hash TEXT NOT NULL UNIQUE,       -- sha256(token)，原文只在邮件里出现一次
  kind       TEXT NOT NULL,              -- activate / reset
  expires_at INTEGER NOT NULL,
  used_at    INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_email_tokens_user ON email_tokens(user_id, kind, used_at);

-- 发信记录。没有它，信发没发出去、为什么失败，后台一概看不见。
CREATE TABLE IF NOT EXISTS mail_log (
  id         INTEGER PRIMARY KEY,
  to_addr    TEXT NOT NULL,
  subject    TEXT NOT NULL,
  kind       TEXT NOT NULL DEFAULT '',
  ok         INTEGER NOT NULL DEFAULT 0,
  err        TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_mail_log_time ON mail_log(created_at DESC);