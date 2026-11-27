---
name: export-speed-and-partial-export
overview: 为微信/钉钉导出增加「范围（整账号 / 勾选会话）+ 图片处理时机（立即转码 / 稍后按需）+ 速度资源档位」三组用户可选项，并给出资源占用与数据异常风险清单；新增会话页与账号级的「补转码」入口（只写本机缓存、不改归档），同时通过并发管线与去重提升导出速度。
design:
  architecture:
    framework: react
  styleKeywords:
    - 深色数据工作台
    - 克制
    - 分段控件
    - 渐进披露
    - 风险透明
  fontSystem:
    fontFamily: Noto Sans SC
    heading:
      size: 24px
      weight: 600
    subheading:
      size: 15px
      weight: 500
    body:
      size: 14px
      weight: 400
  colorSystem:
    primary:
      - "#6366F1"
      - "#818CF8"
      - "#4F46E5"
    background:
      - "#0B0E14"
      - "#12161F"
      - "#1A1F2B"
      - "#080A0F"
    text:
      - "#E6E9F0"
      - "#9BA3B4"
      - "#6B7280"
    functional:
      - "#34D399"
      - "#FBBF24"
      - "#F87171"
      - "#60A5FA"
todos:
  - id: media-options
    content: 扩展 ExportOptions 与 media.Service：延后转码、未转码计数、同源附件去重
    status: completed
  - id: media-pipeline
    content: 用 [skill:golang-concurrency] 把微信导出改为有序并发管线与可配并发度
    status: completed
    dependencies:
      - media-options
  - id: export-api
    content: 导出接口支持会话筛选、片段快照独立落盘、速度档位与跳过索引同步
    status: completed
    dependencies:
      - media-pipeline
  - id: transcode-job
    content: 新增转码后台任务与 /api/transcode 接口，含进度、取消与导出互斥
    status: completed
    dependencies:
      - media-options
  - id: export-ui
    content: 用 [skill:frontend-design] 实现导出页范围/会话清单/转码时机/速度档位/风险面板
    status: completed
    dependencies:
      - export-api
  - id: transcode-ui
    content: 实现会话页补转码按钮与设置页媒体缓存面板
    status: completed
    dependencies:
      - transcode-job
  - id: docs-verify
    content: 更新 README 与架构文档，跑 typecheck、vet、test、build.ps1 -WithWeb
    status: completed
    dependencies:
      - export-ui
      - transcode-ui
---

## 产品概述
为导出向导增加「可调配速 + 可选范围 + 可延后转码」三项用户决策，并把对应的系统资源占用与数据风险显式写在界面上，让用户在「快」与「稳」之间自行取舍。默认行为与今天一致，不改变既有归档语义。

## 核心功能
- **导出范围二选一**：整账号（现状）或「按会话挑选」——先选一个账号，加载其会话清单（可搜索、全选、显示消息数与最近时间），勾选若干会话后只导出这些会话。
- **片段导出独立落盘**：按会话导出写入带时间戳的独立快照目录（结构仍为 `wechat/账号/...`），不覆盖、不合并进主归档，也不触发主索引同步；完成后在日志中给出快照路径与打开方式。
- **图片处理时机二选一**：导出时立即转码（现状，归档内直接是 JPEG）或先不转码（归档内保留 `.wxgf`，查看时按需转码并写本机缓存）；导出结束统计并提示「本次未转码 N 张」。
- **速度档位**：保守 / 均衡 / 极速三档，控制媒体处理并发数，每档标注 CPU、内存、磁盘的预期影响；ffmpeg 并发上限不变，避免拖垮整机。
- **补转码入口**：会话页对「当前会话」、设置页对「整个账号」各一个后台任务，带进度、失败计数与取消；只写本机缓存，绝不改写 `messages.jsonl` 或 `manifest.json`。
- **风险说明面板**：导出页可折叠展开，分类列出资源占用与数据异常风险（含中断残留、缓存可删、归档内仍是 wxgf 等），由用户判断是否选择极速或延后转码。
- **CLI 对齐**：`export` 增加并发档位、延后转码、会话过滤参数，保证脚本与界面能力一致。


