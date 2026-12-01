import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertCircle, Check, Download, RefreshCw, Sparkles, Tag, Trash2, X } from "lucide-react";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent as ReactMouseEvent,
} from "react";
import { api } from "../lib/api";
import { useApp } from "../lib/state";
import { cn } from "../lib/utils";
import type { ModelView, StickerItem, StickerJob } from "../lib/types";
import { Badge, Button, EmptyState, Input, Panel, Spinner } from "../components/ui";

const FILTERS = [
  { key: "all", label: "全部" },
  { key: "new", label: "未标注" },
  { key: "ai", label: "AI 已标" },
  { key: "reviewed", label: "已确认" },
  { key: "ignored", label: "已忽略" },
];

// 引用次数筛选：高引用通常是真表情，仅 1 次的更可能是误收的照片。
const HITS_FILTERS = [
  { key: "all", label: "引用次数：不限", min: 0, max: 0 },
  { key: "eq1", label: "仅 1 次", min: 0, max: 1 },
  { key: "ge2", label: "≥ 2 次", min: 2, max: 0 },
  { key: "ge3", label: "≥ 3 次", min: 3, max: 0 },
  { key: "ge5", label: "≥ 5 次", min: 5, max: 0 },
  { key: "ge10", label: "≥ 10 次", min: 10, max: 0 },
  { key: "ge20", label: "≥ 20 次", min: 20, max: 0 },
];

// 来源筛选：归档里可能同时有微信和钉钉，混在一起时按来源收窄。
const SOURCES = [
  { key: "all", label: "全部来源" },
  { key: "wechat", label: "微信" },
  { key: "dingtalk", label: "钉钉" },
];

const STATUS_META: Record<string, { label: string; tone: "neutral" | "accent" | "success" | "warning" }> = {
  new: { label: "未标注", tone: "neutral" },
  ai: { label: "AI 待核对", tone: "accent" },
  reviewed: { label: "已确认", tone: "success" },
  ignored: { label: "已忽略", tone: "warning" },
};

// 供应商模型清单缓存：拉一次就存下来，切页面/重启不用重新等网络。
const MODEL_CACHE_TTL = 6 * 3600 * 1000;

function readModelCache(id: string): { at: number; models: string[] } | null {
  try {
    const raw = localStorage.getItem(`ca.stickerModels:${id}`);
    if (!raw) return null;
    const v = JSON.parse(raw) as { at?: number; models?: string[] };
    if (!v || !Array.isArray(v.models) || v.models.length === 0) return null;
    return { at: v.at ?? 0, models: v.models };
  } catch {
    return null;
  }
}

function writeModelCache(id: string, models: string[]) {
  try {
    localStorage.setItem(`ca.stickerModels:${id}`, JSON.stringify({ at: Date.now(), models }));
  } catch {
    // localStorage 配额满时忽略：下次重新拉即可。
  }
}

