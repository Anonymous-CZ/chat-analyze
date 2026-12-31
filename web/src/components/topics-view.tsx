import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import { formatDateTime, sourceLabel } from "../lib/format";
import { useApp } from "../lib/state";
import { memberKey, type Identity } from "../lib/type-stats";
import { filterTerms, type Topics, type TopicHit } from "../lib/topics";
import { Button, EmptyState, Input, Panel, Select, Spinner } from "./ui";

type Props = {
  data: Topics;
  scope: Record<string, string | number | undefined>;
  read: (word: string, member: Identity | undefined, signal: AbortSignal) => Promise<TopicHit[]>;
};
const number = new Intl.NumberFormat("zh-CN");
const colors = ["text-accent-hover", "text-success", "text-info", "text-primary", "text-warning"];
const pageSize = 12;

export function TopicsView({ data, scope, read }: Props) {
  const [key, select] = useState("");
  const [shared, setShared] = useState(false);
  const [keyword, setKeyword] = useState("");
  const [pos, setPos] = useState("");
  const [hideStop, setHideStop] = useState(true);
  const [excluded, setExcluded] = useState("");
  const [word, setWord] = useState("");
  const [page, setPage] = useState(0);
  const members = useMemo(() => data.members.map((m, i) => ({ ...m, i })).sort((a, b) =>
    Number(b.self) - Number(a.self) || b.messages - a.messages || a.name.localeCompare(b.name)), [data]);
  const member = members.find((m) => memberKey(m) === key);
  const index = member?.i ?? -1;
  const tags = useMemo(() => [...new Set(data.terms.map((t) => t.pos))], [data]);
  const filtered = useMemo(() => filterTerms(data.terms, index, pos, keyword, hideStop, excluded, false),
    [data, index, pos, keyword, hideStop, excluded]);
  const common = useMemo(() => filtered.filter((t) => t.people >= 2), [filtered]);
  const terms = shared ? common : filtered;
  const pages = Math.ceil(terms.length / pageSize);
  const current = Math.max(0, Math.min(page, pages - 1));
  const unassigned = data.messages - members.reduce((sum, m) => sum + m.messages, 0);
  const reset = () => {
    select(""); setPos(""); setKeyword(""); setExcluded(""); setHideStop(true); setShared(false); setPage(0);
  };
  if (!data.messages) return (
    <div className="py-16">
      <EmptyState title="当前范围没有可分析的文本" desc="请调整日期或切换会话。图片、语音和系统消息不参与词频统计。" />
    </div>
  );
  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      <Panel className="min-w-0 p-4 sm:p-6">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-subhead">话题词频</h3>
            <p className="mt-1 text-small text-secondary">来自 {number.format(member?.messages ?? data.messages)} 条文本 · 词频只描述实际用词，不代表语义主题。</p>
          </div>
          <Button size="sm" variant="ghost" onClick={reset}>重置筛选</Button>
        </div>
        <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,210px),1fr))] gap-3 text-small"
          onChange={() => setPage(0)}>
          <label className="grid min-w-0 gap-1.5">成员
            <Select aria-label="话题成员" className="min-w-0" value={member ? key : ""} onValueChange={nextValue => select(nextValue)}>
              <option value="">全部成员</option>
              {members.map((m) => (
                <option key={memberKey(m)} value={memberKey(m)}>
                  {m.name || m.sender}{!m.self && m.name ? " (" + m.sender + ")" : ""} · {sourceLabel(m.source)} / {m.account}
                </option>
              ))}
            </Select>
          </label>
          <label className="grid min-w-0 gap-1.5">词性提示
            <Select aria-label="词性筛选" value={pos} onValueChange={nextValue => setPos(nextValue)}>
              <option value="">全部词性</option>
              {tags.map((tag) => <option key={tag}>{tag}</option>)}
            </Select>
          </label>
          <label className="grid min-w-0 gap-1.5">关键词
            <Input type="search" placeholder="筛选包含关键词的词项" value={keyword} onChange={(e) => setKeyword(e.target.value)} />
          </label>
          <label className="grid min-w-0 gap-1.5">自定义停用词
            <Input placeholder="空格或逗号分隔" value={excluded} onChange={(e) => setExcluded(e.target.value)} />
          </label>
        </div>
        <div className="mt-4 flex flex-wrap items-start gap-x-6 gap-y-2 text-small">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={hideStop} onChange={(e) => { setHideStop(e.target.checked); setPage(0); }} />
            过滤内置停用词
          </label>
          <details className="min-w-0 flex-1 basis-52 leading-relaxed text-secondary">
            <summary className="cursor-pointer text-accent-hover">分词与统计口径</summary>
            <p className="mt-2">仅分析本地文本消息，排除媒体占位符和纯数字。中文用内置小词表优先匹配长词，未知连续汉字提取相邻双字片段，单字单独保留。片段可能不是完整词。外文字母转小写。</p>
            <p>词性仅为内置词表提示，不做语境消歧。自定义停用词按完整词项排除。词频按出现次数统计，同条重复也计次。</p>
            <p>同一词项由至少两位可识别成员使用才算共同词。成员按平台、账号和发送者区分。{unassigned} 条文本无法确认成员，仅计入全部词频，不增加使用人数。</p>
          </details>
        </div>
      </Panel>
      <div className="flex flex-wrap items-center gap-2">
        {[false, true].map((flag) => (
          <Button key={String(flag)} size="sm" aria-pressed={flag === shared}
            variant={flag === shared ? "primary" : "secondary"} onClick={() => { setShared(flag); setPage(0); }}>
            {flag ? "共同词汇" : "全部词项"} · {number.format(flag ? common.length : filtered.length)}
          </Button>
        ))}
        <span className="text-small text-secondary">{member ? "次数仅计所选成员，人数按当前范围统计" : "共同词汇至少有两位成员使用"}</span>
      </div>
      {!terms.length ? (
        <div className="py-10"><EmptyState title={shared ? "当前筛选下没有共同词汇" : "没有匹配的词项"}
          desc="可更换成员、调整关键词或停用词。" action={<Button onClick={reset}>重置全部条件</Button>} /></div>
      ) : (
        <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,440px),1fr))] items-start gap-4">
          <Panel className="min-w-0 bg-gradient-to-br from-info/5 via-panel to-accent/5 p-4 sm:p-6">
            <h3 className="text-subhead">词云</h3>
            <p className="mt-1 text-small text-secondary">显示频次最高的 {Math.min(60, terms.length)} 项，点选查看相关消息。</p>
            <Cloud terms={terms} choose={setWord} />
          </Panel>
          <Panel className="min-w-0 p-4 sm:p-6">
            <h3 className="mb-3 text-subhead">词频明细</h3>
            <table className="w-full table-fixed text-right text-small tnum">
              <thead className="text-secondary"><tr>
                <th className="w-[40%] py-2 text-left">词项</th><th>词性</th><th>次数</th><th>人数</th>
              </tr></thead>
              <tbody>{terms.slice(current * pageSize, (current + 1) * pageSize).map((t) => (
                <tr key={t.word} className="border-t border-line">
                  <td className="text-left">
                    <button type="button" className="w-full truncate py-2 text-left font-medium text-accent-hover hover:underline"
                      title={t.word} onClick={() => setWord(t.word)}>{t.word}</button>
                  </td>
                  <td className="text-secondary">{t.pos}</td><td>{number.format(t.count)}</td><td>{t.people || "—"}</td>
                </tr>
              ))}</tbody>
            </table>
            {pages > 1 && <div className="mt-3 flex items-center justify-between gap-2 text-small">
              <Button size="sm" disabled={!current} onClick={() => setPage(current - 1)}>上一页</Button>
              {current + 1} / {pages}
              <Button size="sm" disabled={current + 1 >= pages} onClick={() => setPage(current + 1)}>下一页</Button>
            </div>}
          </Panel>
        </div>
      )}
      {word && <Messages word={word} member={member} scope={scope} read={read} close={() => setWord("")} />}
    </div>
  );
}

