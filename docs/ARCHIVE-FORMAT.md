# 标准归档格式（Archive Format）

归档格式是**来源适配器与索引层之间唯一的契约**。适配器负责把任何聊天软件的数据翻译成它，
索引层只认它，`internal/index` 不得 import 任何 `internal/source/*` 包。

## 目录结构

```
<数据根>/
└─ <source>/                 # wechat / dingtalk
   └─ <accountKey>/          # 账号标识，文件名安全（wxid_xxx / 9位uid）
      ├─ manifest.json       # 元信息 + 版本 + 计数
      ├─ sessions.jsonl      # 每行一个 Session
      ├─ messages.jsonl      # 每行一个 Message，按 seq 升序
      ├─ imports/
      │  ├─ messages.jsonl   # 手机端补导的消息，重导时保留
      │  └─ sessions.jsonl   # PC 端从未同步过、由导入新建的会话
      └─ attachments/        # 媒体文件
         ├─ images/ab/cd.jpg # 两级 hash 分桶，避免单目录十万文件
         ├─ voices/
         ├─ videos/
         ├─ files/
         └─ avatars/
```

写入用 `archive.Writer`：全部落在 `<accountKey>.tmp-<ts>/`，`Commit()` 时原子替换目标目录，
崩溃不会破坏上一次可用归档。

## 部分更新的合并写入

按会话导出不会整份替换账号归档，而是走 `archive.NewMergeWriter`：

- 旧归档里未被选中的会话、消息原样复制到新目录，附件用硬链接（同卷几乎不占空间）；
- 选中的会话整段替换成本次导出的结果；
- `manifest` 计数是合并后的总数，`full=false`；
- 旧消息行按原样复制，因此文件内顺序**不再保证按 seq 升序**；索引按 `sentAt` 排序，
  不依赖文件顺序；
- 目标目录不存在时退化为普通写入（第一次按会话导出）。

这样既不会把其它会话当成「已删除」，也不需要把几十万条历史消息重新写一遍。

## manifest.json

```json
{
  "schemaVersion": 2,
  "source": "wechat",
  "account": "wxid_abc",
  "displayName": "我的微信",
  "appVersion": "4.0.3",
  "tool": "chat-analyze",
  "toolVersion": "0.1.0",
  "exportedAt": "2026-11-24T10:00:00Z",
  "full": false,
  "sessions": 128,
  "messages": 45210,
  "attachments": 3982,
  "extra": { "wechat:dbStorage": "1" }
}
```

| 字段 | 说明 |
| --- | --- |
| `schemaVersion` | 格式版本，见下方演进规则 |
| `source` / `account` | 与目录名一致，读取时用于补全缺失字段 |
| `appVersion` | 被解析软件的版本，用于兼容性判断 |
| `toolVersion` | 产出归档的程序版本，仅诊断用 |
| `full` | true 表示全量导出覆盖了旧数据；false 表示增量，索引需保留旧条目 |

`manifest.extra` 里已约定的键（都只是提示，不改变 schema 版本）：

| 键 | 说明 |
| --- | --- |
| `wechat:kind` | `v3` / `v4`，微信导出时的数据形态 |
| `wechat:mediaFailed` | 无法还原的附件数量（缺密钥、ffmpeg 失败等） |
| `wechat:mediaDeferred` | 因「稍后按需转码」而没有转成 JPEG 的图片数量 |
| `wechat:voiceMissing` | 找不到音频（未缓存）或 SILK 解码失败的语音条数；不影响导出继续 |
| `wechat:voiceText` | 携带了来源自带转写文本的语音条数（本地库没有转写时不出现） |
| `partial` | 早期片段快照会带 `"1"`（不并入主索引）；现在按会话导出默认合并，只有导出到别的目录才生成快照 |
| `import:rev` | 补充导入版本号，索引指纹包含它 |

片段快照的目录形如 `<dest>/partial-<时间戳>/<source>/<account>/`，结构与普通归档完全一致，
用 `up -data <该目录>` 即可打开；它不会被主数据根的 `index.Sync` 扫到。

## messages.jsonl

每行是一个 `model.Message` 的 JSON：

```json
{"id":"wxid_abc:1234567890","source":"wechat","account":"wxid_abc","sessionId":"wxid_peer",
 "seq":1234567890,"sentAt":"2026-11-20T09:12:33Z","senderId":"wxid_peer","senderName":"张三",
 "kind":"image","text":"","attachments":[{"type":"image","path":"attachments/images/3f/a1.jpg",
 "size":182733,"width":1080,"height":1440}]}
```

约定：

- `id` 在 `(source, account)` 内唯一，是增量去重的唯一依据。微信 4.x 的消息按时间分片
  存在 `message_N.db`，`local_id` 只在分片内唯一，ID 必须把分片信息带上；
