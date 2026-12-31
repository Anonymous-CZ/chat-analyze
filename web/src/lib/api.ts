import type {
  AccountRef,
  ExportAccount,
  ExportEnv,
  ExportEvent,
  ExportSessionList,
  ExportSnapshot,
  ExportStartInput,
  GroupChange,
  GroupReport,
  Hit,
  ImportInput,
  ImportResult,
  Message,
  Meta,
  ModelView,
  Overview,
  Session,
  StickerItem,
  StickerJob,
  StickerStats,
  SyncStats,
  TranscodeEnv,
  TranscodeEvent,
  TranscodeSnapshot,
  TranscodeStartInput,
} from "./types";

// 所有请求都走同源（开发期由 vite proxy 转发到 127.0.0.1:8099），
// 因此不需要配置 baseURL，也不会触发跨域预检。

async function getJSON<T>(url: string, signal?: AbortSignal): Promise<T> {
  const resp = await fetch(url, { headers: { Accept: "application/json" }, signal });
  if (!resp.ok) {
    const text = await resp.text();
    console.error("请求失败", url, resp.status, text);
    throw new Error(errMessage(resp.status, text));
  }
  return (await resp.json()) as T;
}

function errMessage(status: number, body: string): string {
  // Go 侧统一返回 {"error": "..."}，这里尽量把可读信息透出去。
  const parsed = safeJSON(body);
  if (parsed && typeof parsed.error === "string") {
    return parsed.error;
  }
  return `请求失败（${status}）`;
}

function safeJSON(text: string): Record<string, unknown> | null {
  const t = text.trim();
  if (!t.startsWith("{")) return null;
  try {
    return JSON.parse(t) as Record<string, unknown>;
  } catch {
    return null;
  }
}

/** 后端要求确认的超大导入（HTTP 409 confirm_large）。 */
export class ImportConfirmError extends Error {
  readonly code = "confirm_large";
  readonly parsed: number;
  readonly bytes: number;

  constructor(parsed: number, bytes: number) {
    super("本次导入较大，请确认后继续");
    this.name = "ImportConfirmError";
    this.parsed = parsed;
    this.bytes = bytes;
  }
}

export interface SessionQuery {
  source?: string;
  account?: string;
  limit?: number;
  [key: string]: unknown;
}

