---
name: chat-analyze-architecture
overview: 新仓库 chat-analyze 从空白起步，重构 wechatDataBackup-main：Go 内核 + TypeScript 前端，单主程序内嵌多 IM 解析适配器，Web 优先并可套桌面壳，用带版本的标准归档格式解耦来源与索引，并接入统一 UI 设计规范（安装 frontend-design skill + DESIGN.md）。
design:
  architecture:
    framework: react
    component: shadcn
  styleKeywords:
    - 深色数据工作台
    - 克制留白
    - Linear 质感
    - 三栏可调栅格
    - 微动效
    - 阅读优先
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
      - "#232938"
      - "#F7F8FA"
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
  - id: scaffold-model-archive
    content: 搭建仓库骨架，定义统一消息模型与带 schemaVersion 的归档格式，补架构与格式文档
    status: completed
  - id: ui-design-spec
    content: 用 [skill:find-skills] 安装 frontend-design 并产出 DESIGN.md 与 Tailwind token
    status: completed
    dependencies:
      - scaffold-model-archive
  - id: wechat-adapter
    content: 用 [subagent:code-explorer] 定位源实现，重构微信 v3/v4 适配器：发现、密钥链、解密、解析
    status: completed
    dependencies:
      - scaffold-model-archive
  - id: media-pipeline
    content: 实现媒体管线：dat 解码、wxgf 转 JPG、silk 转 MP3、ffmpeg 探测与并发池
    status: completed
    dependencies:
      - wechat-adapter
  - id: dingtalk-adapter
    content: 用 Go 重写钉钉适配器：探测、PBKDF2 密钥推导、解密、消息解析，产出统一归档
    status: completed
    dependencies:
      - scaffold-model-archive
  - id: index-query
    content: 实现只依赖归档的索引层：FTS5 中文检索、双水位增量同步、融合视图、/api/meta
    status: completed
    dependencies:
      - wechat-adapter
      - dingtalk-adapter
  - id: server-ai
    content: 实现装配层与 HTTP/SSE 服务，完成 AI 上下文构建、流式输出与只读工具循环
    status: completed
    dependencies:
      - index-query
      - media-pipeline
  - id: frontend-app
    content: 按 DESIGN.md 实现概览、会话、搜索、设置、AI 抽屉五个页面
    status: completed
    dependencies:
      - ui-design-spec
      - server-ai
  - id: packaging-verify
    content: 用 [skill:agent-browser] 截图验收界面，再用 [skill:verification-before-completion] 跑通构建与 doctor
    status: completed
    dependencies:
      - frontend-app
---

## 产品概述

从零构建 chat-analyze：一个本地优先的聊天记录解析与分析工具。它替代现有 wechatDataBackup-main 项目，用统一语言、统一模块边界重写，使其能持续接入新的聊天软件，并把解析结果交给用户自己配置的 AI 进行分析。

## 核心功能

- **接入检测**：自动发现本机已登录/已安装的聊天软件（首期微信 3.x/4.x、钉钉），列出可导出账号
- **数据解析**：提取密钥、解密本地数据库、解析文本/图片/语音/视频/文件/引用/卡片等消息，统一归档
- **媒体还原**：图片解密、语音转 MP3、HEVC 转 JPG、视频与附件可播放可下载
- **统一浏览**：会话列表、消息流、跨来源融合视图（同名会话合并按时间混排）、多账号切换
- **检索统计**：中文全文检索（两字即可命中）、时间/类型/成员筛选、概览统计（消息量趋势、类型分布、活跃会话）
- **AI 分析**：用户自填任意 OpenAI 兼容服务（含本地模型），支持一次性上下文分析与模型自主检索两种模式，流式输出，结果可回跳到原文
- **自检与诊断**：密钥/数据/转码环境一键自检，失败给出可执行建议

## 交付形态

- 单个可执行程序，内含命令行、本地服务、索引与 AI，各聊天软件解析器为内置适配器
- 默认启动本地服务并自动打开浏览器；同一份界面可另行套壳为桌面应用
- 界面与所有源码全部开源，不再出现闭源产物

## 视觉预期

一个安静的、以数据为主的深色工作台：左侧会话列表、中间消息流、右侧 AI 分析抽屉三栏并列；概览页有消息热力图与分布图；交互克制，搜索与会话切换无跳页感，AI 结果逐字流出。

## 技术选型

