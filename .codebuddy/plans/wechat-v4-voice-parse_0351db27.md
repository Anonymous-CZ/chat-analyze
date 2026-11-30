---
name: wechat-v4-voice-parse
overview: 为微信 4.x 补齐语音消息解析：从解密后的 media_*.db/VoiceInfo 取 silk 字节转 MP3 写入归档并与消息关联，同时探测并只读携带微信已有的语音转写文本（新增独立字段，参与 FTS 与 AI 上下文，不覆盖正文）。
todos:
  - id: probe-voice-schema
    content: 新增 probe 子命令与 wechat/probe.go，打印 VoiceInfo 结构与转写列，用户本机跑一次
    status: completed
  - id: v4-voice-reader
    content: Use [skill:golang-database] 实现 v4/voice.go 并改造 reader/messages/content：打开 media_*.db、双键关联、按需取 voice_data、清空语音 XML
    status: completed
  - id: archive-export-wiring
    content: Use [skill:golang-safety] 归档加 VoiceText/SchemaVersion=2，export.go 用 voiceProvider 统一 v3/v4 转 MP3 与时长
    status: completed
    dependencies:
      - v4-voice-reader
  - id: index-ai-integrate
    content: 索引加 voice_text 与 SchemaVersion=4，FTS、查询、AI 上下文纳入转写
    status: completed
    dependencies:
      - archive-export-wiring
  - id: web-voice-text
    content: 消息流语音下展示转文字与时长，搜索命中显示转写文本
    status: completed
    dependencies:
      - index-ai-integrate
  - id: fixtures-and-tests
    content: Use [skill:golang-testing] 合成 VoiceInfo 用例与 mkfixture 语音样本，覆盖命中、回退、缺表、无转写列
    status: completed
    dependencies:
      - v4-voice-reader
      - archive-export-wiring
  - id: verify-real-data
    content: Use [subagent:code-explorer] 跑 vet/test/build.ps1 -WithWeb，并用真实 4.x 单会话核对 MP3 与转写
    status: completed
    dependencies:
      - index-ai-integrate
      - web-voice-text
      - fixtures-and-tests
---

## 产品概述
为微信 4.x 补齐语音消息解析能力：目前 4.x 语音在归档里只是 `[语音]` 占位符，本次要让每条语音都能取回原始音频、转成可播放的 MP3 并在会话消息流里就地播放；同时如实处理「微信自己转过文字」的情况——只要能读到就展示并可被检索，读不到就完全不影响其他功能，也不产生任何重复消息。

## 核心功能
- **语音还原**：微信 4.x 导出时从本地语音库取回音频，转成 MP3 写入归档，消息流里直接播放，不再显示「语音未导出」。
- **时长展示**：从消息自带的语音长度解析出秒数，播放器旁显示时长。
- **转写文本（只读现有数据）**：若本地库里确实存了微信的「语音转文字」结果，则作为语音消息的附注展示，界面标注「转文字」；若没有，保持现状静默跳过，不引入任何识别模型。
- **转写参与检索**：有转写时，语音消息可以被关键词搜到、也能进入 AI 上下文，但正文仍是空的，不会被当成普通文字消息，也不改变类型统计口径。
- **不重复、不污染**：绝不生成额外的文字消息；语音消息内部的 XML 原文不再进入全文索引与 AI 上下文（当前 4.x 存在此泄漏）。
- **自查探针**：提供一条诊断入口，用户在真实数据上先跑一次，看到语音库有哪些表、哪些列、是否真的存在转写字段，再据此确认结论，而不是凭猜测。


## 技术栈
沿用现有栈，不新增任何依赖与模型：
- Go 1.21 + cgo（`mattn/go-sqlite3`、`git-jiadong/go-silk`、`git-jiadong/go-lame`），所有命令带 `-tags sqlite_fts5`
- SQLite FTS5 索引；React + TypeScript + TanStack Query 前端
- 归档 `SchemaVersion` 1 → 2（纯新增 `omitempty` 字段），索引 `SchemaVersion` 3 → 4（触发一次性重建）

## 实现方案
**总体策略**：4.x 语音的音频本体不在文件系统里，而在解密后的 `db_storage/message/media_*.db` 的 `VoiceInfo` 表中。因此分三条线推进：先探针确认字段（用户真实数据），再在 v4 适配器内实现「消息 → 语音行 → BLOB」的定位与取字节，最后由既有的导出管线复用 `media.SilkToMP3` 落盘。转写文本只作为独立字段旁路携带，不触碰 `Text`。

