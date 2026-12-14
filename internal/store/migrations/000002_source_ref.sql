-- 000002: 记住源站主键。导入的每一行都留一条 <源站>:<主键>，
-- 后续增量导入、楼层找主题、历史版本判重都按它走，不再靠标题猜。

ALTER TABLE content ADD COLUMN source TEXT NOT NULL DEFAULT '';
ALTER TABLE reply   ADD COLUMN source TEXT NOT NULL DEFAULT '';
ALTER TABLE revision ADD COLUMN source TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS ux_content_source  ON content(source)  WHERE source <> '';
CREATE UNIQUE INDEX IF NOT EXISTS ux_reply_source    ON reply(source)    WHERE source <> '';
CREATE UNIQUE INDEX IF NOT EXISTS ux_revision_source ON revision(source) WHERE source <> '';