## 技术栈
沿用现有栈，不引入新依赖：Go 1.21（cgo + `-tags sqlite_fts5`）、`mattn/go-sqlite3`、`internal/media` 内置 ffmpeg、React 18 + TypeScript + TanStack Query + Tailwind（自研 UI kit，无第三方组件库）。

## 方案总览与关键决策

| 用户选项 | 实现方式 | 为什么这样选 |
| --- | --- | --- |
| 整账号 / 按会话 | `model.ExportOptions` 新增 `Sessions []string`；导出时用 `rd.Sessions()` 过滤后再走原有消息遍历 | 读取器本身就按 `sessionID` 查消息，过滤是零成本剪枝，工作量与选中会话数成正比 |
| 片段落盘 | 目标改为 `dest/partial-<20060102-150405>/wechat/<account>`，复用 `archive.Writer` 的临时目录 + 原子 rename | 归档是唯一跨层契约，绝不半途改写主归档；独立快照可被 `up -data` 直接打开 |
| 片段索引 | `runExport` 对片段导出跳过 `s.Sync`，改为日志提示 | `index.Sync` 按 `(source, account)` 整段重灌，片段并入会造成消息重复、旧会话被删；不并入即零异常 |
| 立即 / 延后转码 | `media.Service` 新增 `DeferImages`：dat 仍实时解密（需要当前密钥），但 wxgf 不再调用 ffmpeg，按 `.wxgf` + `Type=image` 落档 | 解密成本低且不可回放；ffmpeg 子进程才是耗时大头。`handleMedia` 已能对 `.wxgf` 按需转 JPEG 并缓存，前端 `type.startsWith("image")` 判断不受影响 |
| 速度档位 | `Speed` 映射为 `MediaWorkers`：保守 1 / 均衡 2 / 极速 `min(NumCPU, 6)`；`SharedFFmpeg` 信号量上限保持 `min(NumCPU,4)` 不变 | 并发收益在解码、贴图、文件拷贝与表情下载，ffmpeg 进程数仍受控，避免「极速」变「卡死」 |
| 补转码 | 新增 `internal/app/transcode.go` 后台任务，枚举 `.wxgf` 后调用 `Service.WxgfJPEG` 写缓存 | 只读归档 + 只写缓存，可随时删除缓存重建，最坏情况是重算而非数据损坏 |

## 并发管线（核心提速点）

今天的瓶颈很明确：`rd.Messages` 的 2000 条分页回调用例里**同步**执行 `attachMedia`，每张 wxgf 都要起一个 ffmpeg 子进程，分页因此长时间停住，`SharedFFmpeg` 的 4 路并发从未真正用上。

改为三段式流水线（新增 `internal/source/wechat/pipeline.go`，仅微信导出使用）：

```mermaid
flowchart LR
    P["producer：分页读库 + 取 v3 语音字节"] --> Q["jobs channel（有界）"]
    Q --> W1["worker 1：解密/转码/下载/拷贝"]
    Q --> W2["worker N：解密/转码/下载/拷贝"]
    W1 --> C["collector：按 seq 重排 + 顺序写 messages.jsonl"]
    W2 --> C
```

约束与细节：
- **顺序性**：producer 给每条消息分配全局 `seq`；worker 回传结果，collector 用 `pending map[int]` 只在 `seq == next` 时调用 `w.WriteMessage`，保证 `messages.jsonl` 与今天同序。
- **Writer 非并发安全**：只有 collector 调用 `WriteMessage/WriteSession`；worker 只经 `lockedSink`（`sync.Mutex` 包装 `WriteAttachmentBytes/CopyAttachment`）写附件，同一 rel 路径重复写会被去重。
- **内存上限**：`jobs` 缓冲 + worker 数即可封顶；不缓存整会话（图片解码峰值 ≈ worker 数 × 单图大小，极速档约几十 MB）。
- **v3 语音**：`VoiceData` 留在 producer 侧执行（`MediaMSG*.db` 池为 1，避免 worker 与分页查询抢连接），`SilkToMP3` 放 worker。
- **表情下载**：`stickerCache` 加锁，网络下载天然受益于并发。
- **取消**：producer/worker 共享 `ctx`，退出前 close(jobs)、drain 结果并 `w.Abort()`；`defer rows.Close()` 依旧禁用（单连接池死锁风险）。
- **进度**：`parse` 阶段沿用会话级进度，新增限频 `media` 阶段事件（如每 200 张一次），避免事件表被刷满 400 条。