// 表情库：把聊天里出现过的表情收集起来，用视觉模型打语义标签，人工核对后沉淀。
export function StickersRoute() {
  const qc = useQueryClient();
  const { navigate } = useApp();
  const [filter, setFilter] = useState("all");
  // 引用次数区间：真表情会被反复引用，混进来的照片通常只出现一次。
  const [hitsKey, setHitsKey] = useState("all");
  const hits = HITS_FILTERS.find((f) => f.key === hitsKey) ?? HITS_FILTERS[0];
  // 来源筛选：微信 / 钉钉 / 全部。
  const [sourceKey, setSourceKey] = useState("all");
  const source = SOURCES.find((s) => s.key === sourceKey) ?? SOURCES[0];
  const [picked, setPicked] = useState<string[]>([]);
  const [editing, setEditing] = useState<StickerItem | null>(null);
  // 大图预览：非勾选模式下点卡片打开，勾选模式下点卡片仍是勾选。
  const [preview, setPreview] = useState<StickerItem | null>(null);
  const [busy, setBusy] = useState("");
  // 单张打标是同步请求：记住是哪张在跑，卡片上显示「打标中…」。
  const [labelingKey, setLabelingKey] = useState("");
  // 勾选模式：开启后按住鼠标滑过卡片即可连续勾选/取消。
  const [selectMode, setSelectMode] = useState(
    () => localStorage.getItem("ca.stickerSelect") === "1",
  );
  // 联合上下文：打标时把表情出现处的聊天记录一并送给模型。
  const [withContext, setWithContext] = useState(
    () => localStorage.getItem("ca.stickerContext") === "1",
  );
  // 拖动过程中要「刷成」的状态（null 表示没在拖）。
  const dragRef = useRef<boolean | null>(null);
  const [err, setErr] = useState("");
  const [job, setJob] = useState<StickerJob | null>(null);

  const list = useQuery({
    queryKey: ["stickers", filter, hitsKey, sourceKey],
    queryFn: () => api.stickers(filter, hits.min, hits.max, source.key),
  });
  const models = useQuery({ queryKey: ["models"], queryFn: api.models });
  // 记住上次选择的模型配置（供应商），切页面/重启后不再退回第一个。
  const [modelId, setModelId] = useState(() => localStorage.getItem("ca.stickerModelId") ?? "");

  const items = list.data?.items ?? [];
  const stats = list.data?.stats;
  const running = job?.running ?? false;
  const [confirmAll, setConfirmAll] = useState(false);
  const [confirmClear, setConfirmClear] = useState(false);

  // 正在打标的目标：后端每处理完一张就回报一个 key，这里据此逐张撤掉 loading。
  const pendingKeys = useMemo(() => {
    if (!job?.running || job.kind !== "classify") return new Set<string>();
    const done = new Set(job.doneKeys ?? []);
    return new Set((job.keys ?? []).filter((k) => !done.has(k)));
  }, [job]);

  useEffect(() => {
    if (list.data?.job) setJob(list.data.job);
  }, [list.data]);

  // 任务进行中每 800ms 刷新：扫描是本地的很快，打标要调模型可能几十秒。
  useEffect(() => {
    if (!running) return;
    const timer = window.setInterval(async () => {
      const res = await api.stickers(filter, hits.min, hits.max, source.key);
      setJob(res.job);
      if (!res.job.running) {
        setJob(res.job);
        qc.invalidateQueries({ queryKey: ["stickers"] });
      }
    }, 800);
    return () => window.clearInterval(timer);
  }, [running, filter, hitsKey, sourceKey, qc]);

  // 两个开关都记住状态：勾选模式与联合上下文属于使用习惯，不该每次进页面重设。
  useEffect(() => {
    localStorage.setItem("ca.stickerSelect", selectMode ? "1" : "0");
  }, [selectMode]);
  useEffect(() => {
    localStorage.setItem("ca.stickerContext", withContext ? "1" : "0");
  }, [withContext]);

  // 松开鼠标就结束一次「按住划选」。
  useEffect(() => {
    const up = () => {
      dragRef.current = null;
    };
    window.addEventListener("mouseup", up);
    return () => window.removeEventListener("mouseup", up);
  }, []);

  const setPickedTo = (key: string, on: boolean) =>
    setPicked((prev) =>
      on ? (prev.includes(key) ? prev : [...prev, key]) : prev.filter((k) => k !== key),
    );

  const activeModel = useMemo(
    () => models.data?.models.find((m) => m.id === modelId) ?? models.data?.models[0],
    [models.data, modelId],
  );

  // 供应商 / 模型两级选择：同一个供应商下可以配多个模型（例如文本与视觉各一），
  // 先按 name 分组；模型下拉再用 GET /models 拉供应商的真实模型清单。
  const modelList = models.data?.models ?? [];
  const providerNames = Array.from(new Set(modelList.map((m) => m.name || m.model)));
  const activeProvider = activeModel ? activeModel.name || activeModel.model : providerNames[0] ?? "";

  const [runModel, setRunModel] = useState("");
  const [modelChoices, setModelChoices] = useState<string[]>([]);
  const [discovering, setDiscovering] = useState(false);
  const [discoverErr, setDiscoverErr] = useState("");

  const loadProviderModels = useCallback(async (m: ModelView, force = false) => {
    // 每个供应商单独记上次选的模型，切回来还是那一只。
    const saved = localStorage.getItem(`ca.stickerRunModel:${m.id}`) ?? "";
    const pickFrom = (list: string[]) => {
      const pick = [saved, m.model].find((v) => v && list.includes(v));
      return pick ?? list[0];
    };

    const cached = readModelCache(m.id);
    if (cached) {
      // 先用缓存渲染，避免每次进页面都空着等网络。
      setModelChoices(cached.models);
      setRunModel((prev) => (prev && cached.models.includes(prev) ? prev : pickFrom(cached.models)));
      if (!force && Date.now() - cached.at < MODEL_CACHE_TTL) return;
    }

    setDiscovering(true);
    setDiscoverErr("");
    try {
      const r = await api.discoverModels(m.baseUrl, "", m.id);
      if (r.ok && r.models && r.models.length > 0) {
        writeModelCache(m.id, r.models);
        setModelChoices(r.models);
        setRunModel((prev) => (prev && r.models!.includes(prev) ? prev : pickFrom(r.models!)));
      } else if (cached) {
        // 拉取失败但有缓存：继续用缓存，不覆盖成单个模型。
        setDiscoverErr("");
      } else {
        setModelChoices([m.model]);
        setRunModel(m.model);
        setDiscoverErr(r.message || "供应商没有返回模型列表，已退回配置里的模型");
      }
    } catch (e) {
      if (!cached) {
        setModelChoices([m.model]);
        setRunModel(m.model);
        setDiscoverErr(e instanceof Error ? e.message : String(e));
      }
    }
    setDiscovering(false);
  }, []);

  // 换供应商就重新拉一次模型清单；失败时退回配置里的那个。
  useEffect(() => {
    if (activeModel) void loadProviderModels(activeModel);
  }, [activeModel?.id, loadProviderModels]);

  // 记住模型配置；配置被删或从没选过时回落到第一个可用模型。
  useEffect(() => {
    const list = models.data?.models;
    if (!list || list.length === 0) return;
    if (!list.some((m) => m.id === modelId)) setModelId(list[0].id);
  }, [models.data, modelId]);
  useEffect(() => {
    if (modelId) localStorage.setItem("ca.stickerModelId", modelId);
  }, [modelId]);
  // 记住当前供应商下选的具体模型。
  useEffect(() => {
    if (activeModel?.id && runModel) {
      localStorage.setItem(`ca.stickerRunModel:${activeModel.id}`, runModel);
    }
  }, [activeModel?.id, runModel]);

  // 清空是不可逆操作：先弹二次确认，再真正删库。
  const runClear = async () => {
    setConfirmClear(false);
    setBusy("clear");
    try {
      await api.stickerClear();
      setPicked([]);
      qc.invalidateQueries({ queryKey: ["stickers"] });
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
    setBusy("");
  };

  const runSync = async () => {
    setErr("");
    setBusy("sync");
    try {
      setJob(await api.stickerSync());
      qc.invalidateQueries({ queryKey: ["stickers"] });
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
    setBusy("");
  };

  const runClassify = async (keys: string[] = []) => {
    setErr("");
    setBusy("classify");
    try {
      setJob(
        await api.stickerClassify(activeModel?.id ?? "", filter, hits.min, hits.max, {
          keys,
          withContext,
          source: source.key,
          model: runModel || activeModel?.model,
        }),
      );
      if (keys.length > 0) setPicked([]);
      qc.invalidateQueries({ queryKey: ["stickers"] });
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
    setBusy("");
  };

  // 关闭服务端留下的错误横幅（不接口化清，刷新还会回来）。
  const dismissJobError = async () => {
    try {
      setJob(await api.stickerDismissJob());
    } catch {
      setJob((prev) => (prev ? { ...prev, error: "" } : prev));
    }
  };

  // 单张打标：悬浮到卡片上点按钮，等模型返回后刷新这张卡。
  const labelOne = async (key: string) => {
    setErr("");
    setLabelingKey(key);
    try {
      await api.stickerClassifyOne(key, activeModel?.id ?? "", withContext, runModel);
      qc.invalidateQueries({ queryKey: ["stickers"] });
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
    setLabelingKey("");
  };

  const bulk = async (action: "accept" | "ignore" | "reset") => {
    if (picked.length === 0) return;
    setBusy(action);
    try {
      await api.stickerBulk(picked, action);
      setPicked([]);
      qc.invalidateQueries({ queryKey: ["stickers"] });
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
    setBusy("");
  };

  // 单张忽略：悬浮按钮直接调用，不经过批量选择。
  const ignoreOne = async (key: string) => {
    setErr("");
    try {
      await api.stickerBulk([key], "ignore");
      setPicked((prev) => prev.filter((k) => k !== key));
      qc.invalidateQueries({ queryKey: ["stickers"] });
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  // 批量导出：后端返回 zip，这里转 blob 触发浏览器下载。
  const exportZip = async (keys: string[]) => {
    setBusy("export");
    setErr("");
    try {
      const blob = await api.stickerExportZip(keys);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `stickers-${new Date().toISOString().slice(0, 10)}.zip`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      // 立刻 revoke 会让部分浏览器的下载中断，延后释放。
      window.setTimeout(() => URL.revokeObjectURL(url), 10_000);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
    setBusy("");
  };

  return (
    <div className="mx-auto max-w-[1200px] px-6 py-6">
      <div className="flex flex-wrap items-end gap-3">
        <div>
          <h1 className="text-display text-primary">表情库</h1>
          <p className="mt-1 text-small text-secondary">
            从聊天记录里收集表情，用视觉模型打语义标签，核对后可用于检索与 AI 分析。
          </p>
        </div>
        <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
          <select
            value={activeProvider}
            onChange={(e) => {
              const first = modelList.find((m) => (m.name || m.model) === e.target.value);
              if (first) {
                // 先清空，避免上一个供应商的模型名留在下拉里。
                setRunModel("");
                setModelId(first.id);
              }
            }}
            title="供应商（模型服务）"
            className="h-8 max-w-[150px] shrink-0 cursor-pointer rounded-md border border-line-strong bg-inset px-2 text-small text-secondary focus:border-accent focus:outline-none"
          >
            {providerNames.length === 0 ? <option value="">未配置模型</option> : null}
            {providerNames.map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </select>
          <select
            value={runModel || activeModel?.model || ""}
            onChange={(e) => setRunModel(e.target.value)}
            title="该供应商可用的模型（来自 GET /models）"
            className="h-8 max-w-[200px] shrink-0 cursor-pointer rounded-md border border-line-strong bg-inset px-2 text-small text-secondary focus:border-accent focus:outline-none"
          >
            {(modelChoices.length > 0 ? modelChoices : activeModel ? [activeModel.model] : []).map(
              (name) => (
                <option key={name} value={name}>
                  {name}
                </option>
              ),
            )}
          </select>
          <button
            type="button"
            onClick={() => activeModel && void loadProviderModels(activeModel, true)}
            disabled={discovering || !activeModel}
            title="从供应商重新获取可用模型"
            className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-line-strong bg-inset text-secondary transition-colors hover:text-primary disabled:opacity-50"
          >
            {discovering ? <Spinner className="h-3.5 w-3.5" /> : <RefreshCw className="h-3.5 w-3.5" />}
          </button>
          <Button
            variant="ghost"
            size="md"
            className="shrink-0"
            onClick={() => setConfirmClear(true)}
            disabled={busy !== "" || running}
            title="清空表情库（不影响聊天归档）"
          >
            清空
          </Button>
          <Button
            variant="secondary"
            size="md"
            className="shrink-0"
            onClick={runSync}
            disabled={busy !== "" || running}
          >
            {busy === "sync" ? <Spinner className="h-3 w-3" /> : <Tag className="h-3.5 w-3.5" />}
            扫描表情
          </Button>
          <button
            type="button"
            onClick={() => setSelectMode((v) => !v)}
            title="开启后按住鼠标滑过表情即可连续勾选/取消，勾选后可只打标这些"
            className={cn(
              "flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-small transition-colors duration-150 ease-calm",
              selectMode
                ? "bg-accent/12 text-accent-hover"
                : "text-secondary hover:bg-elevated hover:text-primary",
            )}
          >
            <span
              className={cn(
                "flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-[3px] border transition-colors",
                selectMode
                  ? "border-accent bg-accent text-white"
                  : "border-line-strong bg-inset text-transparent",
              )}
            >
              <Check className="h-2.5 w-2.5" strokeWidth={3} />
            </span>
            勾选模式
          </button>
          <button
            type="button"
            onClick={() => setWithContext((v) => !v)}
            title="打标时把这张表情出现处的聊天记录一并送给模型，帮助判断语气与场景"
            className={cn(
              "flex h-8 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-small transition-colors duration-150 ease-calm",
              withContext
                ? "bg-accent/12 text-accent-hover"
                : "text-secondary hover:bg-elevated hover:text-primary",
            )}
          >
            <span
              className={cn(
                "flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-[3px] border transition-colors",
                withContext
                  ? "border-accent bg-accent text-white"
                  : "border-line-strong bg-inset text-transparent",
              )}
            >
              <Check className="h-2.5 w-2.5" strokeWidth={3} />
            </span>
            联合上下文
          </button>
          <Button
            variant="primary"
            size="md"
            className="shrink-0 whitespace-nowrap"
            onClick={() => setConfirmAll(true)}
            disabled={
              busy !== "" ||
              (models.data?.models?.length ?? 0) === 0 ||
              filter === "reviewed" ||
              filter === "ignored"
            }
            title={
              filter === "reviewed" || filter === "ignored"
                ? "当前筛选下没有可打标的表情"
                : hits.min > 0 || hits.max > 0
                  ? "只处理当前引用次数筛选下的待标注表情"
                  : "只处理当前筛选下的待标注表情"
            }
          >
            {busy === "classify" ? <Spinner className="h-3 w-3" /> : <Sparkles className="h-3.5 w-3.5" />}
            AI 打标
          </Button>
        </div>
      </div>

      {discoverErr ? (
        <div className="mt-1 text-right text-micro text-warning">{discoverErr}</div>
      ) : null}

      {selectMode ? (
        <div className="mt-2 text-right text-micro text-tertiary">
          按住鼠标在表情包上滑动，可快速多选 / 取消；松手结束
        </div>
      ) : null}

      <div className="mt-4 grid grid-cols-5 gap-3">
        <Stat label="表情总数" value={stats?.total ?? 0} />
        <Stat label="未标注" value={stats?.new ?? 0} />
        <Stat label="AI 待核对" value={stats?.ai ?? 0} />
        <Stat label="已确认" value={stats?.reviewed ?? 0} />
        <Stat label="累计引用" value={stats?.hits ?? 0} />
      </div>

      {job && (job.message || job.error) ? (
        <div
          className={cn(
            "mt-3 flex items-start gap-2 rounded-md border px-3 py-2 text-small",
            job.error
              ? "border-danger/30 bg-danger/10 text-danger"
              : "border-line bg-panel text-secondary",
          )}
        >
          <span className="min-w-0 flex-1">
            {job.error || job.message}
            {job.running && job.total > 0 ? (
              <span className="ml-2 text-tertiary tnum">
                {job.done}/{job.total}
              </span>
            ) : null}
          </span>
          {job.error ? (
            <button
              type="button"
              onClick={() => void dismissJobError()}
              className="shrink-0 text-micro text-tertiary hover:text-primary"
              title="关闭这条错误提示"
            >
              关闭
            </button>
          ) : null}
        </div>
      ) : null}

      {err ? (
        <div className="mt-3 flex items-start gap-2 border-l-2 border-danger bg-danger/10 px-3 py-2 text-small text-danger">
          <span className="min-w-0 flex-1">{err}</span>
          <button
            type="button"
            onClick={() => setErr("")}
            className="shrink-0 text-micro text-tertiary hover:text-primary"
            title="关闭这条提示"
          >
            关闭
          </button>
        </div>
      ) : null}

      {(models.data?.models?.length ?? 0) === 0 ? (
        <div className="mt-3 flex items-center gap-2 rounded-md border border-line bg-panel px-3 py-2 text-small text-secondary">
          <AlertCircle className="h-4 w-4 shrink-0 text-warning" />
          还没有配置模型，「扫描表情」可用，但「AI 打标」需要一个支持看图的视觉模型。
          <button
            type="button"
            onClick={() => navigate("settings")}
            className="ml-auto shrink-0 text-accent-hover hover:underline"
          >
            去设置
          </button>
        </div>
      ) : null}

      <div className="mt-4 flex flex-wrap items-center gap-1">
        {FILTERS.map((f) => (
          <button
            key={f.key}
            type="button"
            onClick={() => setFilter(f.key)}
            className={cn(
              "h-7 rounded-md px-2.5 text-small transition-colors duration-150 ease-calm",
              filter === f.key
                ? "bg-accent/12 text-accent-hover"
                : "text-secondary hover:bg-elevated hover:text-primary",
            )}
          >
            {f.label}
          </button>
        ))}
        <select
          value={hitsKey}
          onChange={(e) => setHitsKey(e.target.value)}
          title="按被引用次数筛选：混进来的照片通常只出现一次"
          className="ml-1 h-7 cursor-pointer rounded-md border border-line-strong bg-inset px-1.5 text-small text-secondary focus:border-accent focus:outline-none"
        >
          {HITS_FILTERS.map((f) => (
            <option key={f.key} value={f.key}>
              {f.label}
            </option>
          ))}
        </select>
        <select
          value={sourceKey}
          onChange={(e) => setSourceKey(e.target.value)}
          title="按表情来源筛选"
          className="h-7 cursor-pointer rounded-md border border-line-strong bg-inset px-1.5 text-small text-secondary focus:border-accent focus:outline-none"
        >
          {SOURCES.map((s) => (
            <option key={s.key} value={s.key}>
              {s.label}
            </option>
          ))}
        </select>
        <span className="ml-1 text-micro text-tertiary tnum">{items.length} 张</span>
        {hits.min > 0 || hits.max > 0 ? (
          <span className="text-micro text-tertiary">AI 打标只处理这些</span>
        ) : null}
        {picked.length > 0 ? (
          <div className="ml-auto flex items-center gap-2">
            <span className="text-small text-tertiary">已选 {picked.length}</span>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => runClassify(picked)}
              disabled={busy !== "" || (models.data?.models?.length ?? 0) === 0}
              title={withContext ? "带上表情出现处的聊天记录一起打标" : "只按图片内容打标"}
            >
              <Sparkles className="h-3.5 w-3.5" />
              打标选中（{picked.length}）
            </Button>
            <Button variant="secondary" size="sm" onClick={() => exportZip(picked)} disabled={busy !== ""}>
              <Download className="h-3.5 w-3.5" />
              导出选中
            </Button>
            <Button variant="secondary" size="sm" onClick={() => bulk("accept")} disabled={busy !== ""}>
              <Check className="h-3.5 w-3.5" />
              采纳 AI
            </Button>
            <Button variant="secondary" size="sm" onClick={() => bulk("ignore")} disabled={busy !== ""}>
              忽略
            </Button>
            <Button variant="danger" size="sm" onClick={() => bulk("reset")} disabled={busy !== ""}>
              <Trash2 className="h-3.5 w-3.5" />
              重置
            </Button>
          </div>
        ) : (
          (stats?.total ?? 0) > 0 && (
            <div className="ml-auto">
              <Button variant="ghost" size="sm" onClick={() => exportZip([])} disabled={busy !== ""}>
                <Download className="h-3.5 w-3.5" />
                导出全部
              </Button>
            </div>
          )
        )}
      </div>

      {list.isLoading ? (
        <div className="flex h-40 items-center justify-center">
          <Spinner className="h-5 w-5" />
        </div>
      ) : items.length === 0 ? (
        <Panel className="mt-4">
          <EmptyState
            title="还没有表情"
            desc="先点「扫描表情」从聊天记录里收集；收集后可以用视觉模型批量打标。"
          />
        </Panel>
      ) : (
        <div
          className={cn(
            "mt-4 grid grid-cols-[repeat(auto-fill,minmax(140px,1fr))] gap-3",
            selectMode && "select-none",
          )}
        >
          {items.map((it) => (
            <StickerCard
              key={it.key}
              item={it}
              picked={picked.includes(it.key)}
              labeling={labelingKey === it.key || pendingKeys.has(it.key)}
              selectMode={selectMode}
              onPreview={() => setPreview(it)}
              onSelectStart={() => {
                const target = !picked.includes(it.key);
                dragRef.current = target;
                setPickedTo(it.key, target);
              }}
              onSelectOver={() => {
                if (dragRef.current !== null) setPickedTo(it.key, dragRef.current);
              }}
              onEdit={() => setEditing(it)}
              onLabel={() => labelOne(it.key)}
              onIgnore={() => ignoreOne(it.key)}
            />
          ))}
        </div>
      )}

      {confirmClear ? (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-6">
          <button
            type="button"
            aria-label="关闭"
            className="absolute inset-0"
            onClick={() => setConfirmClear(false)}
          />
          <div className="relative z-10 w-[420px] rounded-lg border border-line bg-elevated p-4 shadow-overlay">
            <div className="flex items-center justify-between">
              <h2 className="text-subhead text-primary">清空表情库？</h2>
              <button
                type="button"
                onClick={() => setConfirmClear(false)}
                className="flex h-6 w-6 items-center justify-center rounded-sm text-tertiary hover:bg-panel hover:text-primary"
                aria-label="关闭"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <p className="mt-3 text-small text-secondary">
              会删除所有已收集的表情图片、AI 标注与人工标注，<span className="text-danger">不可恢复</span>。
              聊天归档与消息本身不受影响，之后可以重新「扫描表情」收回来。
            </p>
            <div className="mt-4 flex justify-end gap-2">
              <Button variant="ghost" size="md" onClick={() => setConfirmClear(false)}>
                取消
              </Button>
              <Button variant="danger" size="md" onClick={() => void runClear()} disabled={busy !== ""}>
                {busy === "clear" ? <Spinner className="h-3 w-3" /> : null}
                确认清空
              </Button>
            </div>
          </div>
        </div>
      ) : null}

      {confirmAll ? (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-6">
          <button
            type="button"
            aria-label="关闭"
            className="absolute inset-0"
            onClick={() => setConfirmAll(false)}
          />
          <div className="relative z-10 w-[420px] rounded-lg border border-line bg-elevated p-4 shadow-overlay">
            <div className="flex items-center justify-between">
              <h2 className="text-subhead text-primary">一次性给所有表情包打标？</h2>
              <button
                type="button"
                onClick={() => setConfirmAll(false)}
                className="flex h-6 w-6 items-center justify-center rounded-sm text-tertiary hover:bg-panel hover:text-primary"
                aria-label="关闭"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <p className="mt-3 text-small text-secondary">
              将对当前筛选（{FILTERS.find((f) => f.key === filter)?.label ?? "全部"}
              {hits.min > 0 || hits.max > 0 ? ` · ${hits.label}` : ""}
              {source.key !== "all" ? ` · ${source.label}` : ""}）下的待标注表情逐张调用视觉模型，
              本次最多 60 张。每张都会消耗模型额度，耗时取决于网络与限速。
              <span className="ml-1 text-tertiary">模型：{runModel || activeModel?.model}</span>
            </p>
            <p className="mt-2 text-micro text-tertiary">
              开始后每张卡片会显示 loading，处理完一张就撤掉一张。
              {running
                ? "当前已有打标任务在跑，本次会加入队列，等前面的批次处理完自动继续。"
                : "可以重复点击，后来的批次会进入队列；关闭页面不会中断后台任务。"}
            </p>
            <div className="mt-4 flex justify-end gap-2">
              <Button variant="ghost" size="md" onClick={() => setConfirmAll(false)}>
                取消
              </Button>
              <Button
                variant="primary"
                size="md"
                onClick={() => {
                  setConfirmAll(false);
                  void runClassify();
                }}
              >
                <Sparkles className="h-3.5 w-3.5" />
                开始打标
              </Button>
            </div>
          </div>
        </div>
      ) : null}

      {preview ? <StickerZoom item={preview} onClose={() => setPreview(null)} /> : null}

      {editing ? (
        <EditDialog
          item={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            qc.invalidateQueries({ queryKey: ["stickers"] });
          }}
        />
      ) : null}
    </div>
  );
}

function Stat({ label, value }: { label: string; value: number }) {
  return (
    <Panel className="p-4">
      <div className="text-micro text-tertiary">{label}</div>
      <div className="mt-1 font-mono text-title text-primary tnum">{value}</div>
    </Panel>
  );
}

function StickerCard({
  item,
  picked,
  labeling,
  selectMode,
  onPreview,
  onSelectStart,
  onSelectOver,
  onEdit,
  onLabel,
  onIgnore,
}: {
  item: StickerItem;
  picked: boolean;
  labeling: boolean;
  selectMode: boolean;
  onPreview: () => void;
  onSelectStart: () => void;
  onSelectOver: () => void;
  onEdit: () => void;
  onLabel: () => void;
  onIgnore: () => void;
}) {
  const meta = STATUS_META[item.status] ?? STATUS_META.new;
  const label = item.label || item.aiLabel;

  return (
    <div
      className={cn(
        "group relative overflow-hidden rounded-md border bg-panel transition-colors",
        picked ? "border-accent" : "border-line hover:border-line-strong",
        selectMode && "cursor-crosshair",
      )}
      onMouseDown={(e) => {
        if (!selectMode) return;
        // 阻止文本选择，按住拖动才能连续划过多个卡片。
        e.preventDefault();
        onSelectStart();
      }}
      onMouseEnter={() => {
        if (selectMode) onSelectOver();
      }}
    >
      {/* 选中标记：卡片上始终给一个对号，不依赖悬浮或边框颜色。 */}
      {picked ? (
        <span className="pointer-events-none absolute left-1.5 top-1.5 z-20 flex h-4 w-4 items-center justify-center rounded-[4px] bg-accent text-white shadow-sm">
          <Check className="h-3 w-3" strokeWidth={3} />
        </span>
      ) : null}
      {/* 打标中：盖住整张卡片，等后台逐张回报后自动消失。 */}
      {labeling ? (
        <div className="absolute inset-0 z-10 flex items-center justify-center bg-panel/75">
          <Spinner className="h-5 w-5" />
        </div>
      ) : null}
      <button
        type="button"
        onClick={selectMode ? undefined : onPreview}
        title={selectMode ? undefined : "点击放大预览"}
        className={cn(
          "block w-full p-2 text-left",
          selectMode ? "cursor-crosshair" : "cursor-pointer",
        )}
      >
        <div className="flex h-[100px] items-center justify-center rounded-sm bg-inset">
          <img
            src={api.stickerImage(item.key, item.ext)}
            alt={label || "表情"}
            loading="lazy"
            className="max-h-[88px] max-w-full object-contain"
          />
        </div>
        <div className="mt-1.5 flex items-center gap-1.5">
          <Badge tone={meta.tone}>{meta.label}</Badge>
          <span className="ml-auto text-micro text-tertiary tnum">×{item.hits}</span>
        </div>
        <div className="mt-1 truncate text-small text-primary">{label || "（无标签）"}</div>
      </button>
      {/* 悬浮操作：按钮较多时允许换行，避免被卡片裁掉。 */}
      {/* 操作按钮不参与「划选」，否则点 AI 打标会顺手把它勾上。 */}
      <div
        className="absolute inset-x-1.5 top-1.5 flex flex-wrap justify-end gap-1 opacity-0 transition-opacity group-hover:opacity-100"
        onMouseDown={(e) => e.stopPropagation()}
      >
        <button
          type="button"
          onClick={onLabel}
          disabled={labeling}
          title="用视觉模型给这张表情单独打标"
          className="rounded-sm bg-accent/15 px-1.5 py-0.5 text-micro text-accent-hover hover:bg-accent/25 disabled:opacity-60"
        >
          {labeling ? "打标中" : "AI 打标"}
        </button>
        {item.status !== "ignored" ? (
          <button
            type="button"
            onClick={onIgnore}
            title="混进来的照片可以一键忽略"
            className="rounded-sm bg-elevated px-1.5 py-0.5 text-micro text-danger hover:bg-danger/10"
          >
            忽略
          </button>
        ) : null}
        <button
          type="button"
          onClick={onEdit}
          className="rounded-sm bg-elevated px-1.5 py-0.5 text-micro text-secondary hover:text-primary"
        >
          编辑
        </button>
        <a
          href={api.stickerDownloadURL(item.key)}
          download
          className="rounded-sm bg-elevated px-1.5 py-0.5 text-micro text-secondary hover:text-primary"
          title="下载这张表情"
        >
          下载
        </a>
      </div>
    </div>
  );
}

function EditDialog({
  item,
  onClose,
  onSaved,
}: {
  item: StickerItem;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [label, setLabel] = useState(item.label || item.aiLabel);
  const [tags, setTags] = useState((item.tags.length ? item.tags : item.aiTags).join("，"));
  const [saving, setSaving] = useState(false);
  // 编辑弹窗里点图片也要能放大看细节。
  const [zoom, setZoom] = useState(false);

  const save = async (status?: string) => {
    setSaving(true);
    await api.stickerUpdate(item.key, {
      label,
      tags: tags.split(/[，,]/).map((t) => t.trim()).filter(Boolean),
      status,
    });
    setSaving(false);
    onSaved();
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-6">
      <button type="button" aria-label="关闭" className="absolute inset-0" onClick={onClose} />
      <div className="relative z-10 w-[420px] rounded-lg border border-line bg-elevated p-4 shadow-overlay">
        <div className="flex items-center justify-between">
          <h2 className="text-subhead text-primary">编辑表情标注</h2>
          <button
            type="button"
            onClick={onClose}
            className="flex h-6 w-6 items-center justify-center rounded-sm text-tertiary hover:bg-panel hover:text-primary"
            aria-label="关闭"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <button
          type="button"
          onClick={() => setZoom(true)}
          title="点击放大预览"
          className="mt-3 flex h-[140px] w-full cursor-pointer items-center justify-center rounded-md bg-inset transition-colors hover:bg-panel"
        >
          <img
            src={api.stickerImage(item.key, item.ext)}
            alt="表情"
            className="max-h-[124px] max-w-full object-contain"
          />
        </button>

        {item.aiLabel ? (
          <div className="mt-2 text-micro text-tertiary">
            AI 建议：{item.aiLabel}
            {item.aiTags.length ? ` · ${item.aiTags.join(" / ")}` : ""}
            {item.aiConf ? ` · 置信 ${(item.aiConf * 100).toFixed(0)}%` : ""}
          </div>
        ) : null}

        <label className="mt-3 flex flex-col gap-1.5">
          <span className="text-small text-secondary">标签</span>
          <Input value={label} onChange={(e) => setLabel(e.target.value)} placeholder="例如：狗头保命" />
        </label>

        <label className="mt-3 flex flex-col gap-1.5">
          <span className="text-small text-secondary">分类标签（逗号分隔）</span>
          <Input
            value={tags}
            onChange={(e) => setTags(e.target.value)}
            placeholder="情绪-无奈，用途-嘲讽"
          />
        </label>

        <div className="mt-4 flex justify-end gap-2">
          <Button variant="danger" size="sm" onClick={() => save("ignored")} disabled={saving}>
            忽略这张
          </Button>
          <Button variant="secondary" size="sm" onClick={() => save("new")} disabled={saving}>
            存为待定
          </Button>
          <Button variant="primary" size="sm" onClick={() => save("reviewed")} disabled={saving}>
            {saving ? <Spinner className="h-3 w-3" /> : "确认标注"}
          </Button>
        </div>
      </div>
      {zoom ? <StickerZoom item={item} onClose={() => setZoom(false)} /> : null}
    </div>
  );
}

// StickerZoom 是表情大图预览：滚轮缩放、放大后可拖动平移、双击还原。
function StickerZoom({ item, onClose }: { item: StickerItem; onClose: () => void }) {
  const boxRef = useRef<HTMLDivElement | null>(null);
  const [scale, setScale] = useState(1);
  const [offset, setOffset] = useState({ x: 0, y: 0 });

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  // 缩放必须拦掉浏览器默认滚动，所以用原生监听器（React 的 onWheel 是 passive）。
  useEffect(() => {
    const el = boxRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      setScale((prev) => {
        const next = Math.min(6, Math.max(0.5, prev * (e.deltaY < 0 ? 1.15 : 1 / 1.15)));
        // 缩回原尺寸时把平移也归零，避免图片偏在角落。
        if (next <= 1) setOffset({ x: 0, y: 0 });
        return next;
      });
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, []);

  const reset = () => {
    setScale(1);
    setOffset({ x: 0, y: 0 });
  };

  // 只有放大之后才需要平移，小图拖动没有意义。
  const startPan = (e: ReactMouseEvent) => {
    if (scale <= 1) return;
    e.preventDefault();
    e.stopPropagation();
    const startX = e.clientX;
    const startY = e.clientY;
    const base = offset;
    const move = (ev: MouseEvent) => {
      setOffset({ x: base.x + ev.clientX - startX, y: base.y + ev.clientY - startY });
    };
    const up = () => {
      window.removeEventListener("mousemove", move);
      window.removeEventListener("mouseup", up);
    };
    window.addEventListener("mousemove", move);
    window.addEventListener("mouseup", up);
  };

  return (
    <div
      ref={boxRef}
      className="fixed inset-0 z-[60] flex select-none items-center justify-center overflow-hidden bg-black/75 p-8"
      onClick={onClose}
    >
      <img
        src={api.stickerImage(item.key, item.ext)}
        alt={item.label || item.aiLabel || "表情"}
        draggable={false}
        onMouseDown={startPan}
        onDoubleClick={(e) => {
          e.stopPropagation();
          reset();
        }}
        onClick={(e) => e.stopPropagation()}
        style={{
          transform: `translate(${offset.x}px, ${offset.y}px) scale(${scale})`,
          transition: "transform 80ms linear",
        }}
        className={cn(
          "relative z-10 max-h-[80vh] max-w-[80vw] object-contain",
          scale > 1 ? "cursor-grab active:cursor-grabbing" : "cursor-zoom-in",
        )}
      />
      <button
        type="button"
        onClick={onClose}
        aria-label="关闭"
        className="absolute right-4 top-4 z-20 flex h-8 w-8 items-center justify-center rounded-md bg-elevated text-secondary hover:text-primary"
      >
        <X className="h-4 w-4" />
      </button>
      <div className="pointer-events-none absolute bottom-4 left-1/2 z-10 -translate-x-1/2 text-micro text-tertiary">
        {item.label || item.aiLabel || "（无标签）"} · ×{item.hits}
        <span className="ml-2">
          {scale === 1 ? "滚轮缩放 · Esc 关闭" : `${Math.round(scale * 100)}% · 拖动平移 · 双击还原`}
        </span>
      </div>
    </div>
  );
}
