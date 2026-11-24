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
      └─ attachments/        # 媒体文件
         ├─ images/ab/cd.jpg # 两级 hash 分桶，避免单目录十万文件
         ├─ voices/
         ├─ videos/
         ├─ files/
         └─ avatars/
```

写入用 `archive.Writer`：全部落在 `<accountKey>.tmp-<ts>/`，`Commit()` 时原子替换目标目录，
崩溃不会破坏上一次可用归档。

## manifest.json

```json
{
  "schemaVersion": 1,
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

## messages.jsonl

每行是一个 `model.Message` 的 JSON：

```json
{"id":"wxid_abc:1234567890","source":"wechat","account":"wxid_abc","sessionId":"wxid_peer",
 "seq":1234567890,"sentAt":"2026-11-20T09:12:33Z","senderId":"wxid_peer","senderName":"张三",
 "kind":"image","text":"","attachments":[{"type":"image","path":"attachments/images/3f/a1.jpg",
 "size":182733,"width":1080,"height":1440}]}
```

约定：

- `id` 在 `(source, account)` 内唯一，是增量去重的唯一依据；
- `seq` 单调递增，无原生序列时用「秒级时间戳 * 1000 + 序号」；
- `text` **必须已归一化为纯文本**：XML、appmsg、卡片、引用都要摊平，前端与 AI 不处理私有格式；
- `attachments[].path` 必须是归档内相对 POSIX 路径，禁止绝对路径与 `..`（写入和读取两侧都校验）；
- `extra` 的键必须带来源前缀（`wechat:` / `dingtalk:`），避免不同来源互相污染。

## 版本演进规则

| 变更类型 | 版本 | 兼容性 |
| --- | --- | --- |
| 新增可选字段 | `+1` | 旧程序忽略未知字段，可继续读 |
| 修改字段语义 / 删除字段 / 改目录结构 | `+10` | 旧程序必须拒绝，提示重新导出 |

`Manifest.Validate()` 实现该规则：`schemaVersion > 程序版本` 报「请升级」，
`< 程序版本 - 9` 报「请重新导出」。

## 扩展一个新来源

1. 在 `internal/source/<name>/` 里实现 `source.Source`；
2. 产物只调用 `archive.Writer`，绝不写自己的 JSON 格式；
3. 在 `internal/source/registry.go` 注册；
4. 索引、检索、统计、AI、前端零改动。

若新来源的数据形态差异过大（例如没有会话概念），可以合成单会话，
但不得在归档里引入 `source` 特有的表结构。
