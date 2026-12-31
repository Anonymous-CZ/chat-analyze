// 与 Go 侧 internal/model、internal/index 的 JSON 结构一一对应。
// 服务端是唯一真相：类型文案、来源列表都由 /api/meta 下发，前端不硬编码。

export interface KindSpec {
  kind: string;
  label: string;
  category: "text" | "media" | "rich" | "system";
  icon: string;
  searchable: boolean;
  placeholder: string;
}

export interface SourceMeta {
  id: string;
  displayName: string;
}

export interface Info {
  version: string;
  buildTime: string;
  startedAt: string;
  dataRoot: string;
  indexPath: string;
  ffmpegOk: boolean;
}

export interface Meta {
  info: Info;
  kinds: KindSpec[];
  sources: SourceMeta[];
  schema: number;
}

export interface Attachment {
  type: string;
  path: string;
  fileName?: string;
  mime?: string;
  size?: number;
  width?: number;
  height?: number;
  duration?: number;
  thumb?: string;
  /** 原图在服务端的地址（可能带签名、会过期），本地缺失时可作为兜底 */
  url?: string;
}

export interface Quote {
  messageId?: string;
  sender?: string;
  kind?: string;
  text?: string;
}

export interface Message {
  id: string;
  source: string;
  account: string;
  sessionId: string;
  seq: number;
  sentAt: string;
  senderId?: string;
  senderName?: string;
  isSelf?: boolean;
  kind: string;
  text?: string;
  /** 聊天软件自带的「语音转文字」结果（仅当本地库确实保存时才有） */
  voiceText?: string;
  quote?: Quote;
  attachments?: Attachment[];
  extra?: Record<string, string>;
}

export interface Member {
  id: string;
  name?: string;
  remark?: string;
  avatar?: string;
  isSelf?: boolean;
}

export interface Session {
  initialInsight?: "关系";
  id: string;
  source: string;
  account: string;
  name: string;
  remark?: string;
  type: string;
  avatar?: string;
  memberCount?: number;
  lastAt: string;
  lastText?: string;
  lastKind?: string;
  messages: number;
  members?: Member[];
  /** 融合视图下这条会话来自哪些来源（wechat / dingtalk） */
  sources?: string[];
}

export interface Hit {
  message: Message;
  sessionName: string;
  source: string;
}

export interface KindBucket {
  kind: string;
  label: string;
  count: number;
}

export interface MonthBucket {
  month: string;
  count: number;
}

export interface Overview {
  messages: number;
  sessions: number;
  sources: Record<string, number>;
  firstAt: string;
  lastAt: string;
  monthly: MonthBucket[] | null;
  kinds: KindBucket[] | null;
  topSessions: Session[] | null;
  indexSizeKb: number;
}

export interface AccountRef {
  source: string;
  account: string;
  sessions: number;
  lastAt: string;
}

export interface ModelView {
  id: string;
  name: string;
  baseUrl: string;
  model: string;
  contextWindow: number;
  reasoning?: string;
  /** 每分钟请求上限，0 = 不限 */
  rpm?: number;
  /** 工具调用能力探测结论：空 = 未探测 / yes / no */
  supportsTools?: "yes" | "no" | "";
  toolProbeAt?: string;
  hasKey: boolean;
  /** API Key 末 4 位，用于确认当前用的是哪一把 */
  keyHint?: string;
}

export interface StickerItem {
  key: string;
  ext: string;
  bytes: number;
  status: "new" | "ai" | "reviewed" | "ignored";
  label: string;
  tags: string[];
  aiLabel: string;
  aiTags: string[];
  aiConf: number;
  aiModel: string;
  aiAt: string;
  sources: string;
  hits: number;
  updatedAt: string;
}

export interface StickerStats {
  total: number;
  new: number;
  ai: number;
  reviewed: number;
  ignored: number;
  hits: number;
}

export interface StickerJob {
  running: boolean;
  kind: string;
  done: number;
  total: number;
  ok: number;
  message: string;
  error?: string;
  startedAt: string;
  endedAt?: string;
  /** 本次打标的目标表情 key；前端按它给每张卡片显示 loading */
  keys?: string[];
  /** 已处理完的 key（成功或失败），处理完一张撤一张 loading */
  doneKeys?: string[];
}

export interface ExportEnv {
  admin: boolean;
  dataRoot: string;
  ffmpegOk: boolean;
  platform: string;
  archives: number;
}

export interface ExportAccount {
  source: string;
  id: string;
  displayName?: string;
  version?: string;
  available: boolean;
  note?: string;
  exported: boolean;
}

export interface ExportProgress {
  phase: string;
  current: number;
  total: number;
  message?: string;
  err?: string;
}

export interface ExportEvent {
  id: number;
  at: string;
  kind: "log" | "phase" | "error" | "done";
  account?: string;
  text?: string;
  progress: ExportProgress;
}

export type ExportSpeed = "safe" | "balanced" | "max";

