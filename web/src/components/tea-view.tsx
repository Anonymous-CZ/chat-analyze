import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, Coffee, Pause, Plus, Square, Users } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { api } from "../lib/api";
import type { Card } from "../lib/persona";
import { localModel, preferredModel } from "../lib/persona-chat";
import { analyzeStream } from "../lib/sse";
import { useApp } from "../lib/state";
import { remaining, tea, validBatch, type Member, type Options, type Reply, type Room, type RoomInfo, type Speaker } from "../lib/tea";
import { Button, Input, Panel, Select, Spinner } from "./ui";

const presets = ["那些年最想做的事", "给未来的自己一句话", "不同年纪的周末"];
const label = (card?: Card) => card ? card.name + " · " + card.scope.start + " 至 " + card.scope.end : "人物已删除";
const message = (e: unknown) => e instanceof Error ? e.message : "操作失败";

export function TeaView({ cards, back }: { cards: Card[]; back: () => void }) {
  const list = useQuery({ queryKey: ["tea"], queryFn: ({ signal }) => tea<RoomInfo[]>("list", {}, signal), retry: false, gcTime: 0 });
  const [room, show] = useState<Room>();
  const [editing, edit] = useState(false);
  const [error, fail] = useState("");
  const [loading, load] = useState(false);
  async function open(id: string) {
    load(true);
    fail("");
    try { show(await tea<Room>("get",{ id })); }
    catch(e) { fail(message(e)); }
    finally { load(false); }
  }
  function lobby() {
    edit(false);
    show(undefined);
    fail("");
    void list.refetch();
  }
  return <section aria-label="时光茶话会" className="mx-auto grid max-w-5xl grid-cols-1 gap-4 px-3 py-4 text-small sm:px-6">
    {editing ? <Members room={room} cards={cards} cancel={() => edit(false)} saved={r => { show(r); edit(false); }} /> :
      room ? <Table key={room.id} room={room} cards={cards} update={show} leave={lobby} edit={() => edit(true)} /> : <>
      <Button size="sm" variant="ghost" className="justify-self-start" onClick={back}><ArrowLeft size={15} />时光人物</Button>
      <Panel className="flex flex-wrap items-center justify-between gap-4 bg-gradient-to-r from-accent/10 to-panel p-5 sm:p-8">
        <div className="grid gap-2">
          <span className="flex items-center gap-2 text-accent-hover"><Coffee size={17} />历史的我 · AI 模拟</span>
          <h1 className="text-2xl font-semibold">时光茶话会</h1>
          <p className="text-secondary">邀请 2 至 6 个时期的自己围桌聊聊。每轮每人最多发言一次，发送前逐人核对。</p>
        </div>
        <Button variant="primary" disabled={loading || cards.length < 2} onClick={() => edit(true)}><Plus size={16} />新建茶话会</Button>
      </Panel>
      {cards.length < 2 && <p>请先在时光人物中创建至少两张不同时期的资料卡。</p>}
      {error && <p role="alert">{error}</p>}
      {list.isError ? <p role="alert">{list.error.message} <Button onClick={() => list.refetch()}>重试</Button></p> :
        !list.data ? <Spinner /> : !list.data.length ? <p className="py-12 text-center text-secondary">还没有茶话会。选个话题，邀请那时的自己。</p> :
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          {list.data.map(r => <button key={r.id} disabled={loading} onClick={() => open(r.id)}
            className="grid min-w-0 gap-3 rounded-lg border border-line bg-panel p-5 text-left hover:border-accent">
            <strong className="break-all text-subhead">{r.topic}</strong>
            <span className="break-all text-secondary">{r.members.map(m => cards.find(c => c.id === m.id)?.name ?? "已退出").join(" · ")}</span>
          </button>)}
        </div>}
    </>}
  </section>;
}

