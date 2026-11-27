import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, CheckCircle2, Download, RefreshCw, ShieldAlert, Square } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "../lib/api";
import { exportLogLine, phaseLabel } from "../lib/export-log";
import { useApp } from "../lib/state";
import { cn } from "../lib/utils";
import type { ExportAccount, ExportSnapshot } from "../lib/types";
import { Badge, Button, EmptyState, Input, Panel, Spinner } from "../components/ui";
import { ImportPanel } from "../components/import-panel";

// ExportRoute 是面向「不想碰命令行」的用户的导出向导：
// 探测账号 → 勾选 → 点一下 → 看进度 → 自动建索引。
export function ExportRoute() {
  const { navigate } = useApp();
  const qc = useQueryClient();

  const env = useQuery({ queryKey: ["export-env"], queryFn: api.exportEnv });
  const list = useQuery({ queryKey: ["export-accounts"], queryFn: api.exportAccounts });

  const [picked, setPicked] = useState<string[]>([]);
  const [dest, setDest] = useState("");
  const [full, setFull] = useState(false);
  const [withMedia, setWithMedia] = useState(true);
  // 默认开启：表情图的 CDN 地址带签名，晚几天再抓就只剩 401。
  const [withStickers, setWithStickers] = useState(true);
  const [snap, setSnap] = useState<ExportSnapshot | null>(null);
  const [logs, setLogs] = useState<string[]>([]);
  const [err, setErr] = useState("");
  const [elevating, setElevating] = useState(false);
  const sinceRef = useRef(0);
  const logRef = useRef<HTMLDivElement>(null);

  const accounts = list.data?.accounts ?? [];
  const running = snap?.running ?? false;

  // 账号只有一两个时，光用 done/total 会让进度条长时间停在同一格；
  // 把当前账号的会话进度折算进来，进度条才会跟着「一个个聊天」推进。
  const ratio = useMemo(() => {
    if (!snap || snap.total <= 0) return 0;
    const steps = snap.steps ?? 0;
    const inFlight = snap.phase === "parse" && steps > 0 ? (snap.step ?? 0) / steps : 0;
    return Math.min(1, (snap.done + snap.failed + inFlight) / snap.total);
  }, [snap]);
  const stageText = running ? phaseLabel(snap?.phase) : "";

  // 首次拿到账号后默认勾选所有可用账号，让「点一下就好」成立。
  useEffect(() => {
    if (accounts.length === 0) return;
    setPicked((prev) =>
      prev.length > 0 ? prev : accounts.filter((a) => a.available).map((a) => `${a.source}:${a.id}`),
    );
  }, [accounts]);

  useEffect(() => {
    if (!dest && env.data?.dataRoot) setDest(env.data.dataRoot);
  }, [env.data, dest]);

  // 轮询进度：导出可能十几分钟，轮询比 SSE 更耐断线和后台标签页。
  useEffect(() => {
    if (!running) return;
    let stop = false;
    const tick = async () => {
      const res = await api.exportEvents(sinceRef.current);
      if (stop) return;
      sinceRef.current = res.snapshot.nextId;
      setSnap(res.snapshot);
      if (res.events.length > 0) {
        setLogs((prev) => [
          ...prev,
          ...res.events.map(exportLogLine).filter(Boolean).slice(-120),
        ]);
      }
      if (!res.snapshot.running) {
        qc.invalidateQueries({ queryKey: ["overview"] });
        qc.invalidateQueries({ queryKey: ["sessions"] });
        qc.invalidateQueries({ queryKey: ["accounts"] });
        qc.invalidateQueries({ queryKey: ["export-env"] });
        qc.invalidateQueries({ queryKey: ["export-accounts"] });
      }
    };
    const timer = window.setInterval(tick, 600);
    void tick();
    return () => {
      stop = true;
      window.clearInterval(timer);
    };
  }, [running, qc]);

  useEffect(() => {
    logRef.current?.scrollTo({ top: logRef.current.scrollHeight });
  }, [logs]);

  const start = async () => {
    setErr("");
    setLogs([]);
    sinceRef.current = 0;
    try {
      const s = await api.exportStart({
        accounts: picked,
        dest,
        full,
        withMedia,
        downloadStickers: withStickers,
      });
      setSnap(s);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const elevate = async () => {
    setElevating(true);
    setErr("");
    try {
      await api.exportElevate();
      setLogs((prev) => [...prev, "已在新的管理员窗口中重启，请回到那个窗口继续操作。"]);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
    setElevating(false);
  };

  return (
    <div className="mx-auto max-w-[900px] px-6 py-6">
      <h1 className="text-display text-primary">导出聊天记录</h1>
      <p className="mt-1 text-small text-secondary">
        勾选要导出的账号，点开始即可。导出完成后索引会自动更新，不需要再执行任何命令。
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
          <Button variant="secondary" size="sm" onClick={elevate} disabled={elevating}>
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

      {err ? (
        <div className="mt-3 border-l-2 border-danger bg-danger/10 px-3 py-2 text-small text-danger">
          {err}
        </div>
      ) : null}

      <Panel className="mt-4 p-5">
        <div className="mb-3 flex items-center justify-between">
          <h2 className="text-subhead text-primary">检测到的账号</h2>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => list.refetch()}
            disabled={list.isFetching || running}
          >
            <RefreshCw className={list.isFetching ? "h-3.5 w-3.5 animate-spin" : "h-3.5 w-3.5"} />
            重新检测
          </Button>
        </div>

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
                disabled={!a.available || running}
                onToggle={() =>
                  setPicked((prev) => {
                    const key = `${a.source}:${a.id}`;
                    return prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key];
                  })
                }
              />
            ))}
          </ul>
        )}
      </Panel>

      <Panel className="mt-4 p-5">
        <h2 className="mb-3 text-subhead text-primary">导出设置</h2>
        <div className="grid grid-cols-2 gap-4">
          <label className="col-span-2 flex flex-col gap-1.5">
            <span className="text-small text-secondary">保存到</span>
            <Input value={dest} onChange={(e) => setDest(e.target.value)} disabled={running} />
            <span className="text-micro text-tertiary">
              建议放在空间充足的非系统盘；导出后可以用 -data 指向这里启动。
            </span>
          </label>

          <Toggle
            label="全量导出"
            hint="忽略上次进度，重新导出全部历史"
            checked={full}
            disabled={running}
            onChange={setFull}
          />
          <Toggle
            label="包含媒体文件"
            hint="图片、语音、视频、文件；关掉只导文本，最快"
            checked={withMedia}
            disabled={running}
            onChange={setWithMedia}
          />
          <Toggle
            label="同时下载表情包"
            hint="表情图的地址有时效，导出后立刻抓才抓得到；会多花两三分钟"
            checked={withStickers}
            disabled={running}
            onChange={setWithStickers}
          />
        </div>

        <div className="mt-4 flex items-center gap-3">
          {running ? (
            <>
              <Button variant="danger" size="sm" onClick={() => api.exportCancel()}>
                <Square className="h-3 w-3" />
                取消
              </Button>
              <span className="text-small text-secondary">
                {stageText ? `${stageText} · ` : ""}
                {snap?.message || snap?.current || "正在导出…"}
              </span>
            </>
          ) : (
            <>
              <Button
                variant="primary"
                size="md"
                onClick={start}
                disabled={picked.length === 0}
                className="min-w-[140px]"
              >
                <Download className="h-4 w-4" />
                开始导出（{picked.length}）
              </Button>
              {snap && !snap.running && snap.total > 0 ? (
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
            <span className="text-primary">
              {snap.running ? "导出中" : snap.failed > 0 ? "已完成（含失败项）" : "已完成"}
            </span>
            <span className="text-tertiary tnum">
              {Math.round(ratio * 100)}% · {snap.done + snap.failed}/{snap.total} 个账号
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

          <div
            ref={logRef}
            className="mt-3 max-h-[220px] overflow-y-auto rounded-md bg-inset p-3 font-mono text-micro leading-relaxed text-secondary"
          >
            {logs.length === 0 ? <span className="text-tertiary">等待输出…</span> : null}
            {logs.map((line, i) => (
              <div key={i} className={line.startsWith("!") ? "text-danger" : undefined}>
                {line}
              </div>
            ))}
          </div>
        </Panel>
      ) : null}

      <ImportPanel />

      <p className="mt-4 text-micro text-tertiary">
        导出只读取本机数据库与进程内存，不会上传任何内容；密钥缓存使用 DPAPI 加密。
      </p>
    </div>
  );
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

function Toggle({
  label,
  hint,
  checked,
  disabled,
  onChange,
}: {
  label: string;
  hint: string;
  checked: boolean;
  disabled: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label className="flex cursor-pointer items-start gap-2.5">
      <input
        type="checkbox"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
        className="mt-0.5 h-4 w-4 cursor-pointer accent-[#6366F1] disabled:cursor-not-allowed"
      />
      <span>
        <span className="block text-small text-primary">{label}</span>
        <span className="block text-micro text-tertiary">{hint}</span>
      </span>
    </label>
  );
}
