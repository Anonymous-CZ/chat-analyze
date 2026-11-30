# 架构

## 一句话

**来源适配器 → 标准归档 → 统一索引 → HTTP/SSE → SPA**，四层单向依赖，箭头不允许反向。

```
cmd/chat-analyze          唯一入口：list / keys / export / serve / up / doctor
        │
internal/app              装配层（构造函数注入，替代源项目的 serverState 全局单例）
        │
   ┌────┴─────┬──────────┬──────────┐
   ▼          ▼          ▼          ▼
internal/  internal/  internal/  internal/
 source     archive     index       ai
 (适配器)    (契约)     (查询)     (分析)
   │          ▲          │          │
   └──────────┘          └──────────┘
        │                     │
        ▼                     ▼
internal/media  ◄──── internal/server ────► web/ (React SPA)
```

## 为什么这样切

源项目 `pkg/index` 同时 import `pkg/wechat` 与 `pkg/dingtalk`，导致新增一个 IM 必须改索引包；
`pkg/wechat` 6k 行一个包承担取证、解密、转码、解析、导出五件事；3.x/4.x 是四对复制实现。
本仓库的对策是三条硬边界：

1. **只有 `internal/source/*` 能读原始数据库、扫进程内存、解析私有格式。**
2. **跨层只走 `internal/archive`**，版本号在 `manifest.json` 里。
3. **`internal/index` 只依赖 `internal/model` + `internal/archive`**，编译期就能发现越界依赖。

## 包职责

| 包 | 职责 | 不允许做的事 |
| --- | --- | --- |
| `internal/model` | 统一数据结构、消息类型文案唯一来源 | 出现任何来源特有常量 |
| `internal/archive` | 归档读写、路径越界校验、版本校验 | 知道微信/钉钉的存在 |
| `internal/source` | 适配器接口 + 注册表 | 被其他包反向 import |
| `internal/source/wechat` | 进程发现、密钥链、SQLCipher 解密、v3/v4 读取 | 写 HTTP、碰前端 |
| `internal/source/dingtalk` | 数据目录探测、PBKDF2 密钥推导、解密、解析 | 保留 Python 运行时 |
| `internal/media` | dat/wxgf(HEVC)/silk 转码、内置 ffmpeg 释放与探测、Range 服务 | 直接读来源数据库 |
| `internal/importer` | 外部文本（手机端 AI 导出）解析、去重、写入 `imports/` | 直接改写 `messages.jsonl` |
| `internal/index` | FTS5 建表、增量同步、检索、统计、融合视图 | import `internal/source/*` |
| `internal/ai` | Provider 抽象、上下文预算、SSE、工具循环 | 直连数据库，只走 index 查询接口 |
| `internal/server` | 路由、中间件、SSE、静态资源 embed | 持有可变全局状态 |
| `internal/app` | 依赖装配、生命周期、配置加载 | 写业务逻辑 |

## 关键设计决策

### 3.x / 4.x 用接口而非文件分支

```go
type Provider interface {
    Version() string                                     // "3.9.12" / "4.0.3"
    Discover(context.Context) ([]model.Account, error)
    Export(context.Context, model.Account, string, model.ExportOptions, ProgressFunc) (*archive.Manifest, error)
}
```

`wechat.Source` 负责探测版本并选择 `v3.Provider` 或 `v4.Provider`，二者共享
`keyring` 与 `sqlcipher`，只有「数据在哪、表怎么分、内容怎么解」不同。

### 类型文案单一来源

`internal/model/kind.go` 的 `kindSpecs` 是唯一真相，经 `GET /api/meta` 下发。
前端 `format.ts` 不再维护中文映射，三处硬编码的问题从根上消失。

### 索引不用来源口径

源项目的 `msg` 表是按微信字段设计的，钉钉消息要「凑」进去。本仓库的索引表只依赖 `model`：

```sql
msg(id, source, account, session_id, seq, sent_at, sender_id, sender_name, is_self, kind, text, ...)
msg_fts USING fts5(text, content='msg', content_rowid='rowid')  -- 外部内容表，正文不双写
session(id, source, account, name, remark, type, last_at, last_text, messages, member_count)
sync_state(source, account, kind, cursor)                        -- 双水位：会话水位 + 分表水位
```

写入用 `INSERT ... ON CONFLICT(source, account, id) DO UPDATE`，增量导出重复投递也不会产生脏数据。

### 导出是「有序并发管线」，不是串行回调

早期实现是在 `rd.Messages` 的分页回调里同步做附件处理，而每张 wxgf 都要起一个 ffmpeg
子进程——分页因此长时间停住，`SharedFFmpeg` 的 4 路并发从未真正用上。现在微信导出改成：

```
producer（分页读库）→ 有界 jobs → N 个 worker（解密/转码/下载/拷贝）→ collector（按 seq 重排写入）
```

- 只有 collector 调 `WriteMessage`，所以 `messages.jsonl` 的顺序与串行导出一致；
- worker 通过 `lockedSink` 串行写附件，同一源文件被多条消息引用时不会互相截断；
- 并发数由界面「速度/资源」档位决定（1 / 2 / min(NumCPU,6)），ffmpeg 进程数仍有全局上限；
- v3 语音取字节必须留在 producer 侧（`MediaMSG` 句柄也是单连接池，worker 里查会与分页抢连接）。

