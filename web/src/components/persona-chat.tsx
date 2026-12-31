import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, ShieldCheck, Square, Trash2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { api } from "../lib/api";
import type { Card } from "../lib/persona";
import { chatRequest, localModel, preferredModel, type ChatRequest, type Plan, type Turn } from "../lib/persona-chat";
import { analyzeStream } from "../lib/sse";
import { useApp } from "../lib/state";
import { Button, Panel, Select, Spinner } from "./ui";

export function PersonaChat({ card, back }: { card: Card; back: () => void }) {
  const { navigate } = useApp();
  const { id, version } = card;
  const models = useQuery({ queryKey: ["models"], queryFn: api.models, retry: false });
  const history = useQuery({
    queryKey: ["personas", id, version, "history"],
    queryFn: ({ signal }) => chatRequest<Turn[]>("history", { id, version }, signal),
    retry: false, gcTime: 0, refetchOnWindowFocus: false,
  });
  const choices = models.data?.models ?? [];
  const [chosen, choose] = useState<string>();
  const model = chosen ?? preferredModel(choices, card.model);
  const [draft, setDraft] = useState("");
  const [quotes, setQuotes] = useState(false);
  const [pending, setPending] = useState<{ plan: Plan; request: ChatRequest }>();
  const [failed, setFailed] = useState<ChatRequest>();
  const [error, setError] = useState("");
  const [live, setLive] = useState<{ question: string; answer: string }>();
  const [busy, setBusy] = useState(false);
  const controller = useRef<AbortController | null>(null);
  const thread = useRef<HTMLDivElement>(null);
  const review = useRef<HTMLDivElement>(null);
  const last = history.data?.at(-1);
  useEffect(() => () => controller.current?.abort(), []);
  useEffect(() => {
    if (thread.current) thread.current.scrollTop = thread.current.scrollHeight;
  }, [history.data, live]);
  useEffect(() => {
    if (pending) review.current?.scrollIntoView({ block: "nearest" });
  }, [pending]);

  function reset() {
    setPending(undefined);
    setFailed(undefined);
    setError("");
  }

  async function prepare(question: string, retry = false) {
    const request = { id, version, model, question: question.trim(), quotes, retry };
    reset();
    setBusy(true);
    try {
      const plan = await chatRequest<Plan>("prepare", request);
      setPending({ plan, request });
    } catch (e) { setError((e as Error).message); setFailed(request); }
    finally { setBusy(false); }
  }
  async function send() {
    if (!pending || controller.current) return;
    const { request, plan } = pending;
    const stream = new AbortController();
    controller.current = stream;
    reset();
    setLive({ question: request.question, answer: "" });
    setBusy(true);
    let done = false;
    let problem = "";
    try {
      await analyzeStream({ ...request, action: "send", ticket: plan.ticket }, {
        signal: stream.signal,
        onEvent: event => {
          if (event.type === "delta") setLive(prev => prev && ({ ...prev, answer: prev.answer + (event.text ?? "") }));
          if (event.type === "error") problem = event.text || "生成失败";
          if (event.type === "done") done = true;
        },
      }, "/api/personas/chat");
      if (!done) throw new Error(problem || "连接中断，请检查本地对话记录");
      if (!request.retry) setDraft("");
      await history.refetch();
    } catch (e) {
      setFailed(request);
      setError(stream.signal.aborted ? "已停止生成，本次未完成的回答不会保存。" : (e as Error).message);
    } finally {
      controller.current = null;
      setLive(undefined);
      setBusy(false);
    }
  }
  async function clear() {
    if (!window.confirm("删除此人物的全部单聊记录和留存摘录？资料卡和原始归档将保留。")) return;
    setBusy(true);
    reset();
    try {
      await chatRequest("clear", { id, version });
      await history.refetch();
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  const ready = !!model && !!history.data && choices.some(m => m.id === model);
  return <section aria-label="时光单聊" className="mx-auto grid max-w-4xl grid-cols-1 gap-3 px-3 py-4 text-small sm:px-6">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <Button size="sm" variant="ghost" disabled={busy} onClick={back}><ArrowLeft size={15} />时光人物</Button>
      <Button size="sm" variant="ghost" disabled={busy || !last} onClick={clear}><Trash2 size={15} />删除对话</Button>
    </div>
    <Panel className="grid min-w-0 gap-2 bg-gradient-to-r from-accent/10 to-panel p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h1 className="min-w-0 break-all text-title">{card.name} <span className="text-small text-accent-hover">AI 模拟</span></h1>
        <span className="text-secondary">{card.scope.start} 至 {card.scope.end} · {card.scope.timezone}</span>
      </div>
      <p className="text-secondary">回答是模拟推断，历史摘录单独列出。你分享的后来经历仅作本次对话信息。已完成的问答和使用的摘录以明文保存在本机。</p>
    </Panel>
    <Panel className="min-w-0 p-3 sm:p-5">
      <div ref={thread} role="log" aria-label="对话记录" className="grid max-h-[46dvh] min-h-44 grid-cols-1 content-start gap-5 overflow-y-auto pr-1">
        {history.isError ? <p role="alert">{history.error.message} <Button onClick={() => history.refetch()}>重试加载</Button></p> :
          !history.data ? <Spinner /> : !last && !live ? <div className="my-12 text-center text-secondary">
            <p className="mb-2 text-subhead text-primary">想问那时的自己什么？</p>
            <p>先预览即将发送的内容，确认后才会请求模型。</p>
          </div> : null}
        {history.data?.map(t => <div className="grid min-w-0 gap-2" key={t.at}>
          <p className="justify-self-end text-micro text-secondary">现在的我 · {new Date(t.at).toLocaleString()}</p>
          <p className="max-w-[90%] justify-self-end whitespace-pre-wrap break-all rounded-xl bg-accent/10 px-4 py-3">{t.question}</p>
          <p className="break-all text-micro text-secondary">AI 模拟 · {t.provider} {t.version !== version && " · 旧版资料"}</p>
          <p className="max-w-[95%] justify-self-start whitespace-pre-wrap break-all rounded-xl bg-inset px-4 py-3">{t.answer}</p>
          {!!t.evidence?.length && <details className="break-all text-secondary">
            <summary className="cursor-pointer text-accent-hover">本轮提供的历史摘录 · {t.evidence.length} 条</summary>
            {t.evidence.map(e => <blockquote className="mt-2 border-l-2 border-accent pl-3" key={e.key}>
              {e.at} · 会话 {e.session}<p className="whitespace-pre-wrap text-primary">{e.text}</p>
            </blockquote>)}
          </details>}
        </div>)}
        {live && <div className="grid gap-2 break-all">
          <p className="justify-self-end">{live.question}</p>
          <p className="text-accent-hover">AI 模拟 · {live.answer ? "正在回答" : "等待模型，最长 90 秒"}</p>
          <p className="whitespace-pre-wrap">{live.answer}</p>
        </div>}
      </div>
    </Panel>

    <Panel className="grid min-w-0 grid-cols-1 gap-3 p-4">
      <div className="flex flex-wrap items-center gap-3">
        <Select aria-label="对话模型" className="min-w-0 max-w-full sm:w-72" disabled={busy} value={model}
          onValueChange={nextValue => { choose(nextValue); reset(); }}>
          <option value="">选择模型</option>
          {choices.map(m => <option value={m.id} key={m.id}>{localModel(m) ? "本机" : "外部"} · {m.name} · {m.model}</option>)}
        </Select>
        <label className="flex items-center gap-2">
          <input type="checkbox" disabled={busy} checked={quotes} onChange={e => {setQuotes(e.target.checked); reset();}} />
          附上相关本人摘录（最多 2 条）
        </label>
      </div>
      {models.isError ? <p role="alert">无法读取模型 <Button onClick={() => models.refetch()}>重试</Button></p> :
        models.data && !choices.length ? <p>尚未配置模型。<Button onClick={() => navigate("settings")}>前往设置</Button></p> :
        !model && card.model && <p>请重新选择可用模型。</p>}
      <p className="text-secondary">默认仅发送资料概括。最多附带同版本、同模型和同摘录设置下的最近 3 轮对话。常见号码、邮箱和链接会尝试遮盖，请自行核对人名和敏感信息。</p>
      <textarea className="min-h-20 w-full rounded-md border border-line bg-inset p-3 focus:border-accent" aria-label="给过去的自己留言"
        placeholder="给过去的自己留言…" value={draft} maxLength={800} disabled={busy}
        onChange={e => {setDraft(e.target.value); reset();}} />
      {error && <div role="alert" className="flex flex-wrap items-center gap-2 break-all">{error}
        {failed && <Button disabled={busy || !ready} onClick={() => prepare(failed.question,failed.retry)}>重试并预览</Button>}</div>}
      {live ? <Button className="justify-self-end" onClick={() => controller.current?.abort()}><Square size={14} />停止生成</Button> :
        !pending && <div className="flex flex-wrap justify-end gap-2">
          {last && <Button variant="ghost" disabled={!ready || busy} onClick={() => prepare(last.question,true)}>重新生成上一轮</Button>}
          <Button variant="primary" disabled={!ready || !draft.trim() || busy} onClick={() => prepare(draft)}>预览发送内容</Button>
        </div>}
      {pending && <div ref={review} className="grid min-w-0 grid-cols-1 gap-3 rounded-lg border border-accent/40 bg-inset p-3">
        <h2 className="flex items-center gap-2 font-semibold"><ShieldCheck size={16} />本次发送确认 · {pending.plan.local ? "本机地址" : "外部 API"}</h2>
        <p className="break-all font-semibold">{pending.plan.provider}</p>
        <p>{pending.plan.local ? "请确认本机服务可信，服务本身可能转发请求。" : "内容将发送给外部提供商，可能产生费用，请确认其数据处理方式。"}
          仅本次有效。{pending.request.retry && "成功后替换最后一轮回答。"}</p>
        <p>角色时期与表达概括 · {pending.plan.context} 轮上下文 · {pending.plan.evidence?.length ?? 0} 条本人摘录 · 本次问题
          {pending.request.quotes && !pending.plan.evidence?.length && "（未找到匹配的本人原句）"}</p>
        <pre className="max-h-56 overflow-auto whitespace-pre-wrap break-all rounded bg-panel p-3 font-sans text-small">{JSON.stringify(JSON.parse(pending.plan.payload),null,2)}</pre>
        <div className="flex flex-wrap justify-end gap-2">
          <Button onClick={reset}>取消发送</Button>
          <Button variant="primary" onClick={send}>同意本次发送</Button>
        </div>
      </div>}
    </Panel>
  </section>;
}
