-- 硬删内容时漏删了检索索引里的行，搜索会命中已经不存在的帖子。
-- 这里清一次存量孤儿，之后由删除路径自己维护（行数应始终等于 content 行数）。
DELETE FROM content_fts WHERE rowid NOT IN (SELECT id FROM content);
