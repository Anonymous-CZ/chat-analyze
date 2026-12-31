import { DatePicker } from "../components/date-picker";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { History, Plus } from "lucide-react";
import { PersonaChat } from "../components/persona-chat";
import { TeaView } from "../components/tea-view";
import { useState } from "react";
import { Button, EmptyState, Input, Panel, Select, Spinner } from "../components/ui";
import { api } from "../lib/api";
import { dayKey, sourceLabel } from "../lib/format";
import { calendarRange, matchingSamples, personaRequest, type Card, type Notes, type Preview, type Scope } from "../lib/persona";

const fields: [keyof Notes, string][] = [
  ["phrases", "常用短句 · 至少两条消息中出现"],
  ["words", "常用词 · 至少出现两次"],
  ["style", "表达习惯 · 字符、语气词与标点"],
  ["interests", "兴趣线索 · 谈及的名词"],
  ["events", "事件线索 · 含时间或活动词的原句"],
];
const identity = (s: Scope) => sourceLabel(s.source) + " · " + s.account;

export function PersonasRoute() {
  const cards = useQuery({ queryKey: ["personas"], queryFn: api.personas, retry: false });
  const [editor, setEditor] = useState<Card | "new" | null>(null);
  const [chat, setChat] = useState<Card>();
  const [tea, setTea] = useState(false);
  const [remove, setRemove] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const client = useQueryClient();
  function finish(next: Card[]) {
    client.setQueryData(["personas"], next);
    setEditor(null);
    setRemove("");
    setError("");
    window.scrollTo(0, 0);
  }
  async function erase(card: Card) {
    setBusy(true);
    try { finish(await personaRequest<Card[]>("delete", { id: card.id, version: card.version })); }
    catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  if (tea) return <TeaView cards={cards.data ?? []} back={() => setTea(false)} />;
  if (chat) return <PersonaChat card={chat} back={() => { setChat(undefined); void cards.refetch(); }} />;
  return <section aria-label="时光人物" className="mx-auto grid max-w-6xl grid-cols-1 gap-5 px-3 py-5 sm:px-6">
    <Panel className="flex flex-wrap items-center justify-between gap-4 bg-gradient-to-br from-accent/10 via-panel to-info/10 p-5 sm:p-8">
      <div className="min-w-0">
        <div className="mb-2 flex items-center gap-2 text-small text-accent-hover"><History size={17} />历史的我 · AI 模拟</div>
        <h1 className="text-2xl font-semibold">{editor ? editor === "new" ? "新建时光人物" : "管理资料卡" : "时光人物"}</h1>
        <p className="mt-2 text-small text-secondary">资料卡仅在本机生成。对话发送前可核对模型和内容。</p>
      </div>
      {!editor && <div className="flex flex-wrap gap-2">
        <Button disabled={!cards.data || busy} onClick={() => { setRemove(""); setTea(true); }}>时光茶话会</Button>
        <Button variant="primary" disabled={!cards.data || busy} onClick={() => { setRemove(""); setEditor("new"); }}>
          <Plus size={16} />新建人物</Button>
      </div>}
    </Panel>
    {editor ? <Editor original={editor === "new" ? undefined : editor} finish={finish} cancel={() => setEditor(null)} />
    : cards.isError ? <EmptyState title="资料卡加载失败" desc={cards.error.message} action={<Button onClick={() => cards.refetch()}>重试</Button>} />
    : !cards.data ? <Spinner /> : !cards.data.length ?
      <div className="py-16"><EmptyState title="还没有时光人物" desc="选择一年、一个月或自定义日期，先预览，再保存。" /></div> :
      <div className="ml-2 grid min-w-0 grid-cols-1 gap-5 border-l border-line pl-4 sm:pl-7">
        {[...cards.data].sort((a,b) => b.scope.end.localeCompare(a.scope.end)).map(card =>
          <div key={card.id} className="relative min-w-0">
            <span className="absolute -left-[21px] top-6 h-2 w-2 rounded-full bg-accent sm:-left-[33px]" />
            <Panel className="grid gap-3 break-words p-4 sm:p-6">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="min-w-0">
                  <p className="text-small text-accent-hover">{card.scope.start} 至 {card.scope.end} · AI 模拟</p>
                  <h2 className="mt-1 break-all text-title">{card.name}</h2>
                </div>
                <div className="flex flex-wrap gap-2">
                  <Button variant="primary" disabled={busy} onClick={() => { setRemove(""); setChat(card); window.scrollTo(0,0); }}>一对一对话</Button>
                  <Button disabled={busy} onClick={() => { setRemove(""); setEditor(card); window.scrollTo(0,0); }}>编辑与重建</Button>
                  <Button disabled={busy} variant="ghost" onClick={() => setRemove(card.id)}>删除</Button>
                </div>
              </div>
              <Coverage card={card} />
              <p className="whitespace-pre-wrap break-all">{card.notes.phrases || card.notes.words || card.notes.style || "未填写表达资料"}</p>
              {remove === card.id && <div className="flex flex-wrap items-center gap-2 text-small">
                删除这张资料卡和对应单聊记录，原始归档及茶话会历史会保留。
                <Button disabled={busy} onClick={() => erase(card)}>确认删除</Button>
                <Button disabled={busy} variant="ghost" onClick={() => setRemove("")}>取消</Button>
                {error && <span role="alert">{error}</span>}
              </div>}
            </Panel>
          </div>)}
      </div>}
  </section>;
}

function Coverage({ card: { stats: s, scope } }: { card: Pick<Card, "scope" | "stats"> }) {
  return <div className="grid gap-1 break-all text-small text-secondary">
    <p>{identity(scope)} · 资料截止 {scope.end} 当日结束 · {scope.timezone}</p>
    <p>{s.count} 条样本 · {s.days} 个活跃日 {s.first && " · " + s.first + " 至 " + s.last} · 已排除 {scope.excluded.length} 条</p>
    {s.limited && <p>已截取最近 300 条候选文本，早期记录可能未覆盖。</p>}
    <p>{s.count < 5 ? "样本不足，至少需要 5 条可分析文本。" : s.count < 30 || s.days < 3 ? "样本较少或集中，可能无法代表整个时期。" : "统计仅反映已导入的样本，期间可能有缺失。"}</p>
  </div>;
}

function Editor({ original, finish, cancel }: { original?: Card; finish: (cards: Card[]) => void; cancel: () => void }) {
  const accounts = useQuery({ queryKey: ["accounts"], queryFn: api.accounts });
  const models = useQuery({ queryKey: ["models"], queryFn: api.models, retry: false });
  const today = dayKey(new Date().toISOString());
  const [mode, setMode] = useState("按年");
  const [scope, setScope] = useState<Scope>(() => original?.scope ?? {
    source: "", account: "", timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    excluded: [], ...calendarRange(today.slice(0, 4), today),
  });
  const [name, setName] = useState(original?.name ?? "");
  const [model, setModel] = useState(original?.model ?? "");
  const [notes, setNotes] = useState(original?.notes);
  const [preview, setPreview] = useState<Preview>();
  const [regenerated, setRegenerated] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [filter, setFilter] = useState("");
  const [limit, setLimit] = useState(10);
  const [dirty, setDirty] = useState(false);
  const stats = regenerated ? preview?.stats : original?.stats;
  const valid = scope.account && scope.start && scope.end && scope.start <= scope.end && scope.end <= today;
  const matches = matchingSamples(preview?.samples ?? [], filter);
  function change(update: Partial<Scope>) {
    setScope({ ...scope, ...update, excluded: [] });
    setPreview(undefined);
    setRegenerated(false);
    setNotes(undefined);
    setName("");
    setError("");
    setDirty(false);
  }
  async function load(next: Scope, evidenceOnly = false) {
    if (!evidenceOnly && (dirty || original) && !window.confirm("重新统计将替换编辑区的资料字段，保存前不会改动已存卡片。继续吗？")) return;
    setBusy(true);
    setError("");
    try {
      const p = await personaRequest<Preview>("preview", { scope: next });
      if (evidenceOnly && original?.stats.fingerprint !== p.stats.fingerprint) {
        setError("归档样本已发生变化，无法复现原证据。请重建后核对。");
        return;
      }
      setScope(next);
      setPreview(p);
      setLimit(10);
      setFilter("");
      if (!evidenceOnly) {
        setRegenerated(true);
        setNotes(p.notes);
        setDirty(false);
        if (!name) setName(next.start + " 至 " + next.end + " 的我");
      }
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  async function save() {
    if (!stats || !notes) return;
    setBusy(true);
    setError("");
    try {
      finish(await personaRequest<Card[]>(regenerated ? "save" : "edit", {
        id: original?.id ?? "", version: original?.version ?? 0, scope, name, model, notes, stats,
      }));
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  return <fieldset disabled={busy} className="grid min-w-0 grid-cols-1 gap-4 text-small">
    <Panel className="grid min-w-0 gap-4 p-4 sm:p-6">
      <h2 className="text-subhead">01　身份与时期</h2>
      {original ? <p className="break-all">{identity(scope)} · {scope.start} 至 {scope.end} · {scope.timezone}　更换账号或时期请新建人物。</p> :
        <div className="grid min-w-0 grid-cols-1 items-end gap-3 md:grid-cols-2 lg:grid-cols-4">
          <label className="grid min-w-0 gap-1">归档账号
            <Select aria-label="资料来源账号" value={scope.account ? JSON.stringify([scope.source,scope.account]) : ""}
              onValueChange={nextValue => {
                const [source, account] = JSON.parse(nextValue);
                const a = accounts.data?.accounts.find(v => v.source === source && v.account === account);
                const date = a && dayKey(a.lastAt);
                change({ source, account, ...date && mode !== "自定义" && calendarRange(date.slice(0, mode === "按年" ? 4 : 7), today) });
              }}>
              <option disabled value="">请选择一个账号</option>
              {accounts.data?.accounts.map(a => <option key={JSON.stringify([a.source,a.account])} value={JSON.stringify([a.source,a.account])}>
                {sourceLabel(a.source)} · {a.account}</option>)}
            </Select>
          </label>
          <label className="grid gap-1">时期
            <Select aria-label="时期" value={mode} onValueChange={nextValue => {
              const m = nextValue;
              setMode(m);
              change(m === "自定义" ? {} : calendarRange((scope.start || today).slice(0, m === "按年" ? 4 : 7), today));
            }}>{["按年","按月","自定义"].map(m => <option key={m}>{m}</option>)}</Select>
          </label>
          {mode === "自定义" ?
            <div className="grid min-w-0 gap-1 md:col-span-2">起始日期至资料截止日
              <DatePicker label="资料日期范围" className="w-full" required start={scope.start} end={scope.end} max={today}
                onApply={(start, end) => change({ start, end })} />
            </div> : mode === "按月" ?
            <div className="grid min-w-0 gap-1">选择月份
              <DatePicker label="选择月份" monthOnly required className="w-full" max={today} start={scope.start} end={scope.end}
                onApply={start => change(calendarRange(start.slice(0, 7), today))} />
            </div> :
            <label className="grid gap-1">选择年份<Select aria-label="选择年份" value={scope.start.slice(0,4)} onValueChange={nextValue => change(calendarRange(nextValue,today))}>
              {Array.from({length: Number(today.slice(0,4))-1970},(_,i) => <option key={i}>{Number(today.slice(0,4))-i}</option>)}
            </Select></label>}
        </div>}
      {!original && (accounts.isError ? <p role="alert">账号加载失败 <Button onClick={() => accounts.refetch()}>重试</Button></p>
        : accounts.data && !accounts.data.accounts.length ? <p>还没有归档账号，请先导入聊天记录。</p>
        : <p className="text-secondary">{scope.start} 至 {scope.end} 当日结束 · {scope.timezone}</p>)}
      <p className="leading-relaxed text-secondary">仅取本人标记与发送 ID 相符的纯文本，排除带引用字段的消息。最多取最近 300 条，每条至多 500 字符。手动粘贴或转述的内容无法自动识别，请核对来源。</p>
      <div className="flex flex-wrap gap-2">
        <Button disabled={!valid} variant="primary" onClick={() => load(scope)}>{original ? "重建预览" : "生成预览"}</Button>
        {original && !regenerated && <Button onClick={() => load(scope,true)}>核对来源</Button>}
        <Button variant="ghost" onClick={cancel}>返回时间轴</Button>
      </div>
    </Panel>
    {stats && <Panel className="grid min-w-0 gap-3 p-4 sm:p-6">
      <h2 className="text-subhead">02　样本与证据</h2>
      <Coverage card={{ scope, stats }} />
      {preview && <>
        <div className="flex flex-wrap items-center gap-2">
          <Input className="sm:w-72" placeholder="搜索原句、词语或会话 ID" aria-label="搜索样本" value={filter} onChange={e => {setFilter(e.target.value);setLimit(10);}} />
          <span>{matches.length} 条</span>
          <Button disabled={!filter.trim() || !matches.length} onClick={() => load({ ...scope, excluded: [...scope.excluded,...matches.map(m => m.key)] })}>排除全部匹配</Button>
          {!!scope.excluded.length && <Button onClick={() => load({ ...scope, excluded: [] })}>恢复全部排除项</Button>}
        </div>
        <div className="max-h-72 overflow-auto rounded-md border border-line">
          {matches.slice(0,limit).map(s => <div key={s.key} className="flex items-start justify-between gap-3 border-b border-line p-3">
            <div className="min-w-0 break-all"><p className="text-micro text-secondary">{s.at} · 会话 {s.session}</p>
              <p className="mt-1 whitespace-pre-wrap">{s.text}</p></div>
            <Button size="sm" className="shrink-0" onClick={() => load({ ...scope, excluded: [...scope.excluded,s.key] })}>排除</Button>
          </div>)}
          {matches.length > limit && <Button variant="ghost" onClick={() => setLimit(limit+20)}>查看更多</Button>}
        </div>
      </>}
    </Panel>}

    {stats && stats.count >= 5 && notes && <Panel className="grid min-w-0 grid-cols-1 gap-4 p-4 sm:grid-cols-2 sm:p-6">
      <h2 className="text-subhead sm:col-span-2">03　可编辑资料 · AI 模拟</h2>
      <label className="grid gap-1">人物名称<Input maxLength={64} value={name} onChange={e => setName(e.target.value)} /></label>
      <label className="grid min-w-0 gap-1">预选模型
        <Select aria-label="角色模型" value={model} onValueChange={nextValue => setModel(nextValue)}>
          <option value="">暂不选择</option>
          {model && !models.data?.models.some(m => m.id === model) && <option value={model}>原配置不可用</option>}
          {models.data?.models.map(m => <option value={m.id} key={m.id}>{m.name} · {m.model}</option>)}
        </Select>
      </label>
      <p className="text-secondary sm:col-span-2">{models.isError ? "无法读取模型配置，可稍后再选。" : !models.data?.models.length ? "可到设置添加模型。" : ""}
        仅保存选择。用词来自本地规则分词，谈及的事物和计划需自行核实，无法据此判断喜好或确认事件已发生。</p>
      {fields.map(([k,label]) => <label key={k} className={"grid gap-1 " + (k === "events" ? "sm:col-span-2" : "")}>{label}
        <textarea value={notes[k]} rows={k === "events" ? 5 : 3} placeholder="暂无足够线索，可手动补充" maxLength={3000}
          className="w-full rounded-md border border-line bg-inset p-3 text-primary focus:border-accent"
          onChange={e => { setNotes({ ...notes, [k]: e.target.value }); setDirty(true); }} />
      </label>)}
      <p className="text-secondary sm:col-span-2">请核对并移除敏感内容。资料字段（含保留的原句）以明文保存在当前数据目录的 .personas.json。完整样本列表不会另存。</p>
    </Panel>}
    <div className="sticky bottom-0 flex flex-wrap items-center justify-end gap-2 border-t border-line bg-base py-3">
      {error && <span role="alert" className="mr-auto break-all text-primary">{error}</span>}
      {busy && <Spinner />}
      <Button variant="ghost" onClick={cancel}>取消</Button>
      <Button variant="primary" disabled={!stats || stats.count < 5 || !name.trim()} onClick={save}>保存资料卡</Button>
    </div>
  </fieldset>;
}
