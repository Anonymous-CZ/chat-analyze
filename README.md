# chat-analyze

本地优先的聊天记录解析与分析工具：解析你电脑上的聊天记录，交给你自己配置的 AI 去分析。

- **统一语言**：Go 内核 + React/TypeScript 前端。不再有 Python + Go + 原生 JS 三套运行时。
- **统一数据**：所有聊天软件解析成同一份带版本号的归档，索引与界面只认这一份。
- **可扩展**：新增一个聊天软件 = 新增一个 `internal/source/<name>` 适配器，索引与前端零改动。
- **本地优先**：服务只监听回环地址，数据库密钥与 API Key 用 Windows DPAPI 加密；
  只有你主动发起分析时，所选范围的聊天内容才会发送到你配置的模型服务。

## 上手（推荐：双击，全程不用命令行）

1. **双击 `chat-analyze.exe`**。它会自动找归档目录、增量建索引、打开浏览器。
2. 首次没有数据时，界面会直接停在 **导出页**：已经帮你列出本机检测到的账号，
   默认全选可用的，选好保存位置，点 **开始导出**。
3. 导出过程有进度条与日志，结束后索引自动更新，点 **查看数据** 即可浏览、检索、AI 分析。

微信 4.x 的密钥要读进程内存，页面顶部会提示当前权限；点 **以管理员身份重启** 会自动弹 UAC。
只想导钉钉的话，普通权限即可。

### 命令行方式（适合脚本 / 定时备份）

```powershell
.\chat-analyze.exe list                        # 列出账号
.\chat-analyze.exe export -out D:\backup -full # 导出为归档
.\chat-analyze.exe up -data D:\backup          # 起服务并打开浏览器
```

`up` 与双击等价；`serve` 只起服务不自动开浏览器。

导出微信 4.x 需要读取进程内存取密钥，**建议以管理员身份运行**；密钥会缓存在
`%LOCALAPPDATA%\chat-analyze\keys.dat`（DPAPI 加密），之后即使微信已退出也能增量导出。

## 命令

```text
list                              列出可识别的账号
keys   [-account 名字]            只提取并校验数据库密钥
export [-out 目录] [-full]        导出为标准化归档
serve  [-data 目录] [-addr ...]   启动本地查询服务
up     [-data 目录]               一键启动：自动找数据、建索引、开浏览器
doctor                            环境自检（账号/密钥/ffmpeg/数据）
version                           打印版本与构建时间
```

通用参数：`-data` 归档根目录（默认 `./data`）、`-ffmpeg` 指定 ffmpeg、
`-manual` 手工指定账号数据目录、`-account` 只处理指定账号。

## 界面

顶栏左侧是主导航（概览 / 会话 / 表情 / 设置），中间是数据范围（来源 + 账号），
右侧是全局操作（检索 / 导出 / AI 分析 / 主题）。主题支持 **跟随系统 / 浅色 / 深色**。

- **概览**：消息总数、会话数、时间跨度、索引体积；近 12 个月消息量、类型分布、活跃会话。
- **会话**：左侧会话列表 + 中间消息流；图片、语音（MP3）、视频、文件、表情就地预览。
  「全部」视图会在会话和消息上标注 **微信 / 钉钉** 来源；群消息发送人优先显示备注名。
- **表情**：把聊天里出现过的表情收集起来（按内容 md5 去重），用视觉模型批量打语义标签
  （`情绪-无奈` / `用途-嘲讽` 这类），人工核对后沉淀；支持按「引用次数」筛选
  （高引用=真表情，仅 1 次=多半是误收的照片），AI 打标只处理当前筛选结果，
  悬浮图片可一键忽略。
- **检索**：`⌘K` / `Ctrl+K` 呼出，中文两个汉字即可命中，支持方向键选择与跳转。
- **AI 分析**：右侧抽屉，`上下文` 模式一次性提交所选范围，`深度检索` 模式让模型自行调用
  只读工具（列会话 / 全文检索 / 按时间取消息 / 统计），全程流式输出。