function Cloud({ terms, choose }: { terms: ReturnType<typeof filterTerms>; choose: (word: string) => void }) {
  const cloud = terms.slice(0, 60);
  // 高频词居中，两侧按权重交错展开。使用真实按钮以便键盘选择和窄屏换行。
  const ordered = [...cloud.filter((_, i) => i % 2).reverse(), ...cloud.filter((_, i) => !(i % 2))];
  const min = Math.sqrt(cloud[cloud.length - 1].count);
  const spread = Math.sqrt(cloud[0].count) - min;
  return (
    <div className="flex min-h-64 flex-wrap content-center items-center justify-center gap-x-3 gap-y-1 py-6">
      {ordered.map((t, i) => {
        const weight = spread ? (Math.sqrt(t.count) - min) / spread : cloud.length < 10 ? 0.6 : 0.2;
        const label = t.word + " · " + number.format(t.count) + " 次";
        return <button key={t.word} type="button" title={label} aria-label={label}
          onClick={() => choose(t.word)}
          className={"max-w-full break-all rounded px-1 leading-snug hover:bg-accent/10 " + colors[i % colors.length]}
          style={{ fontSize: 15 + 25 * weight, fontWeight: weight > 0.5 ? 700 : 500 }}>
          {t.word}
        </button>;
      })}
    </div>
  );
}