| 层 | 选型 | 理由 |
| --- | --- | --- |
| 内核语言 | Go 1.22+ | 复用源项目 13k 行取证/解密/转码资产；单静态二进制 |
| SQLite | `modernc.org/sqlite`（pure-Go，内置 FTS5） | 免 gcc/CGO，单 exe 分发；风险：需验证 FTS5 与大批量写入性能，不达标则回退 `mattn/go-sqlite3` + `-tags sqlite_fts5` |
| 前端 | React 19 + TypeScript + Vite 7 + Tailwind CSS + shadcn/ui | 沿用源项目已验证栈，补齐路由与数据层 |
| 路由/数据 | TanStack Router + TanStack Query | 替代源项目 `useState` 层层 props 传递与手写 fetch |
| 桌面壳 | Wails v2（可选产物） | Go 原生，无 Rust 工具链；复用同一份 `web/dist` |
| 加密存储 | Windows DPAPI（`internal/platform/secret`） | 与源项目一致，密钥与 API Key 不明文落盘 |
| AI | 自研 OpenAI 兼容客户端（SSE + tool calling），Ollama 同协议适配 | 一份客户端覆盖云端与本地模型 |
| 构建 | `build.ps1`（单 exe）+ `wails build`（可选 GUI） | 与源项目 `build.ps1` 习惯一致 |


## 实现策略

核心是**三层解耦**：`Source 适配器 → 标准归档 → 统一索引`。适配器是唯一接触原始数据库/进程内存的层；它产出的归档是唯一的跨层数据契约；索引层只读归档，不 import 任何来源包。这一层是本次重构最关键的改动——源项目正是 `pkg/index` 反向 import `pkg/wechat`/`pkg/dingtalk` 导致新增 IM 必须改索引。

```mermaid
graph TD
    A[cmd/chat-analyze 单入口] --> B[internal/app 装配层]
    B --> C[internal/source 适配器注册表]
    C --> C1[source/wechat v3 v4]
    C --> C2[source/dingtalk]
    C1 --> D[internal/archive 标准归档]
    C2 --> D
    D --> E[internal/index 索引与查询]
    E --> F[internal/server HTTP/SSE]
    F --> G[web/ React SPA]
    G --> H[internal/ai 分析层]
    H --> E
    C1 --> I[internal/media 转码服务]
    F --> I
```

**关键决策与取舍**

1. **一个程序而非每个 IM 一个 exe**：用户装 5 个 exe 必然出现版本漂移与引导断裂。以"带 `schemaVersion` 的标准归档"做解耦边界，将来某个适配器要独立升级时，只需把该适配器改成子进程读取同一归档格式，主程序无需改动。
2. **3.x/4.x 用接口而非文件分支**：源项目有四对 `xxx` / `xxxV4` 复制实现。新设计为 `wechat.Provider` 接口 + `v3`/`v4` 两个实现 + 版本探测器，解密/图片/数据层各自接口化。
3. **类型文案单一来源**：源项目在 `pkg/index/stats.go`、`web/src/lib/format.ts`、`dingwave config.py` 三处维护同一份中文类型名。新方案由 `internal/model/kind.go` 唯一定义，经 `GET /api/meta` 下发，前端不再硬编码。
4. **去掉可变全局状态机**：源项目 `cmd/wdb/serverState` 一个结构体持有索引/钉钉/表情/模式，handler 直接读。新方案 `internal/app.Service` 通过构造函数注入依赖，按职责拆为 `Library`（数据源与索引）、`Media`、`Assistant` 三个服务。
5. **钉钉全量 Go 重写**：Python 侧只有 2.3k 行且核心是 PBKDF2 + MD5 推导密钥，Go 标准库 + `golang.org/x/crypto` 可直接实现，彻底消灭双运行时与隐式 JSON 契约。
6. **性能**：索引表 `msg` + `msg_fts(fts5, content='')` 外部内容表避免正文双写；写入按会话分批事务（每 2000 条提交）；中文采用逐字切分（两字即可命中，无需分词词典）；增量同步以 `cursor`（会话水位）与 `table_cursor`（4.x 分表水位）双水位保证幂等。媒体转码走固定并发池 + 结果缓存，重复导出不重复转码。

## 实现要点