表情打标需要**支持看图的模型**（多模态）。纯文本模型可以正常做会话分析，但「AI 打标」会失败。

### 手机端补全（钉钉）

PC 端钉钉只同步了部分聊天记录，手机端钉钉里的「千问办公」往往能查到更早的历史。
导出页底部提供了「手机端补全」，有两种模式：

- **全部会话**（默认）：一次导出所有会话，按 txt 文件名或 `#session` 名字自动匹配；
  归档里没有的会话（PC 端从未同步过的）会自动新建。
- **单个会话**：只补当前选中的会话，适合只缺某一段历史的情况。

1. 选择归档账号（单会话模式再选会话），填好「我是谁」（会自动从已有消息推断）；
2. 点 **复制指令**，把生成好的一段话发给手机端钉钉的「千问办公」；
3. 全量模式让它把每个会话写成 txt、打包成 zip；在页面上选择 zip（或 JSON），点导入。

**数据量提示**：全量导出可能非常庞大。实测 35 个会话约 **86,141 条消息 / 6.1MB 纯文本**，
按 500 条/批要 **173 批**，不要试图在对话里分批粘贴。超过 2 万条或正文超过 2MB 时，
页面会先弹确认框再真正写入。

zip 里每个 txt 的格式（文件名即会话名，可不再写 `#session`）：

```text
#self	陈增
time	sender	text
2024-03-01 09:12:33	徐广亮	早上好
2024-03-01 09:12:45	陈增	早
```

也支持旧的「一个文本里多个 `#session` 段落」和 Markdown 表格。固定 JSON schema（可直接上传或放进 zip）：

```json
{
  "format": "chat-analyze",
  "version": 1,
  "platform": "dingtalk",
  "self": "陈增",
  "sessions": [
    {
      "name": "徐广亮",
      "messages": [
        { "time": "2024-03-01 09:12:33", "sender": "徐广亮", "text": "早上好" }
      ]
    }
  ]
}
```

- 字段用 **Tab** 分隔；正文里的换行 / Tab / 反斜杠分别写成 `\n` / `\t` / `\\`；
- 图片、语音、文件等非文字消息写 `[图片]`、`[语音]` 等占位符；
- zip 限额：500 个文件、单文件 16MB、解压后 64MB；加密条目、非法路径和不支持的类型会跳过并提示；
- 去重口径是「同一会话内 时间（秒）+ 发送人 + 正文 相同」，重复导入和历史重叠部分会自动跳过；
- 补充消息与会话写在归档的 `imports/` 下，**PC 端重新导出不会覆盖**（见[归档格式](docs/ARCHIVE-FORMAT.md)）。
  之后 PC 端如果也同步到了同名会话，补充消息会自动改挂到来源会话上，不会出现两条同名会话。

## 架构与格式

- [架构说明](docs/ARCHITECTURE.md)：分层、边界、关键决策与偏离
- [归档格式](docs/ARCHIVE-FORMAT.md)：跨层唯一契约与版本演进规则
- [设计规范](docs/DESIGN.md)：颜色、间距、组件与交互规范

```
internal/source   适配器（唯一接触原始数据库/进程内存的层）
internal/archive  标准归档（跨层唯一契约）
internal/index    索引与查询（不 import 任何来源包）
internal/ai       OpenAI 兼容客户端 + 上下文构建 + 工具循环
internal/server   本地 HTTP/SSE
internal/app      装配层（构造函数注入，无全局状态）
web               React 19 + TS + Tailwind + Vite
```

## 版本与技术栈