function Members({ cards, room, saved, cancel }: { cards: Card[]; room?: Room; saved: (r: Room) => void; cancel: () => void }) {
  const { navigate } = useApp();
  const models = useQuery({ queryKey: ["models"], queryFn: api.models, retry: false });
  const choices = models.data?.models ?? [];
  const [topic, setTopic] = useState(room?.topic ?? presets[0]);
  const [members, set] = useState<Member[]>(room?.members.filter(m => cards.some(c => c.id === m.id)) ?? []);
  const [busy, lock] = useState(false);
  const [error, fail] = useState("");
  async function save() {
    lock(true);
    try { saved(await tea<Room>(room ? "members" : "create",{ id: room?.id, revision: room?.revision, members, topic })); }
    catch(e) { fail(message(e)); }
    finally { lock(false); }
  }
  return <Panel className="grid min-w-0 grid-cols-1 gap-4 p-4 sm:p-6">
    <h1 className="text-title">{room ? "调整成员与模型" : "新建时光茶话会"}</h1>
    {!room && <>
      <label>圆桌主题<Input value={topic} onChange={e => setTopic(e.target.value)} maxLength={100} /></label>
      <div className="flex flex-wrap gap-2">{presets.map(t => <Button size="sm" key={t} onClick={() => setTopic(t)}>{t}</Button>)}</div>
    </>}
    <p className="text-secondary">已选 {members.length} / 6 · 按勾选顺序发言。取消勾选即可退出，先前发言会保留。</p>
    {cards.map(c => {
      const index = members.findIndex(m => m.id === c.id);
      return <div key={c.id} className="grid min-w-0 grid-cols-1 items-center gap-3 rounded-lg border border-line p-3 sm:grid-cols-2">
        <label className="flex items-center gap-2 break-all">
          <input type="checkbox" checked={index >= 0} disabled={index < 0 && members.length >= 6}
            onChange={() => set(index < 0 ? [...members,{ id:c.id,model:preferredModel(choices,c.model) }] : members.filter(m => m.id !== c.id))} />
          {index >= 0 && index + 1 + ". "}{label(c)}
        </label>
        {index >= 0 && <Select className="min-w-0" aria-label={c.name + "的模型"} value={members[index].model}
          onValueChange={nextValue => set(members.map(m => m.id === c.id ? { ...m, model:nextValue } : m))}>
          <option value="">选择模型</option>
          {choices.map(m => <option key={m.id} value={m.id}>{localModel(m) ? "本机" : "外部"} · {m.name} · {m.model}</option>)}
        </Select>}
      </div>;
    })}
    {models.isError ? <Button onClick={() => models.refetch()}>重试加载模型</Button> :
      models.data && !choices.length ? <Button onClick={() => navigate("settings")}>前往设置添加模型</Button> : null}
    {error && <p role="alert">{error}</p>}
    <div className="flex justify-end gap-2">
      <Button disabled={busy} onClick={cancel}>取消</Button>
      <Button variant="primary" disabled={busy || !topic.trim() || members.length < 2 || members.some(m => !choices.some(v => v.id === m.model))}
        onClick={save}>{room ? "保存成员" : "进入茶话会"}</Button>
    </div>
  </Panel>;
}