- **安全**：服务只监听 `127.0.0.1`，CORS 白名单 `localhost`；`/media/*` 请求路径必须 `filepath.Clean` 后校验落在已知数据根内，防目录穿越；API Key 与数据库密钥一律 DPAPI 加密；日志禁止打印密钥、消息正文与完整路径。
- **兼容**：归档格式一旦发布只做增量字段，`schemaVersion` 不匹配时给出明确升级提示而非静默跳过。
- **可测试性**：源项目测试硬编码了本机真实路径，新仓库必须用 `testdata/` 下脱敏 fixture（合成 SQLCipher 库、样例 XML/appmsg、样例 dat/wxgf/silk 字节），禁止提交真实聊天数据。
- **法务**：新仓库为 MIT；移植源项目代码前需核对源仓库 LICENSE 条款与其 README 的"禁止商用"声明是否冲突，冲突部分仅借鉴算法思路并重写实现。
- **ffmpeg**：首期不内嵌（避免 +70MB），运行时按「配置路径 → 程序同级 → PATH」顺序探测，缺失时降级为保留原始文件并提示；`doctor` 命令输出探测结果。

## 目录结构

```
chat-analyze/
├─ go.mod                                  # module github.com/chenz/chat-analyze
├─ README.md                               # [NEW] 定位、三步上手、命令参考、隐私声明
├─ .gitignore                              # [NEW] 忽略 dist/ build/bin/ web/dist/ testdata/real/
├─ build.ps1                               # [NEW] 单 exe 构建 + 可选 wails build + 收集产物
├─ cmd/chat-analyze/main.go                # [NEW] 唯一入口：list/keys/export/serve/up/doctor 子命令
├─ internal/model/
│  ├─ message.go                           # [NEW] Message/Session/Contact/MediaRef/Quote 统一结构
│  ├─ kind.go                              # [NEW] 消息类型枚举 + 中文文案唯一来源（替代三处硬编码）
│  └─ account.go                           # [NEW] Account/Source 标识
├─ internal/archive/
│  ├─ manifest.go                          # [NEW] manifest.json（schemaVersion/source/account/counts）
│  ├─ writer.go                            # [NEW] 流式写 messages.jsonl + attachments/，原子落盘
│  └─ reader.go                            # [NEW] 读取校验，版本不匹配给出升级提示
├─ internal/source/
│  ├─ source.go                            # [NEW] Source 接口（Discover/Export）+ Account 定义
│  ├─ registry.go                          # [NEW] 编译期适配器注册表，新增 IM 只改这里
│  ├─ wechat/
│  │  ├─ provider.go                       # [NEW] Provider 接口 + v3/v4 版本探测与选择
│  │  ├─ v3/provider.go                    # [MODIFY 自源项目] 3.x 发现与导出编排，剥离媒体逻辑
│  │  ├─ v4/provider.go                    # [MODIFY 自源项目] 4.x db_storage 定位与导出编排
│  │  ├─ v3/reader.go v4/reader.go         # [MODIFY 自源项目] 拆出纯读取层，去掉 XML/路径混杂
│  │  ├─ keyring/keys.go                   # [MODIFY 自源项目] 统一为单一策略链 Resolve
│  │  ├─ keyring/cache_windows.go          # [MODIFY 自源项目] DPAPI 缓存，去掉重复的 dataBlob
│  │  └─ sqlcipher/decrypt.go              # [MODIFY 自源项目] 页级解密，3.x 单 key / 4.x 每库 key
│  └─ dingtalk/
│     ├─ discover.go                       # [NEW 重写] 数据目录/uid/版本探测（替代 config.py）
│     ├─ decrypt.go                        # [NEW 重写] PBKDF2+MD5 推导 v2/v3 密钥 + 解密
│     ├─ parser.go                         # [NEW 重写] 会话/消息/富文本/卡片/引用解析（替代 parser.py）
│     └─ exporter.go                       # [NEW 重写] 产出统一归档（替代 exporter.py）
├─ internal/media/
│  ├─ service.go                           # [NEW] Range 流式服务 + 路径白名单校验
│  ├─ ffmpeg.go                            # [MODIFY 自源项目] 定位/能力探测/并发池，去掉双路径重复
│  ├─ image.go                             # [NEW] 3.x XOR / 4.x AES+xorKey dat 解码 + wxgf→jpg
│  └─ voice.go                             # [NEW] silk→PCM→mp3 统一封装
├─ internal/index/
│  ├─ index.go                             # [MODIFY 自源项目] 建表/Build/搜索，改为只依赖 model+archive
│  ├─ query.go                             # [NEW] 会话/消息分页/检索/统计查询
│  ├─ merge.go                             # [MODIFY 自源项目] 融合视图，基于 model 而非具体来源
│  └─ segment.go                           # [NEW] 中文逐字切分 + FTS 查询语法清洗
├─ internal/ai/
│  ├─ provider.go                          # [NEW] LLM Provider 接口（便于以后接 Anthropic/Gemini）
│  ├─ openai.go                            # [MODIFY 自源项目] OpenAI 兼容客户端，SSE + tool calling
│  ├─ config.go                            # [MODIFY 自源项目] 模型配置 + DPAPI 加密 Key
│  ├─ context.go                           # [MODIFY 自源项目] 上下文预算构建（原文/压缩）
│  ├─ agent.go                             # [MODIFY 自源项目] 只读工具循环
│  └─ tools.go                             # [MODIFY 自源项目] list_sessions/search/fetch/context/stats
├─ internal/server/
│  ├─ router.go                            # [NEW] 路由装配 + 中间件（CORS/日志/恢复）
│  ├─ handlers.go                          # [MODIFY 自源项目] /api/* 拆分到独立文件
│  ├─ ai.go                                # [MODIFY 自源项目] SSE 流式端点
│  └─ embed.go                             # [NEW] //go:embed webdist，SPA 回退
├─ internal/app/
│  └─ service.go                           # [NEW] 装配层，替代 serverState：Library/Media/Assistant
├─ internal/platform/
│  ├─ secret_windows.go                    # [MODIFY 自源项目] DPAPI 薄封装
│  └─ process_windows.go                   # [MODIFY 自源项目] 进程/句柄探测
├─ web/
│  ├─ package.json vite.config.ts tsconfig.json
│  ├─ tailwind.config.ts                   # [NEW] 消费 DESIGN.md 的 design token
│  └─ src/
│     ├─ main.tsx router.tsx
│     ├─ routes/{overview,session,search,settings,analyze}.tsx  # [NEW] 五个核心页面
│     ├─ components/{shell,session-list,message-stream,ai-drawer,charts}/ # [NEW] 复用块
│     ├─ lib/{api.ts,sse.ts,types.ts}      # [MODIFY 自源项目] 类型由 /api/meta 生成/对齐
│     └─ styles/tokens.css                 # [NEW] 取自 DESIGN.md
├─ docs/
│  ├─ DESIGN.md                            # [NEW] 设计语言、色板、栅格、组件与交互规范
│  ├─ ARCHITECTURE.md                      # [NEW] 分层与扩展指南（如何新增一个 IM）
│  └─ ARCHIVE-FORMAT.md                    # [NEW] 归档格式规范 + schemaVersion 演进规则
└─ testdata/
   ├─ fixtures/                            # [NEW] 合成 SQLCipher 库/XML/dat/wxgf/silk 字节
   └─ README.md                            # [NEW] 说明如何生成，禁止提交真实聊天数据
```