### 按会话导出是「合并」，不是片段快照

`index.Sync` 以 `(source, account)` 为单位整段重灌：归档变一次就删旧数据再全量插入。
`Writer.Commit` 本身是整份替换账号目录，所以按会话导出不能直接复用它：

- 写回当前数据根时走 `archive.NewMergeWriter`：旧归档里未选中的会话与消息逐行复制，
  附件用硬链接搬到新目录，只有选中的会话被整段替换，完成后照常同步索引；
- 这样既不会把其它会话当成「已删除」清掉，也不需要把几十万条历史消息重新写一遍；
- 导出到别的目录时没有可合并的旧归档，产物写成 `<dest>/partial-<时间戳>/` 的独立快照，
  并**跳过索引同步**（`index.Sync` 只会把它当成没有 manifest 的目录跳过）；
- 快照要 `up -data <该目录>` 单独打开，代价是附件与主归档重复占空间——这两点写在导出页的风险说明里。

### 媒体缓存与归档分离

「稍后转码」不写归档：导出时保留 `.wxgf`，`/media/<source>/<account>/<path>` 首次读取时
调 ffmpeg 转成 JPEG，写到 `缓存根/wxgf`（按归档绝对路径的 md5 命名，mtime 失效）。

缓存根默认是**数据根的兄弟目录** `media-cache`（`<app>/data` → `<app>/media-cache`），
跟着归档一起备份/清理；设置页可以改成别的目录，覆盖值持久化在
`%APPDATA%\chat-analyze\settings.json`，CLI 可用 `-cache` 临时指定。
改目录只影响之后的转码，旧缓存不会自动搬走。

会话页与设置页的「补转码」只是提前把缓存填好：

- 归档 `messages.jsonl` / `manifest.json` 的语义不变，删除缓存不影响数据；
- 中断补转码最坏是少几张缓存，不会出现「归档里一半 jpg 一半 wxgf」的坏状态；
- 代价是归档内仍是 `.wxgf`，第三方工具可能打不开（README 已知限制里写明）。

### 中文检索

FTS5 + `unicode61`，写入前逐字切分（`内部/index/segment.go`），两字即可命中，
不依赖分词词典。查询串同样逐字切分后拼 `AND`，并清洗 FTS 语法字符防止注入式语法错误。

### 没有全局状态机

源项目的 `serverState` 一个结构体持有索引、钉钉 Store、表情库、模式、媒体根，handler 直接读。
本仓库按职责拆为三个服务，在 `internal/app.NewService` 里构造并注入：

- `Library`：数据根扫描、归档发现、索引打开/重建、查询
- `Media`：路径白名单、Range 流式、转码
- `Assistant`：模型配置、上下文构建、SSE、工具循环

## 与初始选型不一致的地方（含理由）

计划里写了两个备选，实现时按「可构建、少依赖」的原则做了调整，记录在此避免后来者困惑：

| 项 | 计划 | 实际 | 理由 |
| --- | --- | --- | --- |
| SQLite 驱动 | `modernc.org/sqlite`（pure-Go） | `mattn/go-sqlite3` + `-tags sqlite_fts5` | 语音转码依赖 `go-silk` + `go-lame`，二者是 cgo，构建期必然需要 gcc；pure-Go 驱动换不来「免 gcc」，却牺牲 FTS5 成熟度与写入性能 |
| 前端路由 | TanStack Router | 自研 hash 路由（约 40 行） | 只有三个顶层视图，不涉及嵌套与 loader；少一个依赖，也避免路由代码生成的构建复杂度。数据层仍用 TanStack Query |
| 消息类型文案 | 后端 `/api/meta` 下发 | 同左（已实现） | — |

## 新增一个聊天软件

1. `internal/source/<name>/` 实现 `source.Source`（Discover / Export / Diagnose）；
2. 产物一律经 `archive.Writer`，不自定义格式；
3. 在 `internal/source/registry.go` 注册；
4. 前端与索引零改动，来源切换下拉框自动出现新项。

## 安全边界

- HTTP 只监听 `127.0.0.1`，CORS 白名单仅 `localhost` / `127.0.0.1`；
- `/media/*` 先 `archive.Resolve` 校验再打开文件，杜绝目录穿越；
- 密钥与 API Key 一律 DPAPI 加密（`internal/platform`），日志禁止打印密钥、消息正文、完整路径；
- 归档内不写本机绝对路径（`Account.DataDir` 标了 `json:"-"`）。

## 测试纪律

- 严禁提交真实聊天数据；`testdata/fixtures/` 只放合成样本（合成 SQLCipher 库、样例 XML、样例 dat/wxgf/silk 字节）；
- 禁止硬编码本机路径（源项目 `imgv4_*_test.go` 的反面教材）；
- 每个适配器至少有：版本探测、密钥推导、单条消息解析、归档往返 四个用例。