## 片段导出语义（必须写进 UI 与文档）
- 一次仅支持一个账号（多账号勾选时报错「按会话导出一次只能选一个账号」），快照目录名带时间戳，天然不覆盖历史。
- 不会出现在主界面的账号/会话列表里；日志与结果卡显示完整路径，并提示「用 `up -data 该路径` 打开；主归档未改动」。
- `dest` 下多出一层快照目录后，`index.Sync` 会把它当成无 manifest 的目录跳过，不会污染索引；不影响已有 `pruneMissing` 清理逻辑。
- 钉钉暂不支持会话过滤，收到非空 `Sessions` 返回明确错误文案。

## 补转码任务
- 账号级：遍历 `<dataRoot>/<source>/<account>/attachments` 收集 `*.wxgf`；会话级：`archive.Open` + `IterateMessages` 过滤该会话，取附件相对路径，再映射到磁盘。
- 4 路并发调用 `media.Service.WxgfJPEG`，`ctx` 取消即停；计数 `total/done/failed`，ffmpeg 不可用时直接拒绝并给出提示。
- 与导出**互斥**：`StartExport` 检查转码任务、`StartTranscode` 检查导出任务，冲突返回 409 + 可读文案（共享 ffmpeg 信号量，叠加会互相拖慢且难以解释）。
- 事件流照抄导出页的「自增 ID + 轮询」模式（`since`），不引入 SSE。

## 用户可见的风险清单（页面上展示的文案骨架）
**系统资源**
- 极速档并发提高：CPU 峰值与风扇噪音上升，导出期间其它程序可能变慢。
- 内存：每个并发 worker 会整文件读入一张图片，极速档峰值约为保守档的数倍。
- 磁盘：解密临时目录约等于微信数据库总大小，位于系统临时目录；片段快照与主归档并存，附件会重复占用一份空间。
- ffmpeg：全进程最多 4 个转码进程，失败时保留原始文件并计数；`/media` 按需转码与补转码共享这 4 个名额。

**数据与行为**
- 片段快照独立存在，不并入主索引；主归档与索引不受影响，但也不会因此变新。
- 取消/崩溃会丢弃本次临时目录；已在 Commit 阶段写入的账号保持上次可用版本，可能残留 `.tmp-*`/`.old` 目录，可手工删除。
- 延后转码的归档内仍是 `.wxgf`，第三方工具可能打不开；本程序查看时会按需转码，首次打开会话要等一下。
- 补转码只写 `%LOCALAPPDATA%\chat-analyze\media-cache\wxgf` 缓存，删缓存不影响归档，只是下次要重新算。
- 解密失败的旧 `.dat`（`image:raw`）无法在查看时补转，仍需重新导出。

## 执行注意事项
- 性能：整体复杂度保持 O(消息数)，新增开销只有 `pending` 重排缓冲（大小 ≈ worker 数 + 通道长度）；不要为「提速」引入重复扫描归档或全量读入内存。
- 日志：沿用 `emit` 事件通道，正文与密钥绝不入日志；新阶段文案走 `web/src/lib/export-log.ts` 的映射表，不硬编码中文。
- 影响面：`internal/index` 与 `internal/archive` 的 schema 语义不动，仅在 `manifest.Extra` 增加 `partial`、`wechat:mediaDeferred` 两个字符串键（无 schema 版本升级）。
- 验证基线：`go vet -tags sqlite_fts5 ./...`、`go test -tags sqlite_fts5 ./internal/...`、`web/ npm run typecheck`、`build.ps1 -WithWeb`，最后用 `mkfixture` 造的合成归档跑一次片段导出与补转码。
- 前端只新增/修改既有 Tailwind token 类名，禁止硬编码色值，保持 `docs/DESIGN.md` 为唯一真相。

