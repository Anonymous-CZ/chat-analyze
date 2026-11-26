// 手机端钉钉（千问办公）导出聊天记录的固定指令。
//
// 两种模式：
//   - all=false：只导当前选中的会话，直接贴文本（或保存成 txt 上传）；
//   - all=true ：全量导出，按会话拆成多个 txt 打成 zip（推荐），
//                或者输出一个固定 schema 的 chat-analyze.json。
//
// 全量模式必须强调「生成文件」而不是「分批粘贴」：
// 实测 35 个会话约 8.6 万条、6.1MB 纯文本，按 500 条/批要 173 批，对话里贴不现实。

export interface ImportPromptInput {
  session: string;
  self: string;
  all?: boolean;
}

export function buildImportPrompt({ session, self, all = false }: ImportPromptInput): string {
  const who = self.trim() || "我的昵称";
  const name = session.trim() || "这个会话";
  if (all) return buildAllPrompt(who);
  return buildSinglePrompt(name, who);
}

function buildSinglePrompt(name: string, who: string): string {
  return `请把我和「${name}」在钉钉里的聊天记录，用你的聊天记录检索/导出能力，从现在往前一直导到你能查到的第一天，逐条完整输出为纯文本。

要求：不要总结、不要节选、不要合并重复内容、不要翻译、不要改写任何一条消息；越全越好。如果能把结果保存成 txt 文件发我更好；做不到就贴在代码块里。

【输出格式】严格照下面写：先写 5 行头部，再一行一条消息；字段之间用 Tab（制表符）分隔。

#chat-analyze v1
#session	${name}
#self	${who}
#range	开始日期 ~ 结束日期
time	sender	text
2024-01-01 09:12:33	对方昵称	消息正文
2024-01-01 09:12:45	${who}	我的消息

${FIELD_RULES(who)}

${BATCH_RULES}

现在开始。`;
}

function buildAllPrompt(who: string): string {
  return `请把我钉钉里的全部会话（你能看到的全部，不只单聊）导出为聊天记录文件，从现在往前一直导到你能查到的第一天，逐条完整，不要总结、节选、翻译或改写。

【打包方式】不要分批贴在对话里，直接生成文件：
1. 每个会话单独一个 txt 文件，文件名用会话名，例如「施睿华.txt」「项目排期群.txt」；
2. 所有 txt 打成一个 zip 压缩包（例如 dingtalk-chat.zip）发给我；
3. 压缩包里不要放 csv、图片、附件清单。
如果你无法生成 zip，就生成一个 chat-analyze.json（结构见下）再压缩。
注意数据量：这类全量导出常有几万条消息、几 MB 纯文本（我这边实测 35 个会话约 8.6 万条、6.1MB），请直接生成文件，不要分批粘贴。

【txt 格式】每个 txt 里按下面的格式写，字段之间用 Tab（制表符）分隔：
#self	${who}
time	sender	text
2024-01-01 09:12:33	对方昵称	消息正文
2024-01-01 09:12:45	${who}	我的消息
文件名就是会话名，所以 txt 里不必再写 #session；写了也可以。

${FIELD_RULES(who)}

【JSON 结构】如果走 JSON，严格按下面的结构（version 必须是 1）：
{
  "format": "chat-analyze",
  "version": 1,
  "platform": "dingtalk",
  "self": "${who}",
  "sessions": [
    {
      "name": "会话名",
      "messages": [
        { "time": "2022-04-08 14:43:05", "sender": "陈增", "text": "消息正文" }
      ]
    }
  ]
}

【完整性】最后检查一遍：每个会话都至少有一个文件或一段；漏掉的补上。`;
}

const FIELD_RULES = (who: string) => `【字段规则】
1. time：YYYY-MM-DD HH:MM:SS（24 小时制）；没有秒就写到分钟。
2. sender：发送人昵称。我发的消息必须写「${who}」，不要写「我」。
3. text：消息正文；txt 里的换行写成 \\n，Tab 写成 \\t，反斜杠写成 \\\\（JSON 里按正常 JSON 转义）。
4. 非文字消息：图片/语音/视频/文件/表情分别写 [图片] [语音] [视频] [文件] [表情]；引用回复写 [引用] 加被引用的内容；合并转发写 [聊天记录] 加其中的文字；系统提示的 sender 写 系统。哪怕只有图片也要保留占位，不要整条丢掉。
5. 从早到晚排序，一条不能少，不要加解释、统计、序号或多余的空行。`;

const BATCH_RULES = `【分批规则】
一次输出放不下就分批，每批最多 500 条：先写完整头部，再写这批消息，最后单独一行写 #more。
我回复「继续」后，你从上一批最后一条的下一条接着输出，重新带完整头部，不要重复已经发过的消息；全部输出完写 #end。`;

// IMPORT_FORMAT_HINT 是面板上展示的「导入器能吃什么」，避免用户手工改格式。
export const IMPORT_FORMAT_HINT =
  "支持 zip（内含每会话一个 txt，或 chat-analyze.json）与直接粘贴文本；txt 一行一条消息，时间 + Tab + 发送人 + Tab + 正文。";