function Messages({ word, member, scope, read, close }: Pick<Props, "scope" | "read"> & {
  word: string; member?: Identity; close: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const { setAnchor, setTab, setCurrent, openAnalysis } = useApp();
  const query = useQuery({
    queryKey: ["insights", "topicHits", scope, word, member && memberKey(member)],
    queryFn: ({ signal }) => read(word, member, signal),
    gcTime: 0, retry: false,
  });
  useEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);
  const jump = (hit: TopicHit) => {
    const { id, source, account, sessionId, sentAt } = hit;
    if (scope.scope === "all") {
      setCurrent({ id: sessionId, source, account, name: hit.session, type: "", messages: 0, lastAt: sentAt });
      openAnalysis(null);
    }
    setAnchor({ id, source, account, sessionId, local: scope.scope === "session", fromTopic: true });
    setTab("messages");
    close();
  };
  return (
    <dialog ref={dialog} onCancel={close} aria-label="相关消息"
      className="m-auto max-h-[80vh] w-[min(42rem,94vw)] rounded-lg border border-line bg-panel text-primary shadow-overlay backdrop:bg-black/40">
      <div className="sticky top-0 flex items-center justify-between gap-2 border-b border-line bg-panel p-4">
        <div className="min-w-0">
          <h3 className="truncate text-subhead">“{word}” 的相关消息</h3>
          <p className="mt-1 text-small text-secondary">按时间倒序，最多展示最近 50 条，重复命中只显示一次。</p>
        </div>
        <Button size="sm" onClick={close}>关闭</Button>
      </div>
      {query.isError ? <div role="alert" className="p-5">{query.error.message} <Button onClick={() => query.refetch()}>重试</Button></div>
        : !query.data ? <div className="flex justify-center gap-2 p-6"><Spinner /> 正在查找原文…</div>
        : !query.data.length ? <p className="p-6">未找到对应原文，请刷新统计后重试。</p>
        : <ol className="divide-y divide-line">{query.data.map((hit) => (
          <li key={JSON.stringify([hit.source, hit.account, hit.id])} className="p-4">
            <div className="break-words text-small text-secondary">
              {sourceLabel(hit.source)} · {hit.session} · {hit.sender} · {formatDateTime(hit.sentAt)}
            </div>
            <p className="my-2 whitespace-pre-wrap break-words text-body">{hit.text}</p>
            <Button size="sm" variant="secondary" onClick={() => jump(hit)}>查看上下文</Button>
          </li>
        ))}</ol>}
    </dialog>
  );
}