## API 契约（新增/变更）
- `POST /api/export/start`：请求体新增 `sessions: string[]`、`speed: "safe"|"balanced"|"max"`、`deferImages: boolean`；响应 `ExportSnapshot` 新增 `partial`。
- `GET /api/export/sessions?account=wechat:wxid_xxx`：返回 `{sessions:[{id,name,remark,type,messages,lastAt,memberCount}], needsExport:boolean}`，直接读归档，避免索引过期与 300 条上限。
- `POST /api/transcode/start`：`{source, account, sessionId?}`，返回 `TranscodeSnapshot`。
- `GET /api/transcode/events?since=N`：`{events, snapshot}`。
- `POST /api/transcode/cancel`。

## 目录结构

```text
chat-analyze/
├── internal/model/account.go                # [MODIFY] ExportOptions 增加 Sessions、DeferImages，补注释说明 MediaWorkers 语义
├── internal/media/service.go                # [MODIFY] Service 增加 DeferImages、Deferred 计数、同源附件去重；延后模式按 .wxgf + Type=image 落档，失败仍走 image:raw
├── internal/media/service_test.go           # [MODIFY] 覆盖立即/延后两条路径、去重命中、失败计数区分
├── internal/source/wechat/pipeline.go       # [NEW] 有序并发管线：producer → 有界 jobs → worker 池 → seq 重排 collector；lockedSink 串行化附件写；ctx 取消与 drain
├── internal/source/wechat/pipeline_test.go  # [NEW] 顺序保持、并发写入不丢消息、取消后无泄漏与无残留 goroutine
├── internal/source/wechat/export.go         # [MODIFY] 用管线驱动 attachMedia；应用 Sessions 过滤；manifest.Extra 记录 mediaDeferred / partial；沿用单会话失败不中断
├── internal/app/export.go                   # [MODIFY] 请求校验（会话过滤仅单账号）、speed→workers 映射、片段快照目录、跳过索引同步、互斥检查、结果日志
├── internal/app/export_sessions.go          # [NEW] 从归档列会话（archive.Open + Sessions），按 lastAt 倒序，返回 needsExport
├── internal/app/transcode.go                # [NEW] 补转码任务：枚举 wxgf、4 路并发写缓存、进度/取消/与导出互斥、失败计数
├── internal/server/export.go                # [MODIFY] 透传新字段；新增 handleExportSessions
├── internal/server/transcode.go             # [NEW] start/events/cancel 三个 handler，1MB body 限制与统一错误格式
├── internal/server/router.go                # [MODIFY] 注册 /api/export/sessions 与 /api/transcode/*（Go 1.21，无路径变量语法）
├── cmd/chat-analyze/main.go                 # [MODIFY] export 增加 -speed / -defer-images / -sessions，输出未转码计数与片段路径
├── web/src/lib/types.ts                     # [MODIFY] ExportStartInput、ExportSnapshot、TranscodeSnapshot、ExportSession 类型
├── web/src/lib/api.ts                       # [MODIFY] exportSessions、transcodeStart/Events/Cancel
├── web/src/lib/export-log.ts                # [MODIFY] 新增 media / partial / transcode 阶段文案
├── web/src/routes/export.tsx                # [MODIFY] 范围分段控件、会话勾选面板、图片时机、速度档位、风险折叠面板、结果路径提示
├── web/src/components/session-picker.tsx    # [NEW] 会话清单（搜索/全选/消息数/最近时间），加载中与 needsExport 引导态
├── web/src/components/message-stream.tsx    # [MODIFY] 头部「补转码」按钮 + 内联进度（与「分析这个会话」并列，不抢主操作）
├── web/src/routes/settings.tsx              # [MODIFY] 新增「媒体缓存」面板：账号选择、整账号补转码、进度、缓存路径
├── README.md                                # [MODIFY] 导出选项、片段快照语义、补转码与风险说明
├── docs/ARCHITECTURE.md                     # [MODIFY] 并发管线与选项决策、为何片段不并入索引
└── docs/ARCHIVE-FORMAT.md                   # [MODIFY] manifest.Extra 新增键与 .wxgf 保留语义
```