| 组件 | 版本 / 要求 | 说明 |
| --- | --- | --- |
| Go | 1.21.0（toolchain 1.21.13） | **锁定 1.21**：不能用 `http.Request.PathValue`、`flag.Flag.Changed`、`ServeMux` 的 `"GET /x/{id}"` 语法，需手工解析路径 / `fs.Visit` |
| CGO | 必需（gcc） | `mattn/go-sqlite3 v1.14.22`、`go-silk`、`go-lame` 均为 cgo，构建必须带 `-tags sqlite_fts5` |
| Node | 18+ | 仅构建前端时需要 |
| 前端 | React 19.0 / TypeScript 5.6 / Vite 5.4 / Tailwind 3.4.17 / TanStack Query 5.62 | 数据层用 TanStack Query，路由是 40 行自研 hash 路由 |
| 归档 schema | `schemaVersion = 1` | 只允许新增 `omitempty` 字段；版本不匹配直接报错，不静默降级 |
| 产物 | 单文件 `chat-analyze.exe`，约 19 MB | 前端与精简版 ffmpeg 经 `go:embed` 打进二进制；无需额外安装 ffmpeg |
| 运行平台 | Windows（目前唯一） | DPAPI 与进程内存取密钥都是 Windows 专用；模块边界已与平台解耦 |

## 构建

需要 Go 1.21+、gcc（`go-sqlite3` / `go-silk` / `go-lame` 是 cgo）、Node 18+。
**不需要自行安装 ffmpeg**：wxgf(HEVC) 转码用的精简版已经内置在 `internal/media/ffmpegbin`，
首次运行会释放到 `%LOCALAPPDATA%\chat-analyze\bin`。

```powershell
# 一键：构建前端 + 单文件 exe
.\build.ps1 -WithWeb

# 只重建后端（复用已有前端产物）
.\build.ps1 -SkipWeb
```

产物是 `dist\chat-analyze.exe`，前端通过 `go:embed` 打进二进制，单文件即可运行。

开发界面时：先 `.\dist\chat-analyze.exe serve -data .\data`，再在 `web/` 下 `npm run dev`
（vite 已配置把 `/api` 与 `/media` 代理到 `127.0.0.1:8099`）。

想先看界面但没有真实数据？生成一份演示归档（虚构人名与对话，不含任何真实聊天记录）：

```powershell
go run -tags sqlite_fts5 ./cmd/mkfixture        # 输出到 ./data-demo
.\dist\chat-analyze.exe up -data .\data-demo    # 用演示数据启动
```

演示数据不会写进 `./data`，避免和自己的真实归档混在一起。

改动后的验证基线：

```powershell
go vet -tags sqlite_fts5 ./...
go test -tags sqlite_fts5 ./internal/...
.\build.ps1 -WithWeb
.\dist\chat-analyze.exe up -data .\dist\data
```

## 开发约束（不要破坏的不变量）

1. **索引层不得 import 任何来源包**：`internal/index` 只能依赖 `internal/model` 与 `internal/archive`。这是整个重构的地基。
2. **归档是唯一跨层契约**：新增 IM = 新增 `internal/source/<name>` + 在 `registry.go` 注册，索引与前端零改动。
3. **消息类型文案单一来源**：`internal/model/kind.go` → `GET /api/meta`，前端不得硬编码中文类型名。
4. **路径安全**：归档内路径必须过 `archive.SafeRel` / `Resolve`；`/media/*` 必须校验落在归档根内。
5. **网络边界**：只监听 `127.0.0.1`，CORS 只放行 `localhost` / `127.0.0.1`，日志禁止打印密钥与正文。
6. **密钥 / API Key 一律 DPAPI 加密**（`internal/platform/secret`，entropy 独立于源项目）。
7. **不提交真实聊天数据**：`/data/`、`/data-demo/`、`/testdata/real/` 均已 gitignore，测试只用 `cmd/mkfixture` 造合成数据。
8. **不改归档 schema 语义**：只允许新增 `omitempty` 字段，版本不匹配报错。
9. **补充导入数据必须留在 `imports/`**：`messages.jsonl` 是导出器整份重写的产物，
   `Writer.Commit` 已负责保留 `imports/`，不要绕过它直接改 `messages.jsonl`。

### 踩过的坑（容易复发）