export const api = {
  meta: () => getJSON<Meta>("/api/meta"),

  personas: () => getJSON<import("./persona").Card[]>("/api/personas"),
  accounts: () => getJSON<{ accounts: AccountRef[] }>("/api/accounts"),

  groupFilter: (source: string, account: string, details: boolean) =>
    getJSON<GroupReport>(`/api/group-filter?${qs({ source, account, details: details ? 1 : undefined })}`),

  changeGroupFilter: async (change: GroupChange) => {
    const res = await fetch("/api/group-filter", {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(change),
    });
    if (!res.ok) throw new Error(errMessage(res.status, await res.text()));
  },

  sessions: (q: SessionQuery = {}) =>
    getJSON<{ sessions: Session[]; count: number }>(`/api/sessions?${qs(q)}`),

  messages: (params: {
    source?: string;
    account?: string;
    session: string;
    before?: number;
    limit?: number;
    [key: string]: unknown;
    aroundId?: string;
  }, signal?: AbortSignal) => getJSON<{ messages: Message[]; count: number; session?: Session }>(`/api/messages?${qs(params)}`, signal),

  dayTargets: (params: Record<string, string | number | undefined>, date: string, signal: AbortSignal) =>
    getJSON<{ session: Session; id: string; messages: number }[]>(`/api/insights/day?${qs({ ...params, date })}`, signal),

  searchMembers: (source: string, account: string, session: string, signal: AbortSignal) =>
    getJSON<import("./type-stats").Identity[]>(`/api/search?${qs({ source, account, session, members: 1 })}`, signal),
  search: (params: {
    q: string;
    source?: string;
    account?: string;
    limit?: number;
    [key: string]: unknown;
    cursor?: string;
    from?: number;
    to?: number;
    kind?: string;
  }, signal?: AbortSignal) => getJSON<{ hits: Hit[]; count: number; total: number; nextCursor?: string }>(`/api/search?${qs(params)}`, signal),

  overview: (params: { source?: string; account?: string } = {}) =>
    getJSON<Overview>(`/api/overview?${qs(params)}`),

  footprint: (params: { source?: string; account?: string; timezone: string }, signal: AbortSignal) =>
    getJSON<import("./footprint").Footprint>(`/api/insights/footprint?${qs({ ...params, scope: "all" })}`, signal),

  footprintChanges: (params: { source?: string; account?: string; timezone: string }, signal: AbortSignal) =>
    getJSON<import("./footprint-changes").ChangeAccount[]>(`/api/insights/footprint/changes?${qs({ ...params, scope: "all" })}`, signal),

  footprintTime: (params: { source?: string; account?: string; timezone: string }, signal: AbortSignal) =>
    getJSON<import("./time-spent").TimeSpent>(`/api/insights/footprint/time?${qs({ ...params, scope: "all" })}`, signal),

  sync: (rebuild = false) =>
    fetch(`/api/sync${rebuild ? "?rebuild=1" : ""}`, { method: "POST" }).then(
      async (r) => {
        if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
        return r.json() as Promise<SyncStats>;
      },
    ),

  // 导入外部导出的聊天记录（zip / JSON / 文本），自动建索引。
  // 超过阈值时后端返回 409 confirm_large，这里抛出可识别的错误供页面二次确认。
  importText: async (input: ImportInput): Promise<ImportResult> => {
    const resp = await fetch("/api/import", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    });
    const body = await resp.text();
    if (!resp.ok) {
      const info = safeJSON(body);
      if (resp.status === 409 && info?.code === "confirm_large") {
        throw new ImportConfirmError(
          typeof info.parsed === "number" ? info.parsed : 0,
          typeof info.bytes === "number" ? info.bytes : 0,
        );
      }
      throw new Error(errMessage(resp.status, body));
    }
    return JSON.parse(body) as ImportResult;
  },

  models: () => getJSON<{ models: ModelView[] }>("/api/ai/models"),

  stickers: (status?: string, minHits?: number, maxHits?: number, source?: string) =>
    getJSON<{ items: StickerItem[]; stats: StickerStats; job: StickerJob }>(
      `/api/stickers?${qs({
        status: status && status !== "all" ? status : undefined,
        minHits: minHits && minHits > 0 ? minHits : undefined,
        maxHits: maxHits && maxHits > 0 ? maxHits : undefined,
        source: source && source !== "all" ? source : undefined,
      })}`,
    ),

  stickerImage: (key: string, ext: string) => `/api/stickers/${key}/image?v=${ext}`,

  stickerSync: () =>
    fetch("/api/stickers/sync", { method: "POST" }).then(async (r) => {
      if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
      return r.json() as Promise<StickerJob>;
    }),

  // 打标范围跟随页面筛选：状态 + 引用次数区间。
  // keys 非空时只处理手动勾选的表情；withContext 会把表情出现处的聊天记录一并送给模型。
  stickerClassify: (
    modelId: string,
    status?: string,
    minHits?: number,
    maxHits?: number,
    opts?: { keys?: string[]; withContext?: boolean; source?: string; model?: string },
  ) =>
    fetch("/api/stickers/classify", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        modelId,
        model: opts?.model,
        status,
        minHits,
        maxHits,
        source: opts?.source,
        keys: opts?.keys,
        withContext: opts?.withContext,
      }),
    }).then(async (r) => {
      if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
      return r.json() as Promise<StickerJob>;
    }),

  // 单张表情打标：悬浮到卡片上点「AI 打标」，同步等模型返回。
  stickerClassifyOne: (key: string, modelId: string, withContext = false, model = "") =>
    fetch(`/api/stickers/${encodeURIComponent(key)}/classify`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ modelId, model, withContext }),
    }).then(async (r) => {
      if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
      return r.json() as Promise<{ ok: boolean; item: StickerItem }>;
    }),

  // 关闭上一次任务留下的错误提示（错误存在服务端快照里，刷新不会消失）。
  stickerDismissJob: () =>
    fetch("/api/stickers/job/dismiss", { method: "POST" }).then(async (r) => {
      if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
      return r.json() as Promise<StickerJob>;
    }),

  stickerClear: () =>
    fetch("/api/stickers/clear", { method: "POST" }).then((r) => r.json()),

  // 单张下载直接交给浏览器，用 <a download> 触发更省事，这里只提供地址。
  stickerDownloadURL: (key: string) => `/api/stickers/${key}/download`,

  // 批量导出：zip 流式返回，前端转成 blob 触发下载。
  stickerExportZip: async (keys: string[]) => {
    const resp = await fetch("/api/stickers/export", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ keys }),
    });
    if (!resp.ok) {
      throw new Error(errMessage(resp.status, await resp.text()));
    }
    return resp.blob();
  },

  stickerBulk: (keys: string[], action: "accept" | "ignore" | "reset") =>
    fetch("/api/stickers/bulk", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ keys, action }),
    }).then((r) => r.json() as Promise<{ ok: boolean; count: number }>),

  stickerUpdate: (key: string, body: { label: string; tags: string[]; status?: string }) =>
    fetch(`/api/stickers/${key}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }).then((r) => r.json()),

  exportEnv: () => getJSON<ExportEnv>("/api/export/env"),

  exportAccounts: () =>
    getJSON<{ accounts: ExportAccount[]; count: number }>("/api/export/accounts"),

  /** 按会话导出：直接读归档列会话，避免索引过期 */
  exportSessions: (account: string) =>
    getJSON<ExportSessionList>(`/api/export/sessions?account=${encodeURIComponent(account)}`),

  exportStart: (input: ExportStartInput, expected: string) =>
    fetch(`/api/export/start?expected=${encodeURIComponent(expected)}`, {
      signal: AbortSignal.timeout(15000),
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    }).then(async (r) => {
      if (!r.ok) {
        const body = await r.text();
        throw new Error(errMessage(r.status, body));
      }
      return r.json() as Promise<ExportSnapshot>;
    }),

  exportEvents: (since: number, jobId: string, signal: AbortSignal) =>
    getJSON<{ events: ExportEvent[]; snapshot: ExportSnapshot }>(
      `/api/export/events?since=${since}&jobId=${encodeURIComponent(jobId)}`, signal,
    ),

  exportSpeed: async (jobId: string, speedRevision: number, speed: NonNullable<ExportStartInput["speed"]>) => {
    const query = new URLSearchParams({ jobId, speedRevision: String(speedRevision), speed });
    const r = await fetch(`/api/export/speed?${query}`, { method: "POST", signal: AbortSignal.timeout(15000) });
    if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
  },

  exportControl: async (action: "pause" | "resume" | "cancel", jobId: string, revision: number) => {
    const r = await fetch(`/api/export/${action}?jobId=${encodeURIComponent(jobId)}&revision=${revision}`, {
      method: "POST", signal: AbortSignal.timeout(15000),
    });
    if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
  },

  exportElevate: () =>
    fetch("/api/export/elevate", { method: "POST" }).then(async (r) => {
      if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
      return r.json() as Promise<{ ok: boolean; already?: boolean }>;
    }),

  transcodeEnv: () => getJSON<TranscodeEnv>("/api/transcode/env"),

  /** 修改缓存位置；传空串恢复默认（数据根旁的 media-cache） */
  transcodeSetCache: (dir: string) =>
    fetch("/api/transcode/cache", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ dir }),
    }).then(async (r) => {
      if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
      return r.json() as Promise<TranscodeEnv>;
    }),

  transcodeStart: (input: TranscodeStartInput) =>
    fetch("/api/transcode/start", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    }).then(async (r) => {
      if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
      return r.json() as Promise<TranscodeSnapshot>;
    }),

  transcodeEvents: (since: number) =>
    getJSON<{ events: TranscodeEvent[]; snapshot: TranscodeSnapshot }>(
      `/api/transcode/events?since=${since}`,
    ),

  transcodeCancel: () =>
    fetch("/api/transcode/cancel", { method: "POST" }).then((r) => r.json()),

  saveModel: (input: Record<string, unknown>, id?: string) =>
    fetch(id ? `/api/ai/models/${id}` : "/api/ai/models", {
      method: id ? "PUT" : "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    }).then(async (r) => {
      if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
      return r.json() as Promise<ModelView>;
    }),

  deleteModel: (id: string) =>
    fetch(`/api/ai/models/${id}`, { method: "DELETE" }).then(async (r) => {
      if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
      return r.json() as Promise<{ ok: boolean }>;
    }),

  testModel: (id: string) =>
    fetch(`/api/ai/models/${id}/test`, { method: "POST" }).then(
      (r) => r.json() as Promise<{ ok: boolean; error?: string }>,
    ),

  // 让服务商自己报模型清单（OpenAI 兼容 GET /models）。
  // 编辑已有模型时可以不传 apiKey，后端会用已保存的那把。
  discoverModels: (baseUrl: string, apiKey: string, modelId = "") =>
    fetch("/api/ai/discover", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ baseUrl, apiKey, modelId }),
    }).then(async (r) => {
      if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
      return r.json() as Promise<{ ok: boolean; models?: string[]; message?: string }>;
    }),

  // 探测函数调用能力：决定「深度检索」能否对该模型开启。
  probeTools: (id: string) =>
    fetch(`/api/ai/models/${id}/probe`, { method: "POST" }).then(async (r) => {
      if (!r.ok) throw new Error(errMessage(r.status, await r.text()));
      return r.json() as Promise<{
        ok: boolean;
        probe: { verdict: "yes" | "no" | "unknown"; detail: string; latency: string };
      }>;
    }),
};

// mediaURL 拼出归档内媒体的访问地址。
// 归档路径本身已由后端校验，这里只负责把反斜杠统一成正斜杠。
export function mediaURL(source: string, account: string, rel: string): string {
  const clean = rel.replace(/\\/g, "/").replace(/^\/+/, "");
  return `/media/${encodeURIComponent(source)}/${encodeURIComponent(account)}/${clean}`;
}

function qs(params: Record<string, unknown>): string {
  const sp = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null || v === "") continue;
    sp.set(k, String(v));
  }
  return sp.toString();
}
