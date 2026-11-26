import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  CheckCircle2,
  ClipboardCopy,
  FileUp,
  Info,
  Link2,
  Upload,
  X,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { api, ImportConfirmError } from "../lib/api";
import { buildImportPrompt, IMPORT_FORMAT_HINT } from "../lib/import-prompt";
import { useApp } from "../lib/state";
import type { ImportInput, ImportResult, Session } from "../lib/types";
import { cn } from "../lib/utils";
import { Badge, Button, Input, Panel, Spinner } from "./ui";

type Mode = "all" | "single";

interface PickedFile {
  kind: "zip" | "json";
  name: string;
  size: number;
  base64?: string;
  jsonText?: string;
}

// 手机端补全：PC 端钉钉只同步了一部分历史，手机端「千问办公」能查到更多。
// 全量模式推荐让千问按会话生成 txt 并打包成 zip，避免几 MB 文本在对话里分上百批粘贴。
export function ImportPanel() {
  const { navigate, setSource, setAccount, setCurrent } = useApp();
  const qc = useQueryClient();

  const accounts = useQuery({ queryKey: ["accounts"], queryFn: api.accounts });
  const dingtalkAccounts = (accounts.data?.accounts ?? []).filter(
    (a) => a.source === "dingtalk" && a.sessions > 0,
  );

  const [mode, setMode] = useState<Mode>("all");
  const [account, setAccountKey] = useState("");
  const [sessionId, setSessionId] = useState("");
  const [self, setSelf] = useState("");
  const [selfTouched, setSelfTouched] = useState(false);
  const [text, setText] = useState("");
  const [pickedFile, setPickedFile] = useState<PickedFile | null>(null);
  const [result, setResult] = useState<ImportResult | null>(null);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!account && dingtalkAccounts.length > 0) setAccountKey(dingtalkAccounts[0].account);
  }, [account, dingtalkAccounts]);

  const sessionsQuery = useQuery({
    queryKey: ["sessions", "dingtalk", account],
    queryFn: () => api.sessions({ source: "dingtalk", account, limit: 1000 }),
    enabled: !!account,
  });
  const sessions = (sessionsQuery.data?.sessions ?? []).filter((s) => s.messages > 0);

  // 全量模式没有选中会话，用最近的一个会话探测「我」的昵称；
  // 单人会话里没有本人发言时推断会失败，用户手填即可。
  const probeID = mode === "single" ? sessionId : sessions[0]?.id ?? "";
  const messagesQuery = useQuery({
    queryKey: ["messages", "dingtalk", account, probeID, "self"],
    queryFn: () => api.messages({ source: "dingtalk", account, session: probeID, limit: 200 }),
    enabled: !!account && !!probeID,
  });

  // 从最近的消息里推断「我」的昵称：有 isSelf 的消息就是本人发的。
  const inferredSelf = useMemo(() => {
    const counts = new Map<string, number>();
    for (const m of messagesQuery.data?.messages ?? []) {
      if (!m.isSelf || !m.senderName) continue;
      counts.set(m.senderName, (counts.get(m.senderName) ?? 0) + 1);
    }
    let best = "";
    let max = 0;
    for (const [name, n] of counts) {
      if (n > max) {
        best = name;
        max = n;
      }
    }
    return best;
  }, [messagesQuery.data]);

  useEffect(() => {
    if (!selfTouched && inferredSelf) setSelf(inferredSelf);
  }, [inferredSelf, selfTouched]);

  const current = sessions.find((s) => s.id === sessionId);
  const sessionTitle = current ? titleOf(current) : "";

  const prompt = useMemo(
    () => buildImportPrompt({ session: sessionTitle, self, all: mode === "all" }),
    [sessionTitle, self, mode],
  );

  const copyPrompt = async () => {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(prompt);
      } else if (!fallbackCopy(prompt)) {
        throw new Error("clipboard unavailable");
      }
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    } catch {
      if (fallbackCopy(prompt)) {
        setCopied(true);
        window.setTimeout(() => setCopied(false), 1600);
      } else {
        setErr("复制失败，请手动全选下面的指令复制");
      }
    }
  };

  const pickFile = async (f: File | undefined) => {
    if (!f) return;
    setErr("");
    setResult(null);
    const lower = f.name.toLowerCase();
    try {
      if (lower.endsWith(".zip")) {
        if (f.size > 40 << 20) {
          setErr("压缩包超过 40MB，请拆分后再导入（或确认里面没有混进图片/附件）");
          return;
        }
        const base64 = await readBase64(f);
        setPickedFile({ kind: "zip", name: f.name, size: f.size, base64 });
        setText("");
        return;
      }
      if (lower.endsWith(".json")) {
        if (f.size > 32 << 20) {
          setErr("JSON 超过 32MB，请拆分后再导入");
          return;
        }
        setPickedFile({ kind: "json", name: f.name, size: f.size, jsonText: await f.text() });
        setText("");
        return;
      }
      setErr("只支持 .zip 或 .json；单个 .txt 请直接粘贴到下面的输入框");
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const canImport = mode === "all" ? !!account : !!current;
  const hasPayload = !!pickedFile || text.trim().length > 0;

  const buildPayload = (confirmLarge: boolean): ImportInput => ({
    source: "dingtalk",
    account,
    sessionId: mode === "single" ? current?.id ?? "" : "",
    sessionName: mode === "single" ? sessionTitle : "",
    self,
    createMissing: mode === "all",
    confirmLarge,
    ...(pickedFile?.kind === "zip"
      ? { zipBase64: pickedFile.base64 }
      : pickedFile?.kind === "json"
        ? { jsonText: pickedFile.jsonText }
        : { text }),
  });

  const runImport = async () => {
    if (!canImport) {
      setErr(mode === "all" ? "请先选择归档账号" : "请先选择要补全的会话");
      return;
    }
    if (!hasPayload) {
      setErr("请先选择 zip / JSON 文件，或粘贴文本");
      return;
    }
    setErr("");
    setBusy(true);
    setResult(null);
    try {
      let res: ImportResult;
      try {
        res = await api.importText(buildPayload(false));
      } catch (e) {
        // 超过 2 万条 / 2MB：后端只解析不写库，这里确认后带标记重试。
        if (!(e instanceof ImportConfirmError)) throw e;
        const ok = window.confirm(
          `本次将导入约 ${e.parsed.toLocaleString()} 条消息（正文约 ${fmtBytes(e.bytes)}），` +
            "可能需要几十秒。确定继续吗？",
        );
        if (!ok) return;
        res = await api.importText(buildPayload(true));
      }
      setResult(res);
      setText("");
      setPickedFile(null);
      void qc.invalidateQueries({ queryKey: ["accounts"] });
      void qc.invalidateQueries({ queryKey: ["sessions"] });
      void qc.invalidateQueries({ queryKey: ["overview"] });
      void qc.invalidateQueries({ queryKey: ["messages"] });
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const openSession = () => {
    setSource("dingtalk");
    setAccount(account);
    if (mode === "single" && current) {
      setCurrent(current);
    }
    navigate("chat");
  };

  return (
    <Panel className="mt-4 p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="flex items-center gap-2 text-subhead text-primary">
            手机端补全
            <Badge tone="info">钉钉</Badge>
          </h2>
          <p className="mt-1 text-small text-secondary">
            PC 端钉钉只同步了部分聊天记录。手机端钉钉里的「千问办公」能查到更早的历史，
            让它把记录导出成 zip（或 JSON / 文本），再上传到这里补进同一份归档。
          </p>
        </div>
        <div className="flex shrink-0 rounded-md border border-line-strong p-0.5">
          <ModeButton active={mode === "all"} onClick={() => setMode("all")}>
            全部会话
          </ModeButton>
          <ModeButton active={mode === "single"} onClick={() => setMode("single")}>
            单个会话
          </ModeButton>
        </div>
      </div>

      {dingtalkAccounts.length === 0 ? (
        <div className="mt-3 border-l-2 border-line-strong bg-inset px-3 py-2 text-small text-secondary">
          还没有可用的钉钉归档。请先在上方完成一次 PC 端导出，再回来补全。
        </div>
      ) : (
        <>
          <div
            className={cn(
              "mt-4 grid grid-cols-1 gap-3",
              mode === "single" ? "md:grid-cols-3" : "md:grid-cols-2",
            )}
          >
            <label className="flex flex-col gap-1.5">
              <span className="text-small text-secondary">归档账号</span>
              <select
                className={selectClass}
                value={account}
                disabled={busy}
                onChange={(e) => {
                  setAccountKey(e.target.value);
                  setSessionId("");
                  setResult(null);
                }}
              >
                {dingtalkAccounts.map((a) => (
                  <option key={a.account} value={a.account}>
                    {a.account}（{a.sessions} 个会话）
                  </option>
                ))}
              </select>
            </label>

            {mode === "single" ? (
              <label className="flex flex-col gap-1.5">
                <span className="text-small text-secondary">补全哪个会话</span>
                <select
                  className={selectClass}
                  value={sessionId}
                  disabled={busy || sessions.length === 0}
                  onChange={(e) => {
                    setSessionId(e.target.value);
                    setSelfTouched(false);
                    setResult(null);
                  }}
                >
                  <option value="">
                    {sessionsQuery.isLoading ? "读取中…" : `选择会话（${sessions.length}）`}
                  </option>
                  {sessions.map((s) => (
                    <option key={s.id} value={s.id}>
                      {titleOf(s)}
                    </option>
                  ))}
                </select>
              </label>
            ) : null}

            <label className="flex flex-col gap-1.5">
              <span className="text-small text-secondary">我是谁</span>
              <Input
                value={self}
                disabled={busy}
                placeholder={inferredSelf || "聊天里显示的我的昵称"}
                onChange={(e) => {
                  setSelf(e.target.value);
                  setSelfTouched(true);
                }}
              />
            </label>
          </div>

          {mode === "all" ? (
            <>
              <div className="mt-3 flex items-start gap-2 rounded-md border border-warning/30 bg-warning/10 p-3">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" />
                <div className="min-w-0 text-small">
                  <div className="text-warning">全量导出可能非常庞大，别用对话分批粘贴</div>
                  <div className="mt-0.5 text-secondary">
                    实测 35 个会话约 86,141 条消息、6.1MB 纯文本，按 500 条/批需要 173 批。
                    请让千问直接生成 zip（每会话一个 txt）再上传；超过 2 万条或 2MB 会先弹确认。
                  </div>
                </div>
              </div>
              <p className="mt-2 text-micro text-tertiary">
                按 txt 文件名或 #session 名称自动匹配会话；归档里没有的会自动新建，PC 端重新导出也不会丢。
              </p>
            </>
          ) : null}
          {!self.trim() ? (
            <p className="mt-1 text-micro text-tertiary">
              没填「我是谁」时会先从已有消息推断；推断不出来会拒绝导入，避免左右方向反掉。
            </p>
          ) : null}

          <div className="mt-5">
            <div className="mb-2 flex items-center justify-between gap-3">
              <h3 className="text-small font-medium text-primary">
                ① 复制这段指令，发给手机端钉钉的「千问办公」
              </h3>
              <Button variant="secondary" size="sm" onClick={copyPrompt}>
                {copied ? (
                  <>
                    <CheckCircle2 className="h-3.5 w-3.5 text-success" />
                    已复制
                  </>
                ) : (
                  <>
                    <ClipboardCopy className="h-3.5 w-3.5" />
                    复制指令
                  </>
                )}
              </Button>
            </div>
            <pre className="max-h-[260px] select-text overflow-auto whitespace-pre-wrap break-words rounded-md bg-inset p-3 font-mono text-micro leading-relaxed text-secondary">
              {prompt}
            </pre>
            <p className="mt-1.5 text-micro text-tertiary">
              {mode === "all"
                ? "指令会要求它按会话生成 txt 并打包成 zip；如果它只能回对话文本，也可以粘回来（但会非常慢）。"
                : sessionId
                  ? "指令里的会话名和昵称已经填好；它可以直接给你一个 txt，也可以粘文本。"
                  : "先选好会话，指令里的会话名和「我是谁」会自动填进去。"}
            </p>
          </div>

          <div className="mt-5">
            <div className="mb-2 flex items-center justify-between gap-3">
              <h3 className="text-small font-medium text-primary">② 上传 zip / JSON，或粘贴文本</h3>
              <div className="flex items-center gap-2">
                <input
                  ref={fileRef}
                  type="file"
                  accept=".zip,.json,application/zip,application/json"
                  className="hidden"
                  onChange={(e) => {
                    void pickFile(e.target.files?.[0]);
                    e.target.value = "";
                  }}
                />
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={busy}
                  onClick={() => fileRef.current?.click()}
                >
                  <FileUp className="h-3.5 w-3.5" />
                  选择 zip / JSON
                </Button>
              </div>
            </div>

            {pickedFile ? (
              <div className="flex items-center gap-2 rounded-md border border-line bg-inset px-3 py-2 text-small">
                <FileUp className="h-4 w-4 shrink-0 text-tertiary" />
                <span className="min-w-0 flex-1 truncate text-primary">{pickedFile.name}</span>
                <span className="shrink-0 text-micro text-tertiary tnum">
                  {fmtBytes(pickedFile.size)}
                </span>
                <button
                  type="button"
                  disabled={busy}
                  title="移除文件，改用粘贴"
                  className="shrink-0 rounded-sm p-1 text-tertiary hover:bg-elevated hover:text-primary disabled:opacity-40"
                  onClick={() => setPickedFile(null)}
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
            ) : (
              <textarea
                value={text}
                disabled={busy}
                spellCheck={false}
                placeholder={
                  mode === "all"
                    ? "也可以把千问输出的文本粘进来（会很慢）。推荐的 zip 格式：\n\n施睿华.txt\n#self\t陈增\ntime\tsender\ttext\n2026-11-20 09:12:33\t施睿华\t早上好\n\n项目群.txt\n..."
                    : "把千问输出的代码块整段粘进来，例如：\n\n#chat-analyze v1\n#session\t徐广亮\n#self\t陈增\ntime\tsender\ttext\n2026-11-20 09:12:33\t徐广亮\t早上好"
                }
                onChange={(e) => {
                  setText(e.target.value);
                  setResult(null);
                }}
                className="min-h-[150px] w-full resize-y rounded-md border border-line-strong bg-inset p-3 font-mono text-micro leading-relaxed text-primary placeholder:text-tertiary focus:border-accent focus:outline-none disabled:cursor-not-allowed disabled:opacity-50"
              />
            )}
            {pickedFile ? (
              <p className="mt-1.5 text-micro text-tertiary">
                导入时会由后端解压/解析该文件；移除后可改用粘贴。
              </p>
            ) : null}

            <div className="mt-2 flex flex-wrap items-center gap-3">
              <Button
                variant="primary"
                size="md"
                onClick={runImport}
                disabled={busy || !canImport || !hasPayload}
              >
                {busy ? <Spinner className="h-3.5 w-3.5" /> : <Upload className="h-4 w-4" />}
                {busy ? "正在导入…" : mode === "all" ? "导入全部会话" : "导入到该会话"}
              </Button>
              <span className="text-micro text-tertiary">{IMPORT_FORMAT_HINT}</span>
            </div>
            <p className="mt-1.5 flex items-start gap-1 text-micro text-tertiary">
              <Info className="mt-0.5 h-3 w-3 shrink-0" />
              补充消息写入归档的 imports/ 目录，之后 PC 端重新导出也不会覆盖；重复内容会自动跳过。
            </p>
          </div>

          {err ? (
            <div className="mt-3 border-l-2 border-danger bg-danger/10 px-3 py-2 text-small text-danger">
              {err}
            </div>
          ) : null}

          {result ? <ResultCard result={result} mode={mode} onOpen={openSession} /> : null}
        </>
      )}
    </Panel>
  );
}

function ResultCard({
  result,
  mode,
  onOpen,
}: {
  result: ImportResult;
  mode: Mode;
  onOpen: () => void;
}) {
  const multi = result.sessions.length > 1;
  return (
    <div className="mt-3 rounded-md border border-line bg-inset p-3">
      <div className="flex items-center gap-2 text-small text-primary">
        <CheckCircle2 className="h-4 w-4 text-success" />
        {result.added > 0 ? "导入完成" : "没有新增消息"}
      </div>
      <div className="mt-1 text-small text-secondary tnum">
        {result.files?.length ? `${result.files.length} 个文件 · ` : ""}
        解析 {result.parsed} 条 · 新增 {result.added} 条 · 跳过 {result.skipped} 条重复
        {result.created > 0 ? ` · 新建 ${result.created} 个会话` : ""}
      </div>

      {!multi && result.sessionTotal ? (
        <div className="mt-0.5 text-micro text-tertiary tnum">
          会话现在共 {result.sessionTotal} 条消息
          {result.firstAt && result.lastAt
            ? ` · 补充区间 ${fmtDate(result.firstAt)} ~ ${fmtDate(result.lastAt)}`
            : ""}
        </div>
      ) : null}

      {multi ? (
        <div className="mt-2 max-h-[180px] overflow-y-auto rounded-sm border border-line bg-panel">
          {result.sessions.map((s) => (
            <div
              key={s.sessionId || s.sessionName}
              className="flex items-center justify-between gap-3 border-b border-line px-2 py-1 text-micro last:border-b-0"
            >
              <span className="flex min-w-0 items-center gap-1.5">
                <span className="truncate text-primary">{s.sessionName}</span>
                {s.created ? <Badge tone="success">新建</Badge> : null}
              </span>
              <span className="shrink-0 text-tertiary tnum">
                {s.added > 0 ? `+${s.added}` : "无新增"}
                {s.skipped > 0 ? ` · 跳过 ${s.skipped}` : ""}
              </span>
            </div>
          ))}
        </div>
      ) : null}

      {result.badLineCount > 0 ? (
        <div className="mt-1 text-micro text-warning tnum">
          有 {result.badLineCount} 条消息格式不符
          {result.badLines?.length
            ? `（${result.badLines.slice(0, 5).join("、")}${result.badLineCount > 5 ? " 等" : ""}）`
            : ""}
        </div>
      ) : null}
      {result.warnings?.map((w, i) => (
        <div key={i} className="mt-1 text-micro text-warning">
          {w}
        </div>
      ))}
      <div className="mt-2">
        <Button variant="secondary" size="sm" onClick={onOpen}>
          <Link2 className="h-3.5 w-3.5" />
          {mode === "all" ? "去会话列表" : "查看这个会话"}
        </Button>
      </div>
    </div>
  );
}

function ModeButton({
  active,
  onClick,
  children,
}: {
  active: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={
        active
          ? "rounded-sm bg-accent px-2.5 py-1 text-micro font-medium text-inverse"
          : "rounded-sm px-2.5 py-1 text-micro text-secondary hover:text-primary"
      }
    >
      {children}
    </button>
  );
}

const selectClass =
  "h-8 w-full rounded-md border border-line-strong bg-inset px-2 text-body text-primary focus:border-accent focus:outline-none disabled:cursor-not-allowed disabled:opacity-50";

function titleOf(s: Session): string {
  return s.remark || s.name || s.id;
}

function fmtDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

function fmtBytes(n: number): string {
  if (!n) return "0";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

function readBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const s = String(reader.result ?? "");
      const i = s.indexOf(",");
      resolve(i >= 0 ? s.slice(i + 1) : s);
    };
    reader.onerror = () => reject(reader.error ?? new Error("读取文件失败"));
    reader.readAsDataURL(file);
  });
}

function fallbackCopy(text: string): boolean {
  try {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.left = "-9999px";
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}
