-- 000003: 站点可用的域名。后台维护，不写死在 ofm.conf 里。
-- 一个站只能有一个主域名；其余是子域名 / 别名，访问时放行，证书自动签发也认它们。
CREATE TABLE IF NOT EXISTS domains (
  id         INTEGER PRIMARY KEY,
  host       TEXT NOT NULL UNIQUE,          -- 小写，不带端口，不带协议
  is_primary INTEGER NOT NULL DEFAULT 0,
  note       TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);

-- 只允许一条 is_primary=1
CREATE UNIQUE INDEX IF NOT EXISTS ux_domains_primary ON domains(is_primary) WHERE is_primary = 1;