## 关键结构

```
// internal/source/source.go —— 新增 IM 的唯一扩展点
type Source interface {
    ID() string                                  // "wechat" | "dingtalk"
    Discover(ctx context.Context, o DiscoverOptions) ([]model.Account, error)
    Export(ctx context.Context, acc model.Account, dst string, o ExportOptions, p ProgressFunc) (*archive.Manifest, error)
}

// internal/archive/manifest.go —— 跨层唯一契约
type Manifest struct {
    SchemaVersion int       `json:"schemaVersion"`
    Source        string    `json:"source"`
    Account       string    `json:"account"`
    ExportedAt    time.Time `json:"exportedAt"`
    Sessions      int       `json:"sessions"`
    Messages      int       `json:"messages"`
}
```

【视觉与交互规范】

## 设计定位

深色优先的「数据工作台」。处理的是高度私密内容，界面必须安静、克制、可长时间阅读；用留白与层级而非色彩堆叠制造专业感。参考 Linear / Raycast 的克制质感，而非微信原版的拟物风。

## 布局架构

- **应用外壳**：顶部 48px 全局栏（品牌标 + 数据源切换「融合/微信/钉钉」+ 账号下拉 + `⌘K` 搜索 + 设置）；主体为三栏可调栅格（会话列表 280–360px | 消息流自适应 | AI 抽屉 0–480px 可折叠），底部无导航（桌面优先，不用移动端底栏）。
- **概览页**：顶部 4 张指标卡（消息总数、会话数、时间跨度、索引体积）；中部左侧 12 个月消息量热力图（GitHub 贡献图语言，深灰到主色渐变），右侧类型分布圆环图；下部活跃会话榜 Top 10，行悬停整行高亮并浮出「查看」。
- **会话页**：左栏会话按最后消息时间排序，头像 + 名称 + 摘要单行截断 + 未读数；选中态用 2px 左侧主色竖条 + 微弱底色，不用整块高亮。消息流按日期分组吸顶，自己的消息右对齐、对方左对齐，媒体消息为固定比例圆角卡片带轻微内阴影。
- **AI 抽屉**：从右侧滑入，宽度可拖拽；顶部模式切换（上下文 / 深度检索）、范围选择器；正文流式输出带闪烁光标，工具调用显示为可折叠的「已检索 N 条」胶囊，点击跳回原文并短暂脉冲高亮该消息。
- **搜索**：`⌘K` 唤起居中浮层面板，输入即搜，结果按会话分组、命中词高亮，支持方向键上下选择、回车跳转。

