# testdata

**这里只能放合成数据。严禁提交真实聊天记录。**

## 为什么

聊天记录属于高度隐私数据。源项目 `wechatDataBackup-main` 的测试里硬编码了作者本机的真实路径
（`E:\dev-tool\...\build\bin\User\wxid_x1c4rbu5vup22_95d8`），任何人 clone 后都跑不起来，
同时泄露了本机结构信息。本仓库不重复这个错误。

## 现有数据从哪来

`cmd/mkfixture` 会生成一份**合成归档**（虚构人名、虚构对话、程序绘制的 PNG）：

```powershell
go run -tags sqlite_fts5 ./cmd/mkfixture -out ./data
```

生成的目录结构符合 `docs/ARCHIVE-FORMAT.md`，可以直接被 `serve` 索引，
用于界面验收与回归测试。

## 需要更多样本时

| 场景 | 做法 |
| --- | --- |
| 消息解析 | 手写 XML/appmsg 片段，放 `testdata/fixtures/xml/` |
| 图片解码 | 用纯色 PNG 做单字节 XOR 后再存为 `.dat`，放 `testdata/fixtures/dat/` |
| SQLCipher | 用 SQLite + 已知 key 自行生成，不要复制真实库 |
| 钉钉 | 合成 JSON 正文即可，不需要真实 `dingtalk.db` |

真实数据请放 `testdata/real/`（已在 `.gitignore` 中忽略），只在本机调试用。