- `seq` 单调递增，无原生序列时用「秒级时间戳 * 1000 + 序号」；
- `text` **必须已归一化为纯文本**：XML、appmsg、卡片、引用都要摊平，前端与 AI 不处理私有格式；
- `voiceText` 是**聊天软件自己产生的**语音转写文本，只在来源本地数据里确实有时才写（可缺省）。
  微信 4.1+ 的来源是消息 XML 的 `<voicetrans transtext="…">`，不是数据库列。
  它与 `text` 严格分离：语音消息的 `text` 恒为空，`kind` 仍是 `voice`，统计口径不变；
  但索引会把它并入全文检索，AI 上下文也会读；
- 语音附件统一为 `type: "voice"`、`mime: "audio/mpeg"`，`duration` 存秒（来源给毫秒时四舍五入）；
  找不到音频时不写附件，前端回退为 `[语音]` 占位；
- `quote.text` 同样必须是纯文本：微信的 `refermsg/content` 往往是一整段 `<msg>` XML，
  适配器必须取 `appmsg/title`、`des` 或类型占位符（见 `wxmsg.QuoteText`），不得原样落盘；
- `attachments[].path` 必须是归档内相对 POSIX 路径，禁止绝对路径与 `..`（写入和读取两侧都校验）；
- `extra` 的键必须带来源前缀（`wechat:` / `dingtalk:`），避免不同来源互相污染；
- 微信 4.x 图片在「稍后按需转码」模式下以 `.wxgf` 落档（`type` 仍是 `image`）：
  `/media` 读取时转成 JPEG 并缓存，归档本身不会被改写；要得到「干净」的归档，
  用「导出时立即转码」重新导出即可。

## imports/ 补充消息

PC 端钉钉只能同步部分历史；手机端「千问办公」能查到更早的记录，按固定格式导出成文本后，
由导入功能追加到 `imports/messages.jsonl`。它和来源数据分开存放，原因是导出是整份重写。

导入的 zip / 固定 schema JSON 只是**传输层**：zip 在内存中解压（单文件 16MB、总量 64MB、最多 500 个条目），
JSON 按 `{format,version,platform,self,sessions[].messages[]}` 解析，最终都转成同样的 Section 写入 `imports/`，
归档里不会留下 zip 或 JSON 文件。

- `Reader.IterateMessages` 先读 `messages.jsonl`、再读 `imports/messages.jsonl`，索引层无感知；
- `Reader.Sessions` 合并 `sessions.jsonl` 与 `imports/sessions.jsonl`：同名会话以来源数据为准，
  避免 PC 端后来同步到同一会话时出现两条同名会话；
- 来源里出现同名会话后，`Reader.IterateMessages` 会把补充消息的 `sessionId` 改挂到来源会话 ID，
  旧导入消息不会变成孤儿；
- `Writer.Commit` 替换目录时把 `imports/` 原样带到新目录（硬链接，几乎不占空间），
  **PC 端重新导出不会丢补充数据**；
- 导入成功后 `manifest.extra["import:rev"]` 递增。索引的增量指纹包含该字段，
  否则「导出时间没变」会被误判为无变化而跳过重建；
- 去重口径：同一会话内「发送时间（秒）+ 发送人 + 正文」相同即视为同一条。
  重复导入幂等，PC 端已导出的重叠部分也不会重复出现；
- 补充消息的 `id` 形如 `imp-<16 位 hex>`，`extra["import:origin"] = "text"`；
- `imports/messages.jsonl` 内部 `seq` 单调，全局展示顺序仍以 `sentAt` 为准。

`imports/` 只由导入功能写入，适配器不需要知道它存在；删除它可以清空所有补充消息
（下次 `Sync` 时因 `import:rev` 变化会重建索引）。

## 版本演进规则

| 变更类型 | 版本 | 兼容性 |
| --- | --- | --- |
| 新增可选字段 | `+1` | 旧程序忽略未知字段，可继续读 |
| 修改字段语义 / 删除字段 / 改目录结构 | `+10` | 旧程序必须拒绝，提示重新导出 |

`Manifest.Validate()` 实现该规则：`schemaVersion > 程序版本` 报「请升级」，
`< 程序版本 - 9` 报「请重新导出」。

当前版本 **2**：仅新增 `Message.voiceText`（可缺省）与语音附件的 `duration` 字段，
旧程序读新归档只会忽略未知字段；新程序读旧归档不受影响。

## 扩展一个新来源

1. 在 `internal/source/<name>/` 里实现 `source.Source`；
2. 产物只调用 `archive.Writer`，绝不写自己的 JSON 格式；
3. 在 `internal/source/registry.go` 注册；
4. 索引、检索、统计、AI、前端零改动。

若新来源的数据形态差异过大（例如没有会话概念），可以合成单会话，
但不得在归档里引入 `source` 特有的表结构。
