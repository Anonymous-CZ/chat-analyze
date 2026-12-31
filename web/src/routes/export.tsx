import type { useExportTask } from "../lib/use-export-task";
import { canTune, exportLabel, resumable, speedStatus } from "../lib/export-task";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, CheckCircle2, Download, RefreshCw, ShieldAlert, Square, Pause, Play } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "../lib/api";
import { phaseLabel } from "../lib/export-log";
import { useApp } from "../lib/state";
import { cn } from "../lib/utils";
import type { ExportAccount } from "../lib/types";
import { Badge, Button, EmptyState, Panel, Spinner } from "../components/ui";
import { ImportPanel } from "../components/import-panel";
import { SessionPicker } from "../components/session-picker";
import {
  ExportSettings,
  Segmented,
  type ExportOptionsState,
  type ExportScope,
} from "../components/export-settings";

// ExportRoute 是面向「不想碰命令行」的用户的导出向导：
// 探测账号 → 勾选 → 点一下 → 看进度 → 自动建索引。
export function ExportRoute({ task }: { task: ReturnType<typeof useExportTask> }) {
  const { navigate } = useApp();


  const env = useQuery({ queryKey: ["export-env"], queryFn: api.exportEnv });
  const list = useQuery({ queryKey: ["export-accounts"], queryFn: api.exportAccounts });

  const [picked, setPicked] = useState<string[]>([]);
  const [scope, setScope] = useState<ExportScope>("account");
  const [pickedSessions, setPickedSessions] = useState<string[]>([]);
  const [opts, setOpts] = useState<ExportOptionsState>({
    dest: "",
    full: false,
    withMedia: true,
    // 默认开启：表情图的 CDN 地址带签名，晚几天再抓就只剩 401。
    withStickers: true,
    deferImages: false,
    speed: "safe",
  });
  const patchOpts = (patch: Partial<ExportOptionsState>) => setOpts((v) => ({ ...v, ...patch }));
  const snap = task.data?.snapshot;
  const logs = task.data?.logs ?? [];
  const [notice, setNotice] = useState("");
  const restored = useRef("");
  const [err, setErr] = useState("");
  const [elevating, setElevating] = useState(false);
  const [copied, setCopied] = useState(false);

  const logRef = useRef<HTMLDivElement>(null);

  const accounts = list.data?.accounts ?? [];
  const running = snap?.running ?? false;
  const waiting = resumable(snap);
  const occupied = running || waiting;
  const locked = !snap || occupied || snap.status === "blocked" || task.pending || task.offline;
  // 导出到当前数据根 = 合并进主归档；改到别的目录才是独立快照。
  const mergeMode = scope === "sessions" && samePathLike(opts.dest, env.data?.dataRoot ?? "");

  // 账号只有一两个时，光用 done/total 会让进度条长时间停在同一格。
  // accountProgress 由后端按阶段加权给出（解密 / 会话 / 收尾），
  // 不能再用 step/steps：parse 事件在会话开始时发，单会话会直接 100%。
  const ratio = useMemo(() => {
    if (!snap || snap.total <= 0) return 0;
    const inAccount = snap.accountProgress ?? 0;
    return Math.min(snap.running || resumable(snap) ? 0.99 : 1, (snap.done + inAccount) / snap.total);
  }, [snap]);
  const stageText = running && snap?.phase !== "done" ? phaseLabel(snap?.phase) : "";

  // 首次拿到账号后默认勾选所有可用账号，让「点一下就好」成立。
  useEffect(() => {
    if (accounts.length === 0) return;
    setPicked((prev) =>
      prev.length > 0 ? prev : accounts.filter((a) => a.available).map((a) => `${a.source}:${a.id}`),
    );
  }, [accounts]);

  useEffect(() => {
    if (opts.dest || !env.data?.dataRoot) return;
    setOpts((v) => ({ ...v, dest: env.data?.dataRoot ?? "" }));
  }, [env.data, opts.dest]);

  // 仅还原进行中的请求。历史完成记录不应覆盖下一次导出的默认值。
  useEffect(() => {
    const req = snap?.request;
    if (!req || !occupied || restored.current === snap.jobId) return;
    restored.current = snap.jobId;
    setScope(req.sessions?.length ? "sessions" : "account");
    setPicked(req.accounts);
    setPickedSessions(req.sessions ?? []);
    setOpts({
      dest: req.dest || snap.dest,
      full: req.full,
      withMedia: req.withMedia ?? true,
      withStickers: req.downloadStickers,
      speed: req.speed ?? "safe",
      deferImages: !!req.deferImages,
    });
  }, [snap, occupied]);

  useEffect(() => {
    if (snap?.selectedSpeed && restored.current === snap.jobId) {
      const speed = snap.selectedSpeed;
      setOpts(v => v.speed === speed ? v : { ...v, speed });
    }
  }, [snap?.jobId, snap?.selectedSpeed]);

  useEffect(() => {
    logRef.current?.scrollTo({ top: logRef.current.scrollHeight });
  }, [logs]);

  // 切到「按会话」时收敛成单账号，并把已选账号保留第一个，
  // 避免界面上还勾着两个账号、点开始才报错。
  const changeScope = (v: ExportScope) => {
    setScope(v);
    if (v === "sessions") {
      setPicked((prev) => prev.slice(0, 1));
      setPickedSessions([]);
    }
  };

  const control = (action: "pause" | "resume" | "cancel") => {
    if (action === "cancel" && !window.confirm("取消会删除未提交的导出断点，已完成账号和原归档会保留。确定取消？")) return;
    setErr("");
    void task.submit(action).catch(e => setErr(e instanceof Error ? e.message : String(e)));
  };

  const start = async () => {
    setErr("");
    if (scope === "sessions") {
      if (picked.length !== 1) {
        setErr("按会话导出一次只能选择一个账号");
        return;
      }
      if (pickedSessions.length === 0) {
        setErr("请至少勾选一个会话");
        return;
      }
    }
    if (locked) return;
    try {
      await task.submit({
        accounts: picked,
        dest: opts.dest,
        full: opts.full,
        withMedia: opts.withMedia,
        downloadStickers: opts.withStickers,
        sessions: scope === "sessions" ? pickedSessions : undefined,
        speed: opts.speed,
        deferImages: opts.deferImages,
      });
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  // 快照路径很长，让用户复制而不是手抄；非 https/localhost 下 clipboard 可能被拒，忽略即可。
  const copySnapshotPath = async () => {
    if (!snap?.dest) return;
    try {
      await navigator.clipboard.writeText(snap.dest);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch (e) {
      console.error("复制快照路径失败", e);
    }
  };

  const elevate = async () => {
    setElevating(true);
    setErr("");
    try {
      await api.exportElevate();
      setNotice("已在新的管理员窗口中重启，请回到那个窗口继续操作。");
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
    setElevating(false);
  };

  return (
    <div className="mx-auto max-w-[900px] px-6 py-6">
      <h1 className="text-display text-primary">导出聊天记录</h1>
      <p className="mt-1 text-small text-secondary">
        勾选账号（或按会话挑选）后点开始。导出到当前数据根时，完成后会自动更新索引；
        只有把保存位置改到别的目录，才会写成独立片段快照。
      </p>

      {env.data && !env.data.admin ? (
        <div className="mt-4 flex items-start gap-3 rounded-md border border-warning/30 bg-warning/10 p-3">
          <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0 text-warning" />
          <div className="min-w-0 flex-1 text-small">
            <div className="text-warning">当前不是管理员权限</div>
            <div className="mt-0.5 text-secondary">
              微信 4.x 的密钥需要读取微信进程内存，普通权限可能失败。钉钉导出不受影响。
            </div>
          </div>
          <Button variant="secondary" size="sm" onClick={elevate} disabled={elevating || locked}>
            {elevating ? <Spinner className="h-3 w-3" /> : "以管理员身份重启"}
          </Button>
        </div>
      ) : null}

      {env.data && !env.data.ffmpegOk ? (
        <div className="mt-3 flex items-center gap-2 rounded-md border border-line bg-panel p-3 text-small text-secondary">
          <AlertTriangle className="h-4 w-4 shrink-0 text-warning" />
          未找到 ffmpeg：wxgf 原图与视频缩略图不会被转码，其余内容不受影响。
        </div>
      ) : null}

      {notice && <p role="status">{notice}</p>}
      {task.offline ? (
        <p role="alert" className="mt-3 text-small text-warning">任务状态暂不可用，正在重连。下方为上次已知状态，请勿重复启动。</p>
      ) : !snap || task.pending ? (
        <p role="status" className="mt-3 text-small text-secondary">正在确认后台任务…</p>
      ) : snap.status === "blocked" ? (
        <p role="alert" className="mt-3 text-small text-danger">无法读取导出断点，已禁止覆盖。{snap.problems?.join(" ")}</p>
      ) : occupied ? (
        <p role="status" className="mt-3 break-all text-small text-accent">
          {exportLabel(snap)} · {snap.current || snap.request?.accounts.join("、")} · {waiting ? "仅手动继续，不会自动启动" : "可切换页面或刷新"}
        </p>
      ) : null}

      {err ? (
        <div className="mt-3 border-l-2 border-danger bg-danger/10 px-3 py-2 text-small text-danger">
          {err}
        </div>
      ) : null}

      <Panel className="mt-4 p-5">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-subhead text-primary">检测到的账号</h2>
          <div className="flex items-center gap-2">
            <span className="text-micro text-tertiary">导出范围</span>
            <Segmented
              value={scope}
              disabled={locked}
              options={[
                { key: "account", label: "整账号", hint: "导出该账号的全部会话（现状）" },
                { key: "sessions", label: "按会话", hint: "只导出勾选的会话，写独立快照" },
              ]}
              onChange={changeScope}
            />
            <Button
              variant="ghost"
              size="sm"
              onClick={() => list.refetch()}
              disabled={list.isFetching || locked}
            >
              <RefreshCw className={list.isFetching ? "h-3.5 w-3.5 animate-spin" : "h-3.5 w-3.5"} />
              重新检测
            </Button>
          </div>
        </div>

        {scope === "sessions" ? (
          <p className="mb-2 text-micro text-tertiary">
            一次只能选一个账号；会话清单来自上次归档，导出时会重新读取最新数据。
            {mergeMode
              ? "勾选的会话会整段替换主归档里的对应会话，其它会话保持不变，完成后自动更新索引。"
              : "保存位置不是当前数据根：会写成独立片段快照，不并入索引。"}
          </p>
        ) : null}

        {list.isLoading ? (
          <div className="flex h-20 items-center justify-center">
            <Spinner />
          </div>
        ) : accounts.length === 0 ? (
          <EmptyState
            title="没有检测到聊天软件"
            desc="请确认微信或钉钉已登录并至少使用过一次，然后点「重新检测」。"
          />
        ) : (
          <ul className="space-y-2">
            {accounts.map((a) => (
              <AccountRow
                key={`${a.source}:${a.id}`}
                account={a}
                admin={env.data?.admin ?? true}
                checked={picked.includes(`${a.source}:${a.id}`)}
                disabled={!a.available || locked}
                onToggle={() => {
                  const key = `${a.source}:${a.id}`;
                  if (scope === "sessions") {
                    setPicked([key]);
                    setPickedSessions([]);
                    return;
                  }
                  setPicked((prev) =>
                    prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key],
                  );
                }}
              />
            ))}
          </ul>
        )}

        {scope === "sessions" && accounts.length > 0 ? (
          <div className="mt-3">
            <SessionPicker
              account={picked[0] ?? ""}
              value={pickedSessions}
              onChange={setPickedSessions}
              disabled={locked}
            />
          </div>
        ) : null}
      </Panel>

      <ExportSettings
        value={opts}
        running={locked}
        live={occupied ? snap : undefined}
        tuning={task.tuning}
        speedError={task.speedError}
        onSpeed={canTune(snap) && !task.pending && !task.offline ? speed => {
          if (speed !== snap?.selectedSpeed) {
            // 接口错误由应用层保存，切页返回后仍可查看。
            void task.submit({ setSpeed: speed }).catch(() => {});
          }
        } : undefined}
        sessionsMode={scope === "sessions"}
        mergeMode={mergeMode}
        onChange={patchOpts}
      />

      <Panel className="mt-4 p-4">
        <div className="flex flex-wrap items-center gap-3">
          {occupied && snap ? (
            <>
              {waiting ? (
                <Button variant="primary" size="sm" disabled={task.pending || task.offline} onClick={() => control("resume")}>
                  <Play className="h-3 w-3" />
                  {snap.status === "failed" ? "重试未完成部分" : "继续导出"}
                </Button>
              ) : (
                <Button variant="secondary" size="sm" disabled={task.pending || task.offline || ["pausing", "cancelling"].includes(snap.status)}
                  onClick={() => control("pause")}>
                  <Pause className="h-3 w-3" />
                  {snap.status === "pausing" ? "等待安全暂停" : "暂停"}
                </Button>
              )}
              <Button variant="danger" size="sm" disabled={snap.status === "cancelling" || task.pending || task.offline}
                onClick={() => control("cancel")}>
                <Square className="h-3 w-3" />取消
              </Button>
              <span className="min-w-0 break-all text-small text-secondary">
                {running && stageText ? `${stageText} · ` : ""}
                {snap.message || snap.current || exportLabel(snap)}
              </span>
            </>
          ) : (
            <>
              <Button
                variant="primary"
                size="md"
                onClick={start}
                disabled={
                  locked || picked.length === 0 || (scope === "sessions" && pickedSessions.length === 0)
                }
                className="min-w-[140px]"
              >
                <Download className="h-4 w-4" />
                {scope === "sessions"
                  ? `导出 ${pickedSessions.length} 个会话`
                  : `开始导出（${picked.length}）`}
              </Button>
              {/* 片段快照不在当前实例的数据根里，点「查看数据」只会看到未更新的主归档。 */}
              {snap?.status === "succeeded" && !snap.partial && samePathLike(snap.dest, env.data?.dataRoot ?? "") ? (
                <Button variant="secondary" size="md" onClick={() => navigate("overview")}>
                  查看数据
                </Button>
              ) : null}
            </>
          )}
        </div>
      </Panel>

      {snap && snap.total > 0 ? (
        <Panel className="mt-4 p-5">
          <div className="mb-2 flex items-center justify-between text-small">
            <span className="flex items-center gap-2 text-primary">
              {exportLabel(snap)}
              {snap.partial ? <Badge tone="accent">片段快照</Badge> : null}
            </span>
            <span className="text-tertiary tnum">
              {Math.round(ratio * 100)}% · {snap.done}/{snap.total} 个账号已提交
              {snap.failed > 0 ? ` · ${snap.failed} 失败` : ""}
              {snap.running && (snap.steps ?? 0) > 0
                ? ` · 会话 ${snap.step ?? 0}/${snap.steps}`
                : ""}
            </span>
          </div>
          <div className="h-1.5 overflow-hidden rounded-full bg-elevated">
            <div
              className="h-full rounded-full bg-accent transition-[width] duration-300 ease-calm"
              style={{ width: `${Math.round(ratio * 100)}%` }}
            />
          </div>

          <div className="mt-2 break-all text-micro text-secondary">
            {snap.request?.accounts.join("、")} · {snap.request?.sessions?.length ? `${snap.request.sessions.length} 个会话` : "整账号"} · {snap.dest}
          </div>
          {!occupied && snap.selectedSpeed && (
            <p className="mt-2 text-micro text-secondary">
              {speedStatus(snap).current} {speedStatus(snap).note}
            </p>
          )}
          {occupied && (
            <div className="mt-3 space-y-1 rounded-md bg-inset px-3 py-2 text-micro text-secondary">
              <p className="text-primary">已提交 {snap.done}/{snap.total} 个账号 · 当前账号已保存 {snap.savedSessions} 个会话，当前会话已保存 {snap.savedMessages} 条</p>
              <p>微信与钉钉每 256 条或会话结束保存一次。解密、目录提交、索引和表情同步需等当前步骤结束。重启后需手动继续，可能重新解密并校验消息。</p>
              <p>按首次读取的会话清单继续，已完成会话保持当时内容。新会话和后续新增消息请在下次导出更新。未完成的归档与断点保存在本机，取消会清除临时进度。</p>
            </div>
          )}
          {snap.warnings?.map(w => <p key={w} className="text-small text-warning">{w}</p>)}
          {snap.problems?.map((problem, i) => (
            <p key={i} className="break-all text-small text-danger">{problem}</p>
          ))}
          <div
            ref={logRef}
            className="mt-3 max-h-[220px] overflow-y-auto rounded-md bg-inset p-3 font-mono text-micro leading-relaxed text-secondary"
          >
            {logs.length === 0 && running ? <span className="text-tertiary">等待输出…</span> : null}
            {logs.map((line, i) => (
              <div key={i} className={line.startsWith("!") ? "text-danger" : undefined}>
                {line}
              </div>
            ))}
          </div>

          {!snap.running && snap.done > 0 && snap.partial ? (
            <div className="mt-3 rounded-md border border-line bg-inset px-3 py-2">
              <div className="flex items-center gap-2">
                <span className="text-micro text-tertiary">
                  片段快照位置（当前界面显示的仍是主归档，不包含它）
                </span>
                <Button
                  variant="ghost"
                  size="sm"
                  className="ml-auto"
                  onClick={copySnapshotPath}
                >
                  {copied ? "已复制" : "复制路径"}
                </Button>
              </div>
              <div className="mt-1 break-all font-mono text-micro text-secondary">{snap.dest}</div>
              <div className="mt-1 text-micro text-tertiary">
                用 <code>chat-analyze.exe up -data 该目录</code> 新开一个窗口查看这份快照。
              </div>
            </div>
          ) : null}
        </Panel>
      ) : null}

      <ImportPanel />

      <p className="mt-4 text-micro text-tertiary">
        导出只读取本机数据库与进程内存，不会上传任何内容；密钥缓存使用 DPAPI 加密。
      </p>
    </div>
  );
}

// samePathLike 只是给界面提示用：把分隔符和末尾斜杠归一后比较，
// 不追求与后端 SamePath 完全一致（真正的判定在后端做）。
function samePathLike(a: string, b: string): boolean {
  const norm = (s: string) =>
    s.trim().replace(/\//g, "\\").replace(/\\+$/, "").toLowerCase();
  const left = norm(a);
  return left !== "" && left === norm(b);
}

function AccountRow({
  account,
  admin,
  checked,
  disabled,
  onToggle,
}: {
  account: ExportAccount;
  admin: boolean;
  checked: boolean;
  disabled: boolean;
  onToggle: () => void;
}) {
  const isDt = account.source === "dingtalk";
  // 微信 4.x 必须读进程内存取密钥，没提权时把预期先说清楚，别让用户导到一半才失败。
  const needsAdmin = !isDt && !admin && (account.version?.startsWith("4") ?? false);
  return (
    <li>
      <label
        className={cn(
          "flex cursor-pointer items-center gap-3 rounded-md border px-3 py-2.5 transition-colors duration-150 ease-calm",
          checked ? "border-accent/50 bg-accent/8" : "border-line bg-inset hover:border-line-strong",
          disabled && "cursor-not-allowed opacity-50",
        )}
      >
        <input
          type="checkbox"
          checked={checked}
          disabled={disabled}
          onChange={onToggle}
          className="h-4 w-4 shrink-0 cursor-pointer accent-[#6366F1] disabled:cursor-not-allowed"
        />
        <span className={cn("h-2 w-2 shrink-0 rounded-full", isDt ? "bg-info" : "bg-success")} />
        <span className="min-w-0">
          <span className="flex items-center gap-2">
            <span className="truncate text-body text-primary">
              {account.displayName || account.id}
            </span>
            <Badge tone={isDt ? "info" : "success"}>{isDt ? "钉钉" : "微信"}</Badge>
            {account.exported ? <Badge tone="neutral">已导出过</Badge> : null}
          </span>
          <span className="block truncate text-micro text-tertiary">
            {account.version ? `版本 ${account.version} · ` : ""}
            {account.available ? "可以导出" : account.note || "当前不可用"}
            {needsAdmin ? "（需要管理员权限，可能读不到密钥）" : ""}
          </span>
        </span>
        {account.available ? (
          <CheckCircle2 className="ml-auto h-4 w-4 shrink-0 text-tertiary" />
        ) : (
          <AlertTriangle className="ml-auto h-4 w-4 shrink-0 text-warning" />
        )}
      </label>
    </li>
  );
}