- 附件 `Path` 不能留空表示「只有 URL」，会被 `SafeRel` 判为非法路径导致**整个会话导出失败**；改为写 `remote/<md5>.url` 占位。
- 钉钉判断自己发言用 `senderId == selfUID`；`creatorType` 是「创建者类型」不是「是否本人」。
- 钉钉 `3100` 是**引用消息**，不是富文本图片，否则引用内容与图下文字全丢。
- `sum()` 直接 Scan 到 int，空表返回 NULL 会让 `/api/stickers` 500；必须 `ifnull(...,0)`。
- 表情识别看 URL 里的 `_720x720` 方形规格，不能只按 `.gif/.webp` 扩展名（熊猫头是 jpg）。
- `build.ps1 -SkipWeb` **不会**同步 `web/dist` → `internal/server/webdist`，改完前端必须用 `-WithWeb`。
- 本机截图可用 `msedge --headless=new --screenshot`（`agent-browser` 未安装，需额外 ~500MB Chromium）。

## 当前支持与已知限制

| 来源 | 支持 | 说明 |
| --- | --- | --- |
| 微信 3.x | 发现、密钥（DLL 扫描 / 内存扫描 / 缓存）、解密、文本/图片/视频/文件/语音 | 部分富媒体按占位符展示 |
| 微信 4.x | 发现、Config.Cipher 密钥、多库解密、zstd 正文、图片 V2 解密、wxgf→JPEG（内置 ffmpeg）、表情按消息 aeskey 解密入档 | 语音消息暂只保留占位符 |
| 钉钉 V2 / V3 | 目录与 UID 探测、PBKDF2 密钥推导、AES 页解密（含 WAL 校验和重建）、会话与消息 | 附件以本地缓存路径为准，未缓存的不导出 |

其他能力：

| 能力 | 状态 |
| --- | --- |
| 表情库：扫描 / AI 打标 / 人工核对 / 批量操作 | 已实现（需视觉模型） |
| 主题：跟随系统 / 浅色 / 深色 | 已实现 |
| 导出向导（Web，无需命令行） | 已实现 |
| 手机端补全（千问文本导入，钉钉） | 已实现 |
| 融合视图（同名会话按时间混排） | 已实现 |
| 中文全文检索（FTS5，两字命中） | 已实现 |
| 向量语义检索 | 未实现（首期明确排除，FTS5 已够用） |
| 报告导出（Markdown/PDF） | 未实现 |
| macOS / Linux | 未实现（DPAPI 与密钥提取是 Windows 专用） |
| 微信 4.x 语音还原 | 未实现（只有占位符） |

### 已知遗留

- 钉钉 `3100` 引用消息的引用人（sender）解析不到，只显示正文。
- 钉钉 `2950` 小程序卡片（1341 条）只有 `[卡片]` 占位 —— 明确不做。
- 约 620 张表情因 CDN 地址过期下载失败（数据源限制，重导后可刷新地址）。
- 微信 4.x 表情的本地缓存（`cache\<月>\Emoticon`、`business\emoticon`）用的是另一套密钥，
  无法离线还原；导出时改为按消息 XML 的 `encrypturl`/`externurl` + `aeskey` 现抓现解
  （AES-128-CBC，key = IV = aeskey）。因此导出会多一些流量与时间，地址过期时退回 `[表情]`。
- 表情库 753 张里混入少量方形照片 / 头像，需要调阈值或人工忽略。
- 手机端补全只导入纯文本：没有媒体文件、原始消息 ID 与引用关系；
  同一秒内发送人、正文完全相同的两条消息会被当成重复。
- 全量补全新建的会话默认按单聊展示（手机端导出不含群成员信息）。
- 修复前导出的微信 `.wxgf` 原图不会自动重写：`/media` 读取时会按需转成 JPEG 并缓存；
  重新导出该账号后会直接落成 `.jpg`，归档更干净。

## 隐私与免责

- 服务只监听 `127.0.0.1`，CORS 只放行 localhost；归档内不写本机绝对路径。
- 密钥与 API Key 使用 DPAPI 加密，绑定当前 Windows 账户；日志不打印密钥与消息正文。
- 分析时聊天内容**会**发送到你配置的第三方模型服务，请自行评估隐私与合规风险。
- 本项目仅供学习与研究使用。请务必在获得账号所有人授权的前提下使用，
  不得用于侵犯他人隐私或任何违法用途。因使用本软件造成的任何后果由使用者自行承担。
