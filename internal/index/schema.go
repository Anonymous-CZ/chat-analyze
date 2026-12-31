package index

// SchemaVersion 是索引结构版本。结构变更时 +1，打开旧索引会自动重建。
//
// 2: 微信 4.x 旧归档没有 selfUid，重建时从账号目录名推断并修正 isSelf。
// 3: 旧版 4.x 导出的消息 id 可能跨分片重复，重灌时补后缀去重；同时重算引用正文。
// 4: 新增 voice_text 列，语音转写文本参与全文检索。
// 5: 修复 4 的升级缺陷：旧实现只 delete 不重建表，voice_text 实际没加上，
//
//	会导致「table msg has no column named voice_text」。现在升级会删表重建。
//
// 6: 引用正文参与检索，FTS 通过稳定的 docid 关联消息，补充时间范围索引。
const SchemaVersion = 6

const schemaMeta = `
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;

CREATE TABLE IF NOT EXISTS meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`

// schema 是全部建表语句。
//
// 设计要点：
//   - msg 的联合唯一键 (source, account, id) 区分平台和账号；
//   - msg_fts.rowid 等于 msg.docid，两者按账号在同一事务内删除和写入；
//   - sync_state 记录每个归档的 manifest 指纹，未变化就整段跳过，实现增量同步。
const schema = schemaMeta + groupSchema + `
CREATE TABLE IF NOT EXISTS msg (
  docid       INTEGER PRIMARY KEY,
  source      TEXT NOT NULL,
  account     TEXT NOT NULL,
  id          TEXT NOT NULL,
  session_id  TEXT NOT NULL,
  seq         INTEGER NOT NULL DEFAULT 0,
  sent_at     INTEGER NOT NULL DEFAULT 0,
  sender_id   TEXT,
  sender_name TEXT,
  is_self     INTEGER NOT NULL DEFAULT 0,
  kind        TEXT NOT NULL,
  text        TEXT,
  voice_text  TEXT,
  quote_sender TEXT,
  quote_text   TEXT,
  attachments  TEXT,
  extra        TEXT,
  UNIQUE (source, account, id)
);

CREATE INDEX IF NOT EXISTS idx_msg_session ON msg (source, account, session_id, sent_at, seq, id);
CREATE INDEX IF NOT EXISTS idx_msg_time ON msg (sent_at);
CREATE INDEX IF NOT EXISTS idx_msg_source_time ON msg (source, sent_at);
CREATE INDEX IF NOT EXISTS idx_msg_account_time ON msg (source, account, sent_at);

CREATE TABLE IF NOT EXISTS session (
  source       TEXT NOT NULL,
  account      TEXT NOT NULL,
  session_id   TEXT NOT NULL,
  name         TEXT,
  remark       TEXT,
  type         TEXT,
  avatar       TEXT,
  member_count INTEGER NOT NULL DEFAULT 0,
  last_at      INTEGER NOT NULL DEFAULT 0,
  last_text    TEXT,
  last_kind    TEXT,
  messages     INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (source, account, session_id)
);

CREATE INDEX IF NOT EXISTS idx_session_last ON session (last_at);

CREATE VIRTUAL TABLE IF NOT EXISTS msg_fts USING fts5(
  text,
  quote_text,
  tokenize = 'unicode61'
);

CREATE TABLE IF NOT EXISTS sync_state (
  source  TEXT NOT NULL,
  account TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  synced_at   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (source, account)
);
`
