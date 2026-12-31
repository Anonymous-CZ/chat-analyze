import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, Sparkles } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { api } from "../lib/api";
import { formatDateTime, sourceLabel } from "../lib/format";
import { preferredModel, localModel } from "../lib/persona-chat";
import { assistBody } from "../lib/search-assist";
import { analyzeStream } from "../lib/sse";
import { useApp } from "../lib/state";
import { memberKey, type Identity } from "../lib/type-stats";
import type { Hit, Message, Session } from "../lib/types";
import { Button, Select, Spinner } from "./ui";

type Result = { hits: Hit[]; total: number; terms?: string[]; reason: string };

export function SearchAssist({ session, visible, back, members, jump, snippet }: {
  session: Session; visible: boolean; back: () => void; members: Identity[];
  jump: (hit: Hit) => void; snippet: (message: Message, terms: string) => ReactNode;
}) {
  const { navigate } = useApp();
  const models = useQuery({ queryKey: ["models"], queryFn: api.models, retry: false });
  const choices = models.data?.models ?? [];
  const [choice, choose] = useState<string>();
  const selected = choice ?? preferredModel(choices.filter(v => v.supportsTools !== "no"), "");
  const model = choices.find(m => m.id === selected && m.supportsTools !== "no");
  const [sender, setSender] = useState("");
  const member = members.find(m => memberKey(m) === sender);
  const [question, setQuestion] = useState("");
  const [steps, setSteps] = useState<string[]>([]);
  const [status, setStatus] = useState("");
  const [error, setError] = useState("");
  const [result, setResult] = useState<Result>();
  const [busy, setBusy] = useState(false);
  const controller = useRef<AbortController | null>(null);

  function stop() {
    controller.current?.abort();
    controller.current = null;
    setBusy(false);
    setStatus("已停止，不再发起下一轮");
  }
  useEffect(() => {
    if (!visible && controller.current) stop();
  }, [visible]);
  useEffect(() => () => controller.current?.abort(), []);

  function reset() {
    setResult(undefined);
    setError("");
    setStatus("");
    setSteps([]);
  }

  async function search() {
    if (!visible || !model || controller.current || !question.trim() || (sender && !member)) return;
    const request = new AbortController();
    controller.current = request;
    reset();
    setBusy(true);
    setStatus("正在连接模型…");
    let finished = false;
    try {
      await analyzeStream(assistBody(session, model, question, member), {
        signal: request.signal,
        onEvent: ev => {
          if (request.signal.aborted) return;
          if (ev.type === "start") setStatus(ev.text ?? "");
          if (ev.type === "tool") setSteps(prev => [...prev, ev.text ?? ""]);
          if (ev.type === "error") throw new Error(ev.text || "搜索失败");
          if (ev.type === "done") {
            finished = true;
            setStatus("");
            setResult(ev.data);
          }
        },
      }, "/api/search/assist");
      if (!finished) throw new Error("搜索连接中断");
    } catch (e) {
      if (!request.signal.aborted) {
        setStatus("");
        setError(e instanceof Error ? e.message : "搜索失败");
      }
    } finally {
      if (controller.current === request) {
        controller.current = null;
        setBusy(false);
      }
    }
  }

  return (
    <section className="h-full overflow-y-auto bg-base text-small text-primary" aria-label="AI 辅助搜索">
      <header className="sticky top-0 z-10 flex flex-wrap items-center justify-between gap-2 border-b border-line bg-panel px-4 py-3">
        <h3 className="flex items-center gap-2 font-medium"><Sparkles className="text-accent" size={16}/>AI 辅助搜索</h3>
        <Button size="sm" variant="ghost" onClick={back}><ArrowLeft size={14}/>普通搜索</Button>
      </header>
      <div className="mx-auto max-w-4xl space-y-3 p-4">
        <p className="break-all text-secondary">只查当前{session.source === "mix" ? "融合" : ""}会话 · {session.remark || session.name || session.id}。单独设置条件，不沿用普通搜索筛选。</p>
        <textarea aria-label="自然语言搜索条件" rows={2} maxLength={500} disabled={busy} value={question}
          onChange={e => { reset(); setQuestion(e.target.value); }}
          placeholder="例如，找上个月我发的关于项目排期或进度的文件"
          className="w-full resize-y rounded-lg border border-line bg-panel p-3 focus:border-accent" />
        <div className="flex flex-wrap gap-2">
          <Select aria-label="搜索模型" className="min-w-0 max-w-full flex-1 basis-52" value={model?.id ?? ""} disabled={busy}
            onValueChange={nextValue => { reset(); choose(nextValue); }}>
            <option value="">选择支持工具调用的模型</option>
            {choices.map(m => <option value={m.id} key={m.id} disabled={m.supportsTools === "no"}>
              {localModel(m) ? "本机" : "外部"} · {m.name} · {m.model}{m.supportsTools === "no" && "（不支持工具）"}
            </option>)}
          </Select>
          {!!members.length && <Select aria-label="限定搜索成员" className="min-w-0 max-w-full flex-1 basis-52" value={sender}
            disabled={busy} onValueChange={nextValue => { reset(); setSender(nextValue); }}>
            <option value="">成员不限 · 可在问题中指定</option>
            {members.map(m => <option key={memberKey(m)} value={memberKey(m)}>
              {m.name || m.sender} · {m.source}/{m.account} · {m.sender || "我"}
            </option>)}
          </Select>}
        </div>
        {models.isError ? <Button onClick={() => models.refetch()}>读取模型失败，重试</Button>
          : models.isLoading ? <Spinner /> : !choices.some(m => m.supportsTools !== "no") ?
            <p>尚未配置可用的工具模型，普通搜索可继续使用。<Button size="sm" onClick={() => navigate("settings")}>前往设置</Button></p> : null}
        {model && <div className="space-y-1 rounded-md border border-line bg-panel p-3 text-micro leading-relaxed text-secondary">
          <p className="break-all text-primary">{localModel(model) ? "本机" : "外部服务"} · {model.baseUrl} · {model.model}</p>
          <p>确认后将发送上面的问题全文、今天的日期和每轮命中数量区间。请勿在问题里粘贴敏感内容。不会发送聊天原文、附件或成员列表。</p>
          <p>本次最多 3 轮模型请求、3 次本地检索，共 60 秒。模型服务可能计费。</p>
        </div>}
        <div className="flex flex-wrap items-center gap-3">
          {busy ? <Button size="sm" variant="secondary" onClick={stop}>停止搜索</Button> :
            <Button size="sm" disabled={!model || !question.trim() || (!!sender && !member)} onClick={search}>
              {error ? "确认重试" : "确认并搜索"}
            </Button>}
          <span role="status" className="break-all text-secondary">{status}</span>
        </div>
        {steps.length > 0 && <ol className="space-y-1 break-all border-l-2 border-accent pl-3 text-secondary">
          {steps.map((step, i) => <li key={i}>{step}</li>)}
        </ol>}
        {error && <p role="alert" className="text-danger">{error}</p>}
        {result && <div className="space-y-2">
          <h4 className="font-medium">{result.total ? `本地命中 ${result.total} 条 · 显示 ${result.hits.length} 条` : "本地未找到符合条件的消息"}</h4>
          <p className="break-all text-micro text-secondary">最后一轮 · {result.reason} · {result.terms?.length ? "按相关度" : "最新在前"} · 点击查看原文</p>
          {result.hits.map(hit => {
            const m = hit.message;
            return <button key={JSON.stringify([m.source, m.account, m.sessionId, m.id])} type="button" onClick={() => jump(hit)}
              className="block w-full space-y-1 rounded-lg border border-line bg-panel p-3 text-left hover:border-accent">
              <span className="block break-all text-micro text-secondary">{formatDateTime(m.sentAt)} · {sourceLabel(m.source)} / {m.account} · {m.isSelf ? "我" : m.senderName || m.senderId}</span>
              <span className="block break-all">{snippet(m, result.terms?.join(" ") ?? "")}</span>
            </button>;
          })}
        </div>}
      </div>
    </section>
  );
}