## 视觉语言

- 深色底 `#0B0E14`，面板 `#12161F`，悬浮层 `#1A1F2B`，细边框 `#232938`（1px，不用阴影堆叠，仅弹层用 `0 16px 40px rgba(0,0,0,.45)`）。
- 主色靛蓝 `#6366F1`，只用于选中态、主按钮、焦点环与图表强调，绝不用于大面积背景。
- 消息气泡：对方 `#1A1F2B`，自己 `#2A2F52`（主色 20% 透明），圆角 14px，最大宽度 68ch，段间距 8px。
- 亮度层级靠「三级背景 + 二级文字」建立，不靠分割线堆叠；分割线只在日期分组与设置项之间出现。

## 动效与反馈

- 全部动效 150–240ms、`cubic-bezier(.2,.8,.2,1)`；仅 transform 与 opacity，不动 layout 属性。
- 会话切换用 120ms 交叉淡入，不做整页位移；抽屉用 translateX + 遮罩淡入；AI 流式每段文字 fade-up 4px。
- 尊重 `prefers-reduced-motion`，降级为无位移直出；焦点环统一 2px 主色 + 2px 偏移，键盘全程可达。

## 响应式

桌面 1280px+ 三栏全展开；1024–1280 折叠 AI 抽屉为按钮触发；<1024 会话列表变为可滑出侧板。不设计手机端布局，但保证窄窗不横向滚动。

## 落地要求

所有颜色、间距、圆角、字号只允许来自 `docs/DESIGN.md` 的 token，映射到 `web/src/styles/tokens.css` 与 `tailwind.config.ts`；任何新组件必须复用已定义 token，禁止出现硬编码色值。组件层用 shadcn/ui（Radix 基座）保证无障碍与焦点管理一致。

## Agent Extensions

### Skill

- **find-skills**
- Purpose: 当前环境未安装任何前端/UI 设计类 skill。用该 skill 检索并安装官方 `frontend-design`（已确认本机插件市场存在 `~/.codebuddy/plugins/marketplaces/codebuddy-plugins-official/plugins/frontend-design`，可直接启用，无需联网）。
- Expected outcome: `frontend-design` 出现在可用 skill 列表中，后续所有界面绘制任务都通过它产出，避免"AI 通用审美"和风格漂移。

- **agent-browser**
- Purpose: 前端页面完成后，用真实浏览器打开本地服务，逐页截图（概览/会话/AI 抽屉/搜索浮层）并与 `docs/DESIGN.md` 对照。
- Expected outcome: 每个页面至少 1 张桌面宽度截图；能明确指出与设计规范的偏差并修正，形成可视化验收证据。

- **verification-before-completion**
- Purpose: 收尾阶段逐项跑通可执行验证（`go vet`、`go test ./...`、`build.ps1` 产物存在、`doctor` 全绿、`serve` 能起并返回 200），而不是口头声称完成。
- Expected outcome: 每条验收标准都有实际命令输出作为证据；未达标的项如实列出而非掩盖。

### SubAgent

- **code-explorer**
- Purpose: 迁移源仓库 Go 代码时，精确定位 3.x/4.x 四对重复实现的原始逻辑、调用关系与边界，避免凭记忆重写导致解密/转码行为回归。
- Expected outcome: 每个迁移模块都有"源文件路径 + 原始职责 + 拆分后归属"的对照清单，迁移后行为可逐条回溯验证。