**关键决策与理由**：
1. **探针先行**（`probe` 子命令）：不同微信小版本 `VoiceInfo` 列名（`svr_id` 有无、转写列有无）差异很大，公开资料互相矛盾。复用现成的 `resolveKeys` + `prepareDecrypted` 把库解密到临时目录后，只读 `sqlite_master` 与 `PRAGMA table_info`，打印列名、行数、`voice_data` 长度与前 4 字节 hex（不打印任何正文），核对完 `cleanup`。这样后续实现不是建立在猜测上，也直接回答了「微信自动转文字到底有没有记录」。
2. **双键关联**：`VoiceInfo.chat_name_id` 经该分片的 `Name2Id` 映射成会话 username，再 md5 得到与 `Msg_<md5>` 同构的键；单条消息优先用 `svr_id = message.server_id`，缺失时回退 `(会话 md5, local_id, create_time)`。v4 的 `wrapMessage` 需要补 `wechat:serverId`、`wechat:localId` 到 `Extra`，否则没有可用的关联素材。
3. **索引只存轻量定位**：扫描时只 SELECT `rowid/local_id/create_time/svr_id/chat_name_id`，绝不把 `voice_data` 全量载入内存（语音可达数万条）；按消息命中后按 `rowid` 单条取 BLOB。内存从 O(总音频字节) 降到 O(语音条数 × 几十字节)。
4. **统一出口，去掉类型断言**：`export.go` 里现在写死 `if vr, ok := rd.(*v3.Reader)`。改为包内小接口 `voiceProvider { VoiceBytes(m model.Message) (silk []byte, transcript string, err error) }`，v3 加一个 3 行适配方法包装现有 `VoiceData`，v4 新实现。导出层不再感知版本，后续同来源新增解析路径也不用改导出。
5. **silk 兼容已在依赖层解决**：已核实 `go-silk` 的 `Decoder.Decode` 自身兼容 `0x02` 前缀与 `#!SILK_V3` 魔数两种头，因此 4.x `voice_data` 无需额外剥离，`internal/media/silk.go` 不需要改动（避免无谓改动带来的 v3 回归风险）。
6. **转写只旁路**：`model.Message` 新增 `VoiceText string json:"voiceText,omitempty"`；`Text` 恒为空（4.x 语音分支显式清空，修复 XML 泄漏）。索引新增 `voice_text` 列，FTS 输入改为 `Text` 与 `VoiceText` 拼接（两者都空才用 `[语音]` 占位），AI 上下文用统一的 `SearchText()` 取值。这样「能搜到、AI 能读」与「不覆盖正文、不算文字消息」同时成立。
7. **缺失即惰性**：探针若确认没有转写列，代码路径只是每次 `PRAGMA` 读一次列清单后缓存、之后不产生任何额外查询与字段写入；`VoiceInfo` 缺表、缺库、行缺失都只累加失败计数并写入 `manifest.Extra`（如 `wechat:voiceMissing`、`wechat:voiceText`），不中断导出。

**性能与可靠性**：
- 建索引：每个 `media_*.db` 一次元数据全扫，O(n)，典型 3.4k 行、内存 <1MB；只在首次用到语音时执行（`sync.Once`）。
- 取字节：按 `rowid` 主键点查，O(log n)；`media_*.db` 句柄与 `message_*.db` 分离，连接池各自为 1，worker 之间只会串行化不会死锁；MP3 编码仍是主成本，沿用 `maxMediaWorkers` 上限。
- 失败降级：解码失败只计 `svc.Fail()`，不写坏的 MP3，前端回退为现状文案；导出不因单条语音中断。
- 真实数据只读、临时目录解密后清理；探针与日志都不输出正文与 BLOB 内容。

## 实现注意事项
- `rows` 在循环内必须显式 `Close()`，**不能 `defer`**（索引/媒体库都是 `SetMaxOpenConns(1)`）；沿用现有 `//nolint:sqlclosecheck` 带理由的写法。
- `PRAGMA table_info` 结果必须缓存（每库一次），不要在每条消息上重查。
- `VoiceInfo` 可能没有 `rowid`（极端版本），定位列需在探针结果基础上选 `rowid`，回退 `data_index`；两条路径都要有测试。
- 不能改动 `internal/index` 对 `internal/source` 的依赖边界：索引只认识 `model.Message.VoiceText`，不认识微信表。
- 归档升版后，旧归档仍可读（`Validate` 只在「归档比程序新」时报错）；新归档会被旧二进制拒绝，属格式规范预期，需在 `docs/ARCHIVE-FORMAT.md`、README 各写一句。
- 前端不硬编码类型文案，`[语音]` 仍来自 `/api/meta`。

## 架构设计
```mermaid
flowchart LR
  A["v4 Messages 分页"] --> B["wrapMessage + Extra(serverId/localId)"]
  B --> C["content.KindVoice: 清空 Text, 取 length"]
  C --> D["voiceProvider.VoiceBytes"]
  D --> E["VoiceInfo 索引(内存, 轻量)"]
  E --> F["按 rowid 取 voice_data + 可选转写列"]
  F --> G["media.SilkToMP3"]
  G --> H["archive attachments/voices/*.mp3 + VoiceText"]
  H --> I["index: msg.voice_text + FTS"]
  I --> J["前端 audio + 转文字"]
```

