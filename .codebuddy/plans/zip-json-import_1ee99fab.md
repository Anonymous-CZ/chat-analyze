---
name: zip-json-import
overview: 为「手机端补全」增加 zip 上传（内含每会话 txt 或固定 schema 的 JSON），并在全量模式下提示数据量、对超大导入二次确认。
todos:
  - id: importer-formats
    content: 扩展 Document 并新增 zip/json 解析器，含限额、文件名回退与坏行定位
    status: completed
  - id: import-api
    content: 扩展 /api/import 支持 zipBase64 与 jsonText，超限返回 409 确认，请求体升至 64MB
    status: completed
    dependencies:
      - importer-formats
  - id: prompt-guard
    content: 重写全量提示词为 zip/JSON 版本，并在面板加入数据量常驻警告
    status: completed
  - id: import-ui
    content: 导入面板支持 zip/json 上传、文件信息、粘贴兜底与二次确认重试
    status: completed
    dependencies:
      - import-api
  - id: tests
    content: 补齐 zip、JSON、限额、确认阈值测试并更新现有解析用例
    status: completed
    dependencies:
      - importer-formats
      - import-api
  - id: docs-verify
    content: 更新 README 与归档文档，构建前端与 exe 并端到端验证 zip 导入
    status: completed
    dependencies:
      - import-ui
      - prompt-guard
      - tests
---

## 用户需求

把「手机端补全」从“粘贴大段文本”升级为“上传文件包”，避免 6.1MB / 8.6 万条文本在对话里分批粘贴（实测需 173 批，不现实）。

## 产品概述

导出页的「手机端补全」支持直接选择一个 zip 压缩包：包内可以是“每个会话一个 txt”，也可以是“一个固定 schema 的 JSON”。后端在内存中解压、解析、按会话名匹配、去重并写入现有 `imports/`；同时在全量模式明确提示数据量可能巨大，超大导入前二次确认。

## 核心功能

- 全量模式优先走 zip：千问把每个会话导出为 `<会话名>.txt`，统一打包；单会话仍可粘贴文本或选单个 txt。
- 支持固定 JSON schema（`format/version/platform/self/sessions[].messages[]`），json 可直接上传，也可放在 zip 内。
- 后端解压后复用现有文本解析与合并逻辑，保留同名会话匹配、自动新建、重导不丢、幂等去重。
- 全量模式常驻黄色警告：示例 35 个会话 / 86,141 条 / 约 6.1MB，禁止对话分批粘贴。
- 超过 2MB 或 2 万条时，先返回“需要确认”，前端弹确认后再真正写入。
- 增加 zip 安全限额：条目数、单文件大小、解压总大小、非法路径与不支持文件的处理。

## 技术栈

沿用现有栈：Go 1.21 + 标准库 `archive/zip`、`encoding/base64`、`encoding/json`；React 19 + TypeScript + Vite 5 + Tailwind 3.4；不新增依赖。

## 实现方案

zip 只作为传输容器，不在磁盘落盘：前端读成 base64 随现有 JSON 请求提交，后端在内存解压并逐个解析。文本文件继续复用 `importer.Parse`；新增 `ParseJSON` 按我们定义的固定 schema 解析，二者都产出同一份 `Document{Sections []Section}`，交给现有 `importer.Merge`，因此 `imports/`、索引同步、会话改挂、去重语义完全不变。

关键决策：

- **为什么用 base64 而不是新开 multipart 接口**：现有 `/api/import`、前端 `api.importText`、错误处理、CORS 都已就绪；6.1MB 文本压缩后通常 1–3MB，base64 后仍远低于 64MB。请求体上限从 32MB 提到 64MB，足够覆盖更大的全量 JSON。
- **为什么定义自己的 JSON schema**：千问自带 JSON 结构未知且可能变化；固定 schema 可以在提示词里给样例，解析稳定。
- **确认闸门放在服务层**：解析完成后才知道真实条数/字节数，由 `ImportText` 在写入前判断并返回结构化错误，避免“前端按文件大小猜”；确认后重试再解析一次，86k 行解析成本在 1 秒内，可接受。
- **安全边界**：zip 条目只读内存，不落盘；拒绝 `..`、绝对路径、`__MACOSX`、隐藏文件；条目数 ≤ 500、单文件 ≤ 16MB、解压总量 ≤ 64MB，防 zip bomb。

性能与可靠性：

- 解析为线性扫描，86k 行约数百毫秒；zip inflate 6MB 文本开销很小。
- 所有写入仍保持「先解析/确认，再 append + bump `import:rev` + Sync」；确认阶段不产生任何写入。
- 单个 txt 解析失败或坏行不影响其它文件，汇总为带文件名的警告；全部文件都无消息才报错。
- 若 zip 内同时存在 JSON 与 txt，全部解析后交给 Merge，按「秒级时间 + 发送人 + 正文」去重，不会重复入库。

## 关键接口与数据结构

JSON schema（提示词与解析器共用，`version > 1` 直接拒绝）：

