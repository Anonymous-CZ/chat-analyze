import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, Pencil, Plus, RefreshCw, Trash2, XCircle } from "lucide-react";
import { useState } from "react";
import { api } from "../lib/api";
import { formatDateTime } from "../lib/format";
import { providerPresets, reasoningOptions } from "../lib/presets";
import { useApp } from "../lib/state";
import type { ModelView } from "../lib/types";
import { Badge, Button, EmptyState, Field, Input, Panel, Select, Spinner } from "../components/ui";
import { MediaCachePanel } from "../components/media-cache-panel";

interface FormState {
  id: string;
  name: string;
  baseUrl: string;
  model: string;
  apiKey: string;
  /** 字符串便于输入框留空；提交时 0 表示未知 */
  contextWindow: string;
  reasoning: string;
  /** 每分钟请求上限，空 = 不限 */
  rpm: string;
}

const emptyForm: FormState = {
  id: "",
  name: "",
  baseUrl: "",
  model: "",
  apiKey: "",
  contextWindow: "",
  reasoning: "",
  rpm: "",
};

interface Note {
  tone: "success" | "danger";
  text: string;
}

interface RowNote {
  ok: boolean;
  text: string;
}

export function SettingsRoute() {
  const { source, account } = useApp();
  const qc = useQueryClient();
  const models = useQuery({ queryKey: ["models"], queryFn: api.models });
  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: Infinity });
  const accounts = useQuery({ queryKey: ["accounts"], queryFn: api.accounts });

  const [form, setForm] = useState<FormState>(emptyForm);
  const [presetLabel, setPresetLabel] = useState("");
  const [modelOptions, setModelOptions] = useState<string[]>([]);
  // 默认手填；拉到清单或选预设后切成下拉，用户仍可切回手填。
  const [customMode, setCustomMode] = useState(true);
  const [discovering, setDiscovering] = useState(false);
  const [note, setNote] = useState<Note | null>(null);
  const [testing, setTesting] = useState("");
  const [tested, setTested] = useState<Record<string, RowNote>>({});
  const [probing, setProbing] = useState("");
  const [probed, setProbed] = useState<Record<string, RowNote>>({});

  const preset = providerPresets.find((p) => p.label === presetLabel);
  const editing = (models.data?.models ?? []).find((m) => m.id === form.id);

  const resetForm = () => {
    setForm(emptyForm);
    setPresetLabel("");
    setModelOptions([]);
    setCustomMode(true);
  };

  const save = useMutation({
    mutationFn: () =>
      api.saveModel(
        {
          name: form.name,
          baseUrl: form.baseUrl,
          model: form.model,
          apiKey: form.apiKey,
          contextWindow: Number(form.contextWindow) || 0,
          reasoning: form.reasoning,
          rpm: Number(form.rpm) || 0,
        },
        form.id || undefined,
      ),
    onSuccess: () => {
      resetForm();
      setNote({ tone: "success", text: "已保存，建议点该行的「测试」确认可用" });
      qc.invalidateQueries({ queryKey: ["models"] });
    },
    onError: (e) => setNote({ tone: "danger", text: errText(e) }),
  });

  const remove = useMutation({
    mutationFn: (id: string) => api.deleteModel(id),
    onSuccess: (_data, id) => {
      if (form.id === id) resetForm();
      setNote({ tone: "success", text: "已删除" });
      qc.invalidateQueries({ queryKey: ["models"] });
    },
    onError: (e) => setNote({ tone: "danger", text: errText(e) }),
  });

  const syncIndex = useMutation({
    mutationFn: (rebuild: boolean) => api.sync(rebuild),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["accounts"] });
      qc.invalidateQueries({ queryKey: ["overview"] });
      qc.invalidateQueries({ queryKey: ["sessions"] });
    },
  });

  const applyPreset = (label: string) => {
    setPresetLabel(label);
    const p = providerPresets.find((x) => x.label === label);
    if (!p) return;
    setForm((f) => ({
      ...f,
      name: f.name || p.label,
      baseUrl: p.baseUrl,
      model: p.model,
      contextWindow: p.contextWindow ? String(p.contextWindow) : "",
      reasoning: "",
    }));
    setModelOptions(p.models);
    setCustomMode(false);
    setNote(null);
  };

  // 让服务商自己报模型清单；失败就退回手填，不阻塞流程。
  const discover = async () => {
    if (!form.baseUrl.trim()) {
      setNote({ tone: "danger", text: "请先填接口地址" });
      return;
    }
    // 编辑态没重输 Key 时，后端会用已保存的那把。
    if (!form.apiKey.trim() && !form.id) {
      setNote({ tone: "danger", text: "请先填 API Key 再拉取列表" });
      return;
    }
    setDiscovering(true);
    setNote(null);
    try {
      const r = await api.discoverModels(form.baseUrl.trim(), form.apiKey.trim(), form.id);
      if (r.ok && r.models?.length) {
        setModelOptions(r.models);
        setCustomMode(false);
        setNote({
          tone: "success",
          text: `已从服务商获取 ${r.models.length} 个模型，可从下拉里挑，也可以切回手动输入`,
        });
      } else {
        setNote({ tone: "danger", text: r.message || "服务商没有返回模型清单，请手动填写模型名" });
      }
    } catch (e) {
      setNote({ tone: "danger", text: errText(e) });
    } finally {
      setDiscovering(false);
    }
  };

  const test = async (m: ModelView) => {
    setTesting(m.id);
    try {
      const res = await api.testModel(m.id);
      setTested((prev) => ({
        ...prev,
        [m.id]: { ok: res.ok, text: res.ok ? "连通" : res.error ?? "失败" },
      }));
    } catch (e) {
      setTested((prev) => ({ ...prev, [m.id]: { ok: false, text: errText(e) } }));
    } finally {
      setTesting("");
    }
  };

  // 探测 function calling 能力：决定「深度检索」能不能对当前模型开放。
  const probeTools = async (m: ModelView) => {
    setProbing(m.id);
    setProbed((prev) => ({ ...prev, [m.id]: { ok: true, text: "探测中…（会发一次最小请求）" } }));
    try {
      const r = await api.probeTools(m.id);
      const v = r.probe.verdict;
      setProbed((prev) => ({
        ...prev,
        [m.id]: {
          ok: v === "yes",
          text: `${v === "yes" ? "支持工具调用" : v === "no" ? "不支持工具调用" : "未得出结论"}：${r.probe.detail}（${r.probe.latency}）`,
        },
      }));
      qc.invalidateQueries({ queryKey: ["models"] });
    } catch (e) {
      setProbed((prev) => ({ ...prev, [m.id]: { ok: false, text: errText(e) } }));
    } finally {
      setProbing("");
    }
  };

  const edit = (m: ModelView) => {
    setForm({
      id: m.id,
      name: m.name,
      baseUrl: m.baseUrl,
      model: m.model,
      apiKey: "",
      contextWindow: m.contextWindow ? String(m.contextWindow) : "",
      reasoning: m.reasoning ?? "",
      rpm: m.rpm ? String(m.rpm) : "",
    });
    setPresetLabel("");
    setModelOptions([]);
    setCustomMode(true);
    setNote(null);
  };

  const canSave = form.baseUrl.trim() !== "" && form.model.trim() !== "";
  const hasOptions = modelOptions.length > 0;

  return (
    <div className="mx-auto max-w-[900px] px-6 py-6">
      <h1 className="text-display text-primary">设置</h1>
      <p className="mt-1 text-small text-secondary">
        模型配置与索引状态。API Key 使用 Windows DPAPI 加密后保存在本机。
      </p>

      <Panel className="mt-6 p-5">
        <div className="mb-4 flex items-center justify-between">
          <h2 className="text-subhead text-primary">模型</h2>
          <span className="text-micro text-tertiary">任意 OpenAI 兼容服务</span>
        </div>

        {(models.data?.models?.length ?? 0) === 0 ? (
          <EmptyState title="还没有配置模型" desc="添加一个服务后即可对会话发起 AI 分析。" />
        ) : (
          <ul className="divide-y divide-line">
            {models.data?.models.map((m) => (
              <li key={m.id} className="flex items-start gap-3 py-3">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-body text-primary">{m.name}</span>
                    {m.hasKey ? (
                      <Badge tone="success">已配置 Key</Badge>
                    ) : (
                      <Badge tone="warning">无 Key</Badge>
                    )}
                    <ToolsBadge value={m.supportsTools} />
                  </div>
                  <div className="truncate text-micro text-tertiary" title={`${m.model} · ${m.baseUrl}`}>
                    {m.model} · {m.baseUrl}
                    {m.keyHint ? ` · ${m.keyHint}` : ""}
                    {m.contextWindow > 0 ? ` · ${formatWindow(m.contextWindow)}` : ""}
                    {m.reasoning ? ` · 思考:${m.reasoning}` : ""}
                    {m.rpm ? ` · ${m.rpm} RPM` : ""}
                  </div>
                  {tested[m.id] ? (
                    <div
                      className={
                        tested[m.id].ok
                          ? "mt-1 flex items-center gap-1 text-micro text-success"
                          : "mt-1 flex items-center gap-1 text-micro text-danger"
                      }
                      title={tested[m.id].text}
                    >
                      {tested[m.id].ok ? (
                        <CheckCircle2 className="h-3.5 w-3.5 shrink-0" />
                      ) : (
                        <XCircle className="h-3.5 w-3.5 shrink-0" />
                      )}
                      <span className="truncate">{tested[m.id].text}</span>
                    </div>
                  ) : null}
                  {probed[m.id] ? (
                    <div
                      className={
                        probed[m.id].ok
                          ? "mt-1 flex items-center gap-1 text-micro text-success"
                          : "mt-1 flex items-center gap-1 text-micro text-danger"
                      }
                      title={probed[m.id].text}
                    >
                      <span className="truncate">{probed[m.id].text}</span>
                    </div>
                  ) : null}
                </div>
                <div className="ml-auto flex shrink-0 items-center gap-1">
                  <Button variant="secondary" size="sm" onClick={() => test(m)} disabled={testing === m.id}>
                    {testing === m.id ? <Spinner className="h-3 w-3" /> : "测试"}
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => probeTools(m)}
                    disabled={probing === m.id}
                    title="发一次最小请求，判断该模型是否支持 function calling（决定深度检索能否开启）"
                  >
                    {probing === m.id ? "探测中…" : "探测工具"}
                  </Button>
                  <Button variant="ghost" size="sm" onClick={() => edit(m)} title="编辑">
                    <Pencil className="h-3.5 w-3.5" />
                  </Button>
                  <Button variant="danger" size="sm" onClick={() => remove.mutate(m.id)} title="删除">
                    <Trash2 className="h-3.5 w-3.5" />
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        )}

        <div className="mt-4 rounded-md border border-line bg-inset p-4">
          <div className="mb-3 flex items-center justify-between">
            <h3 className="text-small text-secondary">
              {form.id ? `编辑模型：${editing?.name ?? form.name}` : "添加模型"}
            </h3>
            {form.id ? (
              <Button variant="ghost" size="sm" onClick={resetForm}>
                取消
              </Button>
            ) : null}
          </div>

          {!form.id ? (
            <div className="mb-3">
              <Field label="预设" hint="选择常见服务按官方文档预填，之后仍可自由修改">
                <Select value={presetLabel} onChange={(e) => applyPreset(e.target.value)}>
                  <option value="">自定义</option>
                  {providerPresets.map((p) => (
                    <option key={p.label} value={p.label}>
                      {p.label}
                    </option>
                  ))}
                </Select>
              </Field>
            </div>
          ) : null}

          <div className="grid grid-cols-2 gap-3">
            <Field label="名称">
              <Input
                value={form.name}
                onChange={(e) => setForm({ ...form, name: e.target.value })}
                placeholder="例如 DeepSeek"
              />
            </Field>
            <Field label="接口地址" hint="多数服务商需要带 /v1，漏写协议会自动补 https">
              <Input
                value={form.baseUrl}
                onChange={(e) => setForm({ ...form, baseUrl: e.target.value })}
                placeholder="https://api.deepseek.com"
              />
            </Field>
            <Field label="模型名" hint="可直接输入，或点右侧拉取服务商列表">
              <div className="flex min-w-0 gap-2">
                {!customMode && hasOptions ? (
                  <Select
                    value={form.model && modelOptions.includes(form.model) ? form.model : form.model ? "__current__" : ""}
                    onChange={(e) => {
                      if (e.target.value === "__custom__") {
                        setCustomMode(true);
                        return;
                      }
                      if (e.target.value !== "__current__") setForm({ ...form, model: e.target.value });
                    }}
                  >
                    <option value="">请选择模型…</option>
                    {form.model && !modelOptions.includes(form.model) ? (
                      <option value="__current__">{form.model}（当前）</option>
                    ) : null}
                    {modelOptions.map((m) => (
                      <option key={m} value={m}>
                        {m}
                      </option>
                    ))}
                    <option value="__custom__">手动输入…</option>
                  </Select>
                ) : (
                  <Input
                    list="ai-model-options"
                    value={form.model}
                    onChange={(e) => setForm({ ...form, model: e.target.value })}
                    placeholder="deepseek-flash"
                  />
                )}
                <Button
                  variant="secondary"
                  size="md"
                  className="shrink-0"
                  onClick={discover}
                  disabled={discovering}
                >
                  {discovering ? "拉取中…" : hasOptions ? "重新拉取" : "拉取列表"}
                </Button>
              </div>
            </Field>
            <Field label="上下文窗口（token）" hint="不确定可留空，按默认预算处理">
              <Input
                inputMode="numeric"
                value={form.contextWindow}
                onChange={(e) =>
                  setForm({ ...form, contextWindow: e.target.value.replace(/[^\d]/g, "") })
                }
                placeholder="128000"
              />
            </Field>
            <Field label="请求频率（RPM）" hint="每分钟最多发几次请求；留空或 0 表示不限">
              <Input
                inputMode="numeric"
                value={form.rpm}
                onChange={(e) => setForm({ ...form, rpm: e.target.value.replace(/[^\d]/g, "") })}
                placeholder="例如 20"
              />
            </Field>
            <Field label="思考强度" hint="仅对支持 reasoning_effort 的服务商生效">
              <Select
                value={form.reasoning}
                onChange={(e) => setForm({ ...form, reasoning: e.target.value })}
              >
                {reasoningOptions.map((o) => (
                  <option key={o.key} value={o.key}>
                    {o.label}
                  </option>
                ))}
              </Select>
            </Field>
            <Field
              label="API Key"
              hint={
                form.id
                  ? "留空表示不修改"
                  : "留空则视为无需鉴权（本地 Ollama / LM Studio）"
              }
            >
              <Input
                type="password"
                value={form.apiKey}
                onChange={(e) => setForm({ ...form, apiKey: e.target.value })}
                placeholder={
                  form.id ? `留空保持不变（${editing?.keyHint || "已保存"}）` : "sk-..."
                }
              />
            </Field>
          </div>

          <datalist id="ai-model-options">
            {modelOptions.map((m) => (
              <option key={m} value={m} />
            ))}
          </datalist>

          <div className="mt-3 flex justify-end">
            <Button
              variant="primary"
              size="sm"
              onClick={() => save.mutate()}
              disabled={save.isPending || !canSave}
            >
              {form.id ? null : <Plus className="h-3.5 w-3.5" />}
              {save.isPending ? "保存中…" : form.id ? "保存修改" : "添加模型"}
            </Button>
          </div>

          {note ? (
            <p
              className={
                note.tone === "success"
                  ? "mt-3 text-micro text-success"
                  : "mt-3 text-micro text-danger"
              }
            >
              {note.text}
            </p>
          ) : null}

          {preset ? (
            <p className="mt-3 text-micro text-tertiary">
              {preset.note}{" "}
              <a
                href={preset.doc}
                target="_blank"
                rel="noreferrer"
                className="text-info hover:underline"
              >
                官方文档
              </a>
            </p>
          ) : null}
        </div>
      </Panel>

      <Panel className="mt-4 p-5">
        <div className="mb-3 flex items-center justify-between">
          <h2 className="text-subhead text-primary">索引</h2>
          <div className="flex gap-2">
            <Button variant="secondary" size="sm" onClick={() => syncIndex.mutate(false)}>
              <RefreshCw
                className={syncIndex.isPending ? "h-3.5 w-3.5 animate-spin" : "h-3.5 w-3.5"}
              />
              重新扫描
            </Button>
            <Button variant="secondary" size="sm" onClick={() => syncIndex.mutate(true)}>
              强制重建
            </Button>
          </div>
        </div>

        <dl className="grid grid-cols-2 gap-x-6 gap-y-2 text-small">
          <Row label="数据根目录" value={meta.data?.info.dataRoot ?? "—"} />
          <Row label="索引文件" value={meta.data?.info.indexPath ?? "—"} />
          <Row label="归档格式版本" value={`v${meta.data?.schema ?? 1}`} />
          <Row
            label="程序版本"
            value={`${meta.data?.info.version ?? "dev"} · ${meta.data?.info.buildTime ?? ""}`}
          />
          <Row label="ffmpeg" value={meta.data?.info.ffmpegOk ? "可用" : "未找到"} />
          <Row
            label="最近同步"
            value={
              syncIndex.data
                ? `${syncIndex.data.messages} 条 / ${syncIndex.data.archives} 个归档（${syncIndex.data.elapsedMs}ms）`
                : "—"
            }
          />
        </dl>

        {(accounts.data?.accounts?.length ?? 0) > 0 ? (
          <ul className="mt-4 space-y-1">
            {accounts.data?.accounts.map((a) => (
              <li
                key={`${a.source}-${a.account}`}
                className="flex items-center gap-2 rounded-md bg-inset px-3 py-2 text-small"
              >
                <span
                  className={
                    a.source === "dingtalk"
                      ? "h-1.5 w-1.5 rounded-full bg-info"
                      : "h-1.5 w-1.5 rounded-full bg-success"
                  }
                />
                <span className="text-primary">{a.account}</span>
                <span className="text-tertiary">
                  {a.source === "dingtalk" ? "钉钉" : "微信"} · {a.sessions} 个会话
                </span>
                <span className="ml-auto text-micro text-tertiary">{formatDateTime(a.lastAt)}</span>
              </li>
            ))}
          </ul>
        ) : null}
      </Panel>

      <MediaCachePanel />

      <p className="mt-4 text-micro text-tertiary">
        当前筛选：{source || "融合"} / {account || "全部账号"}。分析时聊天内容会发送到你配置的模型服务，请自行评估隐私风险。
      </p>
    </div>
  );
}

function Row({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex min-w-0 items-baseline gap-2">
      <dt className="shrink-0 text-tertiary">{label}</dt>
      <dd className="truncate text-secondary" title={value}>
        {value}
      </dd>
    </div>
  );
}

function ToolsBadge({ value }: { value?: ModelView["supportsTools"] }) {
  if (value === "yes") return <Badge tone="success">工具✓</Badge>;
  if (value === "no") return <Badge tone="danger">工具✗</Badge>;
  return <Badge>工具未探测</Badge>;
}

function formatWindow(tokens: number): string {
  if (tokens >= 1000) return `${Math.round(tokens / 1000)}K 上下文`;
  return `${tokens} 上下文`;
}

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