## 目录结构
```
internal/
├── source/wechat/
│   ├── probe.go                 # [NEW] 语音 schema 探针：解密到临时目录后打印 media_*.db 表结构、VoiceInfo 列、行数、voice_data 长度与头部 hex，并检查消息表里名字含 trans/display 的列；禁止打印正文与 BLOB 内容
│   ├── export.go                # [MODIFY] 用包内 voiceProvider 小接口替代 *v3.Reader 类型断言；新增 attachVoice 负责转 MP3、填 Duration、写 VoiceText、失败计数
│   ├── v3/voice.go              # [MODIFY] 增加 VoiceBytes(m) 适配方法，包装现有 VoiceData(svrId)，行为不变
│   └── v4/
│       ├── reader.go            # [MODIFY] 打开 message 目录下 media_*.db 分片并纳入 Close；新增 voice 相关字段（mediaShards、voiceOnce、双键索引）
│       ├── messages.go          # [MODIFY] wrapMessage 补 wechat:serverId、wechat:localId 到 Extra，供语音关联
│       ├── content.go           # [MODIFY] 新增 case model.KindVoice：m.Text 置空（修复 XML 泄漏），解析 voicemsg 的 length/长度属性放入 Extra
│       ├── voice.go             # [NEW] 语音索引与取值：逐 media 分片 PRAGMA 列清单(缓存)、Name2Id 映射、svr_id 与 (md5(session),local_id,create_time) 双键、按 rowid/data_index 点查 voice_data、可选转写列探测
│       └── voice_test.go        # [NEW] 合成 SQLite fixture：svr_id 命中、svr_id 缺失回退、VoiceInfo 缺表、转写列存在/不存在、0x02 前缀保存原样
├── model/message.go             # [MODIFY] 新增 VoiceText 字段（omitempty）与 SearchText() 辅助（正文 → 转写 → 占位符）
├── archive/manifest.go          # [MODIFY] SchemaVersion 1 → 2，注释说明「仅新增 voiceText 字段」
├── index/
│   ├── schema.go                # [MODIFY] SchemaVersion 3 → 4；msg 表新增 voice_text 列
│   ├── index.go                 # [MODIFY] 写入 voice_text；FTS 输入改为 Text 与 VoiceText 拼接；会话摘要优先用转写
│   ├── query.go                 # [MODIFY] 消息分页与检索 select/scan 增加 voice_text，回填 VoiceText
│   └── index_test.go            # [MODIFY] 新增「语音转写可被两字关键词命中、语音无转写仍是占位符」用例
├── ai/
│   ├── context.go               # [MODIFY] 正文为空时用 VoiceText 作为 content，保留表情标签分支的原有判断条件
│   └── tools.go                 # [MODIFY] 检索结果与候选摘要同样走 SearchText()
cmd/
├── chat-analyze/main.go         # [MODIFY] 注册 probe 子命令并写入 usage，按 -account 选择账号
└── mkfixture/main.go            # [MODIFY] 演示归档增加一条语音消息（合成 PCM 经 go-lame 编码为 MP3）与一条带 voiceText 的语音
web/src/
├── lib/types.ts                 # [MODIFY] Message 增加 voiceText?: string
└── components/
    ├── message-stream.tsx       # [MODIFY] voice 分支：音频下渲染「转文字」文本块并显示时长，无转写保持现状
    └── search-palette.tsx       # [MODIFY] 命中行展示 text 或 voiceText（前缀标注来源）
README.md                        # [MODIFY] 更新 4.x 能力表与「已知限制」：语音已支持，转写仅在本地库存在时携带
docs/ARCHIVE-FORMAT.md           # [MODIFY] 记录 SchemaVersion 2 与 voiceText 字段语义
```

## 关键结构
```go
// internal/model/message.go：转写与正文严格分离，归档只增字段
VoiceText string `json:"voiceText,omitempty"`

// internal/source/wechat/export.go：导出层唯一的语音能力契约，v3/v4 各自实现
type voiceProvider interface {
	VoiceBytes(m model.Message) (silk []byte, transcript string, err error)
}
```


## Agent 扩展
### Skill
- **golang-database**
  - 用途：编写 `VoiceInfo` 的 `PRAGMA table_info`、`rowid` 点查与可选列探测，遵守单连接池下 `rows` 显式 `Close` 的既有纪律
  - 预期结果：所有查询句式经过审查，无 `defer` 占连接、无 N+1、列探测有缓存
- **golang-safety**
  - 用途：审查缺表、缺列、空 BLOB、`rowid` 不存在、并发建索引等边界，避免 nil map 与内存放大
  - 预期结果：缺失路径全部可降级、索引构建无数据竞争，`sync.Once`/`RWMutex` 使用正确
- **golang-testing**
  - 用途：用合成 SQLite fixture 写表驱动测试，覆盖命中、回退、缺表、无转写列等组合
  - 预期结果：新增用例稳定通过，不依赖真实聊天数据与本机绝对路径
### SubAgent
- **code-explorer**
  - 用途：一次性定位 v3 语音链路、导出管线、索引写入与 AI 上下文的确切调用点，避免遗漏上下游
  - 预期结果：给出精确文件与行号清单，实施改动一次到位，不留半截调用
