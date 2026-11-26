// 手机端钉钉（千问办公）导出聊天记录的固定指令。
//
// 为什么要固定格式：PC 端钉钉只同步了部分历史，手机端能查到的更多。
// 让模型按同一套「Tab 分隔的纯文本」输出，后端 parser 才能稳定解析，
// 用户也只需要复制一段话、再粘贴回来，不用理解归档结构。
//
// 两种模式：
//   - all=false：只导当前选中的会话（文本里可以不带 #session）；
//   - all=true ：一次导出全部会话，每段用 #session 会话名 分隔。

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

要求：不要总结、不要节选、不要合并重复内容、不要翻译、不要改写任何一条消息；越全越好。只要文字，不要打包 zip，也不要生成 csv、表格或附件清单。

【输出格式】严格照下面写：先写 5 行头部，再一行一条消息；字段之间用 Tab（制表符）分隔，整体放在一个代码块里。

#chat-analyze v1
#session	${name}
#self	${who}
#range	开始日期 ~ 结束日期
time	sender	text
2024-01-01 09:12:33	对方昵称	消息正文
2024-01-01 09:12:45	${who}	我的消息

${FIELD_RULES(who)}

${BATCH_RULES}

现在开始输出第一批。`;
}

function buildAllPrompt(who: string): string {
  return `请把我钉钉里的全部会话（你能看到的全部，不只单聊）逐个导出为纯文本，从现在往前一直导到你能查到的第一天，逐条完整输出。

要求：不要总结、不要节选、不要合并重复内容、不要翻译、不要改写任何一条消息；越全越好。只要文字，不要打包 zip，也不要生成 csv、表格或附件清单。

【输出格式】开头先写全局两行，然后每个会话一段，段与段之间空一行。每段以 #session 会话名 开头，接着 time/sender/text 表头，再一行一条消息。全部放在一个代码块里。

#chat-analyze v1
#self	${who}

#session	会话名A
time	sender	text
2024-01-01 09:12:33	对方昵称	消息正文
2024-01-01 09:12:45	${who}	我的消息

#session	会话名B
time	sender	text
2024-01-02 10:00:00	对方昵称	消息正文

${FIELD_RULES(who)}

${BATCH_RULES}

【完整性】最后单独一行写 #end；再检查一遍每个会话是否都至少出现过一次，漏掉的补上。

现在开始输出第一批。`;
}

const FIELD_RULES = (who: string) => `【字段规则】
1. time：YYYY-MM-DD HH:MM:SS（24 小时制）；没有秒就写到分钟。
2. sender：发送人昵称。我发的消息必须写「${who}」，不要写「我」。
3. text：消息正文；正文里的换行写成 \\n，Tab 写成 \\t，反斜杠写成 \\\\。
4. 非文字消息：图片/语音/视频/文件/表情分别写 [图片] [语音] [视频] [文件] [表情]；引用回复写 [引用] 加被引用的内容；合并转发写 [聊天记录] 加其中的文字；系统提示的 sender 写 系统。哪怕只有图片也要保留占位，不要整条丢掉。
5. 从早到晚排序，一条不能少，不要加解释、统计、序号或多余的空行。`;

const BATCH_RULES = `【分批规则】
一次输出放不下就分批，每批最多 500 条：先写完整头部，再写这批消息，最后单独一行写 #more。
我回复「继续」后，你从上一批最后一条的下一条接着输出，重新带完整头部，不要重复已经发过的消息；全部输出完写 #end。`;

// IMPORT_FORMAT_HINT 是面板上展示的「导入器能吃什么」，避免用户手工改格式。
export const IMPORT_FORMAT_HINT =
  "一行一条消息：时间 + Tab + 发送人 + Tab + 正文；多会话用 #session 分段。也接受 Markdown 表格，代码块围栏、空行会自动忽略。";