```
{
  "format": "chat-analyze",
  "version": 1,
  "platform": "dingtalk",
  "self": "陈增",
  "sessions": [
    {
      "name": "施睿华",
      "messages": [
        { "time": "2022-04-08 14:43:05", "sender": "陈增", "text": "[图片] 希望你..." }
      ]
    }
  ]
}
```

解析结果统一为：

```
type BadLine struct {
    File string // 单文本导入时为空
    Line int
}

type Document struct {
    Meta     Meta
    Sections []Section
    BadLines []BadLine // 替换现有 Skipped []int
    Bytes    int64     // 消息正文总字节数，用于大导入确认
    Files    []string
    Ignored  []string
}
```

请求扩展：

```
type ImportRequest struct {
    Source, Account, SessionID, SessionName, Self string
    CreateMissing bool
    ConfirmLarge  bool
    Text          string // 兼容粘贴
    ZipBase64     string // 优先
    JSONText      string // 次优先
}
```

超大确认返回 HTTP 409：

```
{ "error": "本次导入较大，请确认", "code": "confirm_large", "parsed": 86141, "bytes": 6100000 }
```

阈值常量：`parsed > 20000 || bytes > 2<<20`。

## 架构设计

```mermaid
flowchart LR
  UI[导入面板] -->|zip base64 / json / text| API[POST /api/import]
  API --> SVC[app.ImportText]
  SVC --> P[importer.ParseZip / ParseJSON / Parse]
  P --> D[Document: Sections + Bytes + BadLines]
  D -->|超阈值且未确认| C[409 confirm_large]
  C --> UI
  D --> M[importer.Merge]
  M --> A[imports/messages.jsonl + sessions.jsonl]
  M --> I[index.Sync]
```

## 目录结构

```
internal/importer/
├── parse.go              # [MODIFY] Document 增加 BadLines/Bytes/Files；保留文本解析；坏行带文件名
├── zip.go                # [NEW] ParseZip：内存解压、限额、扩展名过滤、文件名回退为会话名
├── json.go               # [NEW] ParseJSON：固定 schema，兼容对象/三元数组消息，版本校验
├── importer_test.go      # [MODIFY] 适配 BadLines；补充多文件/坏行用例
├── zip_test.go           # [NEW] 两个 txt、无 #session 用文件名、混合 json、垃圾文件、限额、路径穿越
└── json_test.go          # [NEW] 对象/数组消息、坏时间、版本拒绝、空 sessions

internal/app/
├── import.go             # [MODIFY] 请求增加 zipBase64/jsonText/confirmLarge；选择解析分支；大导入闸门；BadLines 转展示字符串
└── import_test.go        # [NEW] 阈值函数单测（2MB / 2 万条边界）

internal/server/
└── import.go             # [MODIFY] 请求体上限 64MB；errors.As 映射 409 confirm_large

web/src/
├── lib/types.ts          # [MODIFY] ImportInput 增加 zipBase64/jsonText/confirmLarge；BadLines 改 string[]
├── lib/api.ts            # [MODIFY] importText 解析 409 并抛出 ImportConfirmError
├── lib/import-prompt.ts  # [MODIFY] 全量版改为 zip 版提示词；附 JSON schema 与数据量说明
└── components/import-panel.tsx # [MODIFY] zip/json 文件选择、文件信息、常驻警告、确认后重试

README.md                 # [MODIFY] 全量 zip/JSON 用法、数据量提示、限额
docs/ARCHIVE-FORMAT.md    # [MODIFY] 说明 zip/JSON 只是传输层，落盘仍是 imports/
```

## 实施要点

- **zip 条目规则**：支持 `.txt/.md/.tsv/.csv/.json`；忽略目录、`__MACOSX`、`.` 开头文件、`README` 等；非法路径或加密条目跳过并计入警告；不支持的扩展名汇总提示，不阻断。
- **文件名回退**：某个 txt 解析出的唯一 Section 没有 `#session` 时，用去掉扩展名的文件名作为会话名；这样千问即使不写头部也能匹配。
- **坏行上报**：`BadLines` 带文件名，前端展示“某文件第 N 行”，单文本保持纯行号。
- **确认流程**：`ImportConfirmError` 携带 `parsed/bytes`；`window.confirm` 文案包含“约 N 条 / M MB，可能需要几十秒”，取消则保留已选文件与文本；确认后带 `confirmLarge: true` 重试。
- **前端上限**：zip 文件超过 40MB 直接提示“过大，请拆分或检查是否含附件”，避免 base64 后撞 64MB 请求体。
- **提示词**：全量版明确“不要分批粘贴，直接生成 zip；每个会话一个 txt，文件名=会话名；做不到就输出一个 chat-analyze.json 再压缩”；并写清 35 会话 / 8.6 万条 / 6.1MB / 173 批的现实量级。
- **兼容与回滚**：`text` 粘贴路径保留；zip/JSON 解析失败不影响已有导入；`imports/` 格式与索引指纹不变。
- **日志**：不打印聊天正文与 zip 内容，只记录文件数、条目数、解析条数、耗时等聚合值。
- **测试**：`go test -tags sqlite_fts5 ./internal/...`、`npm run typecheck`、`npm run build`，再用合成归档构造 zip 做一次真实 HTTP 导入，校验会话匹配、自动新建、去重与索引命中。