type Review = { plans: Speaker[]; options: Options };
function Table({ room, cards, update, leave, edit }: {
  room: Room; cards: Card[]; update: (room: Room) => void; leave: () => void; edit: () => void;
}) {
  const { id, revision } = room;
  const [question, setQuestion] = useState("");
  const [target, setTarget] = useState("");
  const [quotes, setQuotes] = useState(false);
  const [discuss, setDiscuss] = useState(true);
  const [review, setReview] = useState<Review>();
  const [busy, lock] = useState(false);
  const [error, fail] = useState("");
  const [live, setLive] = useState<{ id: string; text: string }>();
  const [pausing, setPausing] = useState(false);
  const pause = useRef(false);
  const controller = useRef<AbortController | null>(null);
  const bottom = useRef<HTMLDivElement>(null);
  const preview = useRef<HTMLDivElement>(null);
  const queue = remaining(room.rounds.at(-1));
  const active = !!queue.length;
  const find = (key: string) => cards.find(c => c.id === key);
  const locked = busy || !!review;
  useEffect(() => () => { pause.current = true; controller.current?.abort(); }, []);
  useEffect(() => { if (bottom.current) bottom.current.scrollTop = bottom.current.scrollHeight; }, [revision,live]);
  useEffect(() => { if (review) preview.current?.scrollIntoView({ block:"nearest" }); }, [review]);
  async function change(action: "start" | "stop" | "get" | "delete") {
    if (action === "delete" && !window.confirm("删除这桌茶话会的全部记录与摘录？人物资料和单聊会保留。")) return;
    lock(true);
    fail("");
    try {
      if (action === "delete") { await tea("delete",{id,revision}); leave(); return; }
      update(await tea<Room>(action,{id, revision, question, target}));
      if (action === "start") { setQuestion(""); setTarget(""); }
    } catch(e) { fail(message(e)); }
    finally { lock(false); }
  }
  async function prepare(all: boolean, retry?: Reply) {
    lock(true);
    fail("");
    try {
      const options = { discuss, quotes, retry:retry?.at ?? "" };
      const plans = await tea<Speaker[]>("prepare",{ id, revision, ...options, all });
      const expected = retry ? [retry.id] : all ? queue : queue.slice(0,1);
      if (!validBatch(plans,expected,revision) || plans.length !== expected.length) throw new Error("发言顺序已变化，请刷新。");
      setReview({plans,options});
    } catch(e) { fail(message(e)); }
    finally { lock(false); }
  }
  async function run() {
    if (!review || controller.current) return;
    const abort = new AbortController();
    controller.current = abort;
    pause.current = false;
    setPausing(false);
    lock(true);
    setReview(undefined);
    try {
      for (const plan of review.plans) {
        if (pause.current || abort.signal.aborted) break;
        setLive({id:plan.id,text:""});
        let done = false;
        let issue = "";
        await analyzeStream({ action:"send", id, revision:plan.revision, target:plan.id, ticket:plan.ticket, ...review.options },{
          signal:abort.signal,
          onEvent: ev => {
            if (ev.type === "delta") setLive(old => old && ({...old,text:old.text+(ev.text ?? "")}));
            if (ev.type === "error") issue = ev.text ?? "生成失败";
            if (ev.type === "done") done = true;
          },
        },"/api/personas/tea");
        if (!done) throw new Error(issue || "连接中断，请核对发言记录");
        const saved = await tea<Room>("get",{id},abort.signal);
        update(saved);
        setLive(undefined);
        if (saved.revision !== plan.revision + 1) throw new Error("茶话会已变化，请重新预览。");
      }
    } catch(e) {
      fail(abort.signal.aborted ? "生成已停止。请核对进度，再决定继续或结束本轮。" : message(e));
      try { update(await tea<Room>("get",{id})); } catch { fail("无法核对进度，请刷新后再试。"); }
    } finally {
      controller.current = null;
      setLive(undefined);
      setPausing(false);
      lock(false);
    }
  }

  return <>
    <div className="flex flex-wrap items-center justify-between gap-1">
      <Button size="sm" variant="ghost" disabled={busy} onClick={leave}><ArrowLeft size={15} />全部茶话会</Button>
      <div className="flex gap-1">
        <Button size="sm" disabled={locked || active} onClick={edit}><Users size={15} />管理成员</Button>
        <Button size="sm" variant="ghost" disabled={locked} onClick={() => change("delete")}>删除茶话会</Button>
      </div>
    </div>
    <Panel className="grid min-w-0 gap-3 bg-gradient-to-r from-accent/10 to-panel p-4">
      <p className="text-accent-hover">时光茶话会 · AI 模拟</p>
      <h1 className="break-all text-title">{room.topic}</h1>
      <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 xl:grid-cols-3">
        {room.members.map((m,i) => <div key={m.id} className="flex min-w-0 items-center gap-2">
          <Avatar index={i} />
          <span className="break-all">{label(find(m.id))}{live?.id === m.id && <strong className="text-accent-hover"> · 发言中</strong>}</span>
        </div>)}
      </div>
      <p className="text-secondary">每位人物仅使用自己时期的资料。群内交流属于新信息，回答为模拟推断。消息和引用摘录以明文保存在本机。</p>
    </Panel>
    <Panel className="min-w-0 p-4">
      <div ref={bottom} role="log" aria-label="圆桌记录" className="grid max-h-[45dvh] grid-cols-1 gap-5 overflow-y-auto">
        {!room.rounds.length && <p className="py-10 text-center text-secondary">还没有发言。向全桌提问，或指定一个时期的自己。</p>}
        {room.rounds.map((round,i) => <div key={round.at} className="grid min-w-0 grid-cols-1 gap-3">
          <p className="text-center text-micro text-secondary">第 {i+1} 轮 · {new Date(round.at).toLocaleString()} · {round.stopped ? "已结束" : remaining(round).length ? "进行中" : "已完成"}</p>
          <p className="max-w-[90%] justify-self-end whitespace-pre-wrap break-all rounded-xl bg-accent/10 p-3">
            现在的我 · @{round.queue.length === 1 ? find(round.queue[0])?.name ?? round.replies[0]?.name ?? "已退出" : "全桌"}　{round.question}
          </p>
          {round.replies.map(a => <div className="flex min-w-0 items-start gap-2" key={a.at}>
            <Avatar index={room.members.findIndex(m => m.id === a.id)} />
            <div className="grid min-w-0 gap-1 break-all">
              <strong>{a.name} · {a.start} 至 {a.end}</strong>
              <span className="text-micro text-secondary">{new Date(a.at).toLocaleString()} · AI 模拟 · {a.provider}</span>
              <p className="whitespace-pre-wrap rounded-xl bg-inset p-3">{a.answer}</p>
              {a.evidence?.length ? <details className="text-secondary">
                <summary className="cursor-pointer text-accent-hover">本条历史摘录 · {a.evidence.length}</summary>
                {a.evidence.map(e => <blockquote key={e.key} className="my-2 border-l-2 border-accent pl-2">{e.at} · 会话 {e.session}<p>{e.text}</p></blockquote>)}
              </details> : null}
              {room.members.some(m => m.id === a.id) && find(a.id) &&
                <Button size="sm" className="justify-self-start" variant="ghost" disabled={locked} onClick={() => prepare(false,a)}>重试本条</Button>}
            </div>
          </div>)}
        </div>)}
        {live && <div role="status" className="break-all">
          <strong className="text-accent-hover">{label(find(live.id))} · 正在发言</strong>
          <p className="whitespace-pre-wrap">{live.text || "等待模型，单次最长 90 秒…"}</p>
        </div>}
      </div>
    </Panel>

    <Panel className="grid min-w-0 grid-cols-1 gap-3 p-4">
      {error && <div role="alert" className="break-all">{error} <Button size="sm" disabled={locked} onClick={() => change("get")}>刷新记录</Button></div>}
      {live ? <div className="flex flex-wrap items-center justify-end gap-2">
        <Button disabled={pausing} onClick={() => {pause.current=true;setPausing(true);}}><Pause size={14} />{pausing ? "本条完成后暂停" : "本条后暂停"}</Button>
        <Button onClick={() => controller.current?.abort()}><Square size={14} />停止生成</Button>
      </div> : <>
        <div className="flex flex-wrap items-center gap-3">
          <label><input type="checkbox" checked={discuss} disabled={locked} onChange={e => setDiscuss(e.target.checked)} /> 带入前几轮群内交流</label>
          <label><input type="checkbox" checked={quotes} disabled={locked} onChange={e => setQuotes(e.target.checked)} /> 附上各自本人摘录（每人最多 2 条）</label>
        </div>
        <p className="text-secondary">默认只用去敏概括。可带入本轮之前最多 3 轮的提问及模拟发言，跳过附带摘录的回答。同一轮使用相同的讨论起点。</p>
        {!review && (active ? <>
          <p className="break-all">下一位 · {label(find(queue[0]))}　剩余 {queue.length} 人</p>
          <div className="flex flex-wrap gap-2">
            <Button disabled={busy} onClick={() => prepare(false)}>预览下一位</Button>
            {queue.length > 1 && <Button variant="primary" disabled={busy} onClick={() => prepare(true)}>预览本轮剩余 {queue.length} 人</Button>}
            <Button disabled={busy} variant="ghost" onClick={() => change("stop")}>结束本轮</Button>
          </div>
        </> : <>
          <textarea aria-label="圆桌提问" placeholder="此刻想和大家聊些什么？" rows={3} maxLength={600}
            className="w-full rounded-md border border-line bg-inset p-3 focus:border-accent" disabled={busy}
            value={question} onChange={e => setQuestion(e.target.value)} />
          <div className="flex flex-wrap items-center gap-2">
            <Select className="min-w-0 sm:w-72" aria-label="指定发言者" value={target} disabled={busy} onValueChange={nextValue => setTarget(nextValue)}>
              <option value="">@全桌 · 按序发言</option>
              {room.members.map(m => <option key={m.id} value={m.id}>@{label(find(m.id))}</option>)}
            </Select>
            <Button disabled={busy} onClick={() => setQuestion(room.topic)}>使用主题</Button>
            <Button variant="primary" disabled={busy || !question.trim()} onClick={() => change("start")}>提交到本桌</Button>
          </div>
          <p className="text-secondary">提交仅在本机记录问题，随后可选下一位或整轮预览。</p>
        </>)}
      </>}
      {review && <div ref={preview} className="grid min-w-0 grid-cols-1 gap-3 rounded-lg border border-accent/40 p-3">
        <h2 className="text-subhead">发送确认 · 最多 {review.plans.length} 次请求</h2>
        <p>{review.options.retry && "仅替换指定回答，使用该轮之前的交流。"}每人一次，顺序执行。外部 API 可能收费，本机服务也可能转发。请核对人名与敏感信息。</p>
        {review.plans.map(p => <div key={p.id} className="min-w-0 break-all rounded-lg bg-inset p-3">
          <strong>{label(find(p.id))}</strong>
          <p className="text-accent-hover">{p.local ? "本机地址" : "外部 API"} · {p.provider}</p>
          <p>角色概括和提问 · 群内交流 {p.context} 条 · 历史摘录 {p.evidence?.length ?? 0} 条</p>
          <pre className="mt-2 max-h-44 overflow-auto whitespace-pre-wrap break-all font-sans">{JSON.stringify(JSON.parse(p.payload),null,2)}</pre>
        </div>)}
        <div className="flex flex-wrap justify-end gap-2">
          <Button onClick={() => setReview(undefined)}>取消发送</Button>
          <Button variant="primary" onClick={run}>同意本次发送</Button>
        </div>
      </div>}
    </Panel>
  </>;
}

function Avatar({ index }: { index: number }) {
  return <span aria-hidden className="grid h-8 w-8 shrink-0 place-items-center rounded-full bg-accent/10 font-semibold text-accent-hover">
    {index < 0 ? "·" : index+1}
  </span>;
}