export interface ExportSnapshot {
  selectedSpeed?: ExportSpeed;
  speedRevision: number;
  indexed?: boolean;
  appliedSpeed?: ExportSpeed;
  appliedWorkers?: number;
  batchActive?: boolean;
  jobId: string;
  revision: number;
  savedSessions: number;
  savedMessages: number;
  warnings?: string[];
  status: "" | "blocked" | "pausing" | "paused" | "interrupted" | "resuming" | "running" | "cancelling" | "finalizing" | "cancelled" | "succeeded" | "failed" | "warning";
  request?: ExportStartInput;
  problems?: string[];
  running: boolean;
  dest: string;
  total: number;
  done: number;
  failed: number;
  current?: string;
  /** 当前账号内的会话进度（第几个 / 共几个）；阶段不是解析时为 0 */
  step?: number;
  steps?: number;
  /** 当前账号的完成度 0..1（按阶段加权），比 step/steps 更适合画进度条 */
  accountProgress?: number;
  phase?: string;
  message?: string;
  startedAt?: string;
  endedAt?: string;
  nextId: number;
  /** 本次是「按会话导出」产生的片段快照，不并入主索引 */
  partial?: boolean;
}

export interface ExportStartInput {
  accounts: string[];
  dest?: string;
  full: boolean;
  withMedia: boolean;
  /** 导出完成后立刻按 CDN 地址抓表情（地址有时效，越早越好） */
  downloadStickers: boolean;
  /** 非空时只导出这些会话（片段快照，一次只能一个账号） */
  sessions?: string[];
  /** 媒体处理档位：safe（1 路）/ balanced（2 路）/ max（最多 6 路） */
  speed?: ExportSpeed;
  /** 图片先不转码，归档保留 wxgf，查看时按需转码 */
  deferImages?: boolean;
}

/** 按会话导出面板里的一行（来自归档，不走索引） */
export interface ExportSession {
  id: string;
  name: string;
  remark?: string;
  type?: string;
  messages: number;
  lastAt?: string;
  memberCount?: number;
}

export interface ExportSessionList {
  account: string;
  /** 该账号还没有可用归档，必须先完整导出一次 */
  needsExport: boolean;
  sessions: ExportSession[];
}

export interface TranscodeEnv {
  cacheDir: string;
  /** 数据根旁的默认位置（「恢复默认」用） */
  defaultCacheDir: string;
  ffmpegOk: boolean;
  running: boolean;
}

export interface TranscodeEvent {
  id: number;
  at: string;
  kind: "log" | "phase" | "error" | "done";
  text?: string;
}

export interface TranscodeSnapshot {
  running: boolean;
  source?: string;
  account?: string;
  sessionId?: string;
  total: number;
  done: number;
  failed: number;
  phase?: string;
  message?: string;
  cacheDir?: string;
  startedAt?: string;
  endedAt?: string;
  nextId: number;
}

export interface TranscodeStartInput {
  source: string;
  account: string;
  /** 为空表示整个账号 */
  sessionId?: string;
}

export interface SyncStats {
  archives: number;
  skipped: number;
  sessions: number;
  messages: number;
  elapsedMs: number;
}

/** 外部导出的聊天记录，补进已有归档会话；zip > json > text 三选一 */
export interface ImportInput {
  source: string;
  account: string;
  sessionId: string;
  sessionName?: string;
  /** 「我」在聊天里的昵称；留空时后端从已有消息推断 */
  self?: string;
  /** 归档里没有的会话自动新建（全量补全） */
  createMissing?: boolean;
  /** 用户已确认超大导入 */
  confirmLarge?: boolean;
  text?: string;
  /** zip 压缩包的 base64（内含 txt 或 chat-analyze.json） */
  zipBase64?: string;
  /** 直接上传的固定 schema JSON */
  jsonText?: string;
}

export interface ImportSessionResult {
  sessionId: string;
  sessionName: string;
  added: number;
  skipped: number;
  total: number;
  created: boolean;
  firstAt?: string;
  lastAt?: string;
}

export interface ImportResult {
  sessions: ImportSessionResult[];
  parsed: number;
  added: number;
  skipped: number;
  created: number;
  unmatched?: string[];
  // 单会话模式的兼容字段
  sessionId?: string;
  sessionName?: string;
  sessionTotal?: number;
  firstAt?: string;
  lastAt?: string;
  bytes?: number;
  /** 格式化后的坏消息位置，例如「施睿华.txt 第 12 行」 */
  badLines?: string[];
  badLineCount: number;
  files?: string[];
  ignored?: string[];
  warnings?: string[];
  synced: SyncStats;
}

export interface GroupItem {
  session: Session;
  choice: "auto" | "keep" | "hide";
  hidden: boolean;
  matched: boolean;
  evidence: {
    real: number;
    self: number;
    lastSelf: number;
    reliable: boolean;
    sample: number;
    days: number;
    promo: number;
    promoDays: number;
    repeats: number;
    notices: number;
    reason: string;
  };
}

export interface GroupReport {
  automatic: boolean;
  include: boolean;
  total: number;
  hidden: number;
  messages: number;
  hiddenMessages: number;
  groups?: GroupItem[];
}

export type GroupChange =
  | { action: "automatic" | "include"; enabled: boolean }
  | { action: GroupItem["choice"]; source: string; account: string; id: string };