## 设计定位
沿用 `docs/DESIGN.md` 的「深色数据工作台」语言：安静、克制、内容优先，新增控件全部使用既有 token 与 `Panel/Button/Badge/Input` 组件，不引入新的视觉体系。新增交互以「渐进披露」为主：默认仍是「点一下就开始导出」，高级选项折叠在设置区，风险说明按需展开。

## 页面与区块
**1. 导出范围卡片**：`Panel` 内用两枚分段按钮「整账号导出 / 按会话导出」，选中态用 `accent/12` 底色 + `accent-hover` 文字。切到按会话后，账号区变为单选语义，下方展开 `SessionPicker`。

**2. 会话选择面板**：内嵌搜索框 + 「全选 / 清空」文字按钮；会话行展示名称、最近消息时间、消息数徽标，勾选行边框转 `accent/50`。未归档账号显示空态引导「先完整导出一次」；顶部常驻「已选 N 个会话 / 约 M 条消息」摘要。

**3. 导出设置**：保留「全量导出 / 包含媒体文件 / 同时下载表情包」，新增两行——「图片转码时机」两选一卡片（立即转码 / 稍后按需转码，副文案写明归档内保留 wxgf 与首次查看会慢）；「速度档位」三档分段控件（保守 / 均衡 / 极速），下方一行 `text-micro` 实时提示该档的并发数与 CPU 预期。

**4. 风险说明**：`details` 风格折叠面板，标题「系统资源与数据风险」，展开后分「资源占用」「数据与行为」两组 `text-micro` 列表。切到极速档或延后转码时自动展开并高亮相关条目，不弹二次确认框。

**5. 进度与结果**：复用现有进度条与日志区；结果卡新增 `Badge`「片段快照」与一行等宽路径（可选中复制），未转码时显示「未转码 N 张 · 可在会话页补转」并给出行内跳转按钮。

**6. 会话页补转码**：消息流头部「分析这个会话」左侧加一枚 `ghost` 按钮「补转码」，点击后就地变为 `转码 12/48` 的进度文本，完成后显示「已缓存 48 张」3 秒后淡回按钮态。

**7. 设置页媒体缓存面板**：`Panel` 内账号下拉 + 「整账号补转码」主按钮 + 细进度条 + 「缓存位置」等宽路径说明；与索引面板同级，视觉权重低于索引面板。

## Agent Extensions
### Skill
- **golang-concurrency**
  - Purpose: 设计并实现「producer → 有界 channel → worker 池 → seq 重排 collector」的有序管线，处理取消、drain、锁粒度与去重，避免 goroutine 泄漏与死锁。
  - Expected outcome: 管线代码通过 `go test -race` 级别的顺序与取消测试，`messages.jsonl` 顺序与改造前一致。
- **golang-performance**
  - Purpose: 复核并发度、内存峰值与分配热点，确认提速来自真正的并行而非重复 I/O，并给出档位参数依据。
  - Expected outcome: 形成「保守/均衡/极速」并发取值与内存峰值的实测结论，写进 README 与风险面板文案。
- **frontend-design**
  - Purpose: 在既有 Tailwind token 体系内实现分段控件、会话勾选面板与风险折叠面板，保证与新功能一致且不破坏设计规范。
  - Expected outcome: 导出页、会话页、设置页新增区块视觉统一，无硬编码色值，`npm run typecheck` 通过。
