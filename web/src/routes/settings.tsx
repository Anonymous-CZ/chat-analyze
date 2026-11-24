import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, Plus, RefreshCw, Trash2, XCircle } from "lucide-react";
import { useState } from "react";
import { api } from "../lib/api";
import { formatCount, formatDateTime } from "../lib/format";
import { useApp } from "../lib/state";
import type { ModelView } from "../lib/types";
import { Badge, Button, EmptyState, Field, Input, Panel, Spinner } from "../components/ui";

const PRESETS = [
  { name: "DeepSeek", baseUrl: "https://api.deepseek.com/v1", model: "deepseek-chat", window: 64000 },
  { name: "Ollama（本地）", baseUrl: "http://127.0.0.1:11434/v1", model: "qwen2.5:7b", window: 32000 },
  { name: "Moonshot", baseUrl: "https://api.moonshot.cn/v1", model: "moonshot-v1-32k", window: 32000 },
  { name: "自定义", baseUrl: "", model: "", window: 32000 },
];

export function SettingsRoute() {
  const { source, account } = useApp();
  const qc = useQueryClient();
  const models = useQuery({ queryKey: ["models"], queryFn: api.models });
  const meta = useQuery({ queryKey: ["meta"], queryFn: api.meta, staleTime: Infinity });
  const accounts = useQuery({ queryKey: ["accounts"], queryFn: api.accounts });

  const [form, setForm] = useState({
    name: "",
    baseUrl: "",
    model: "",
    apiKey: "",
    contextWindow: 32000,
  });
  const [testing, setTesting] = useState<string>("");
  const [tested, setTested] = useState<Record<string, { ok: boolean; error?: string }>>({});

  const save = useMutation({
    mutationFn: () => api.saveModel(form),
    onSuccess: () => {
      setForm({ name: "", baseUrl: "", model: "", apiKey: "", contextWindow: 32000 });
      qc.invalidateQueries({ queryKey: ["models"] });
    },
  });

  const remove = useMutation({
    mutationFn: (id: string) => api.deleteModel(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["models"] }),
  });

  const syncIndex = useMutation({
    mutationFn: (rebuild: boolean) => api.sync(rebuild),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["accounts"] });
      qc.invalidateQueries({ queryKey: ["overview"] });
      qc.invalidateQueries({ queryKey: ["sessions"] });
    },
  });

  const test = async (m: ModelView) => {
    setTesting(m.id);
    const res = await api.testModel(m.id);
    setTested((prev) => ({ ...prev, [m.id]: res }));
    setTesting("");
  };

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

        {(models.data?.models.length ?? 0) === 0 ? (
          <EmptyState title="还没有配置模型" desc="添加一个服务后即可对会话发起 AI 分析。" />
        ) : (
          <ul className="divide-y divide-line">
            {models.data?.models.map((m) => (
              <li key={m.id} className="flex items-center gap-3 py-3">
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <span className="text-body text-primary">{m.name}</span>
                    {m.hasKey ? (
                      <Badge tone="success">已配置 Key</Badge>
                    ) : (
                      <Badge tone="warning">无 Key</Badge>
                    )}
                  </div>
                  <div className="truncate text-micro text-tertiary">
                    {m.baseUrl} · {m.model} · {formatCount(m.contextWindow)} 上下文
                  </div>
                </div>
                <div className="ml-auto flex items-center gap-2">
                  {tested[m.id] ? (
                    tested[m.id].ok ? (
                      <span className="flex items-center gap-1 text-micro text-success">
                        <CheckCircle2 className="h-3.5 w-3.5" /> 连通
                      </span>
                    ) : (
                      <span
                        className="flex max-w-[220px] items-center gap-1 truncate text-micro text-danger"
                        title={tested[m.id].error}
                      >
                        <XCircle className="h-3.5 w-3.5 shrink-0" />
                        {tested[m.id].error ?? "失败"}
                      </span>
                    )
                  ) : null}
                  <Button
                    variant="secondary"
                    size="sm"
                    onClick={() => test(m)}
                    disabled={testing === m.id}
                  >
                    {testing === m.id ? <Spinner className="h-3 w-3" /> : "测试"}
                  </Button>
                  <Button variant="danger" size="sm" onClick={() => remove.mutate(m.id)}>
                    <Trash2 className="h-3.5 w-3.5" />
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        )}

        <div className="mt-4 rounded-md border border-line bg-inset p-4">
          <div className="mb-3 flex flex-wrap gap-2">
            {PRESETS.map((p) => (
              <button
                key={p.name}
                type="button"
                onClick={() =>
                  setForm((f) => ({
                    ...f,
                    name: p.name,
                    baseUrl: p.baseUrl,
                    model: p.model,
                    contextWindow: p.window,
                  }))
                }
                className="rounded-md border border-line-strong px-2 py-1 text-micro text-secondary transition-colors hover:border-accent/60 hover:text-primary"
              >
                {p.name}
              </button>
            ))}
          </div>
          <div className="grid grid-cols-2 gap-3">
            <Field label="名称">
              <Input
                value={form.name}
                onChange={(e) => setForm({ ...form, name: e.target.value })}
                placeholder="例如 DeepSeek"
              />
            </Field>
            <Field label="模型名">
              <Input
                value={form.model}
                onChange={(e) => setForm({ ...form, model: e.target.value })}
                placeholder="deepseek-chat"
              />
            </Field>
            <Field label="BaseURL" hint="多数服务商需要带 /v1">
              <Input
                value={form.baseUrl}
                onChange={(e) => setForm({ ...form, baseUrl: e.target.value })}
                placeholder="https://api.deepseek.com/v1"
              />
            </Field>
            <Field label="API Key" hint="留空则保留原有 Key">
              <Input
                type="password"
                value={form.apiKey}
                onChange={(e) => setForm({ ...form, apiKey: e.target.value })}
                placeholder="sk-..."
              />
            </Field>
            <Field label="上下文窗口（token）">
              <Input
                type="number"
                value={form.contextWindow}
                onChange={(e) =>
                  setForm({ ...form, contextWindow: Number(e.target.value) || 32000 })
                }
              />
            </Field>
          </div>
          <div className="mt-3 flex justify-end">
            <Button variant="primary" size="sm" onClick={() => save.mutate()} disabled={save.isPending}>
              <Plus className="h-3.5 w-3.5" />
              添加模型
            </Button>
          </div>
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

        {(accounts.data?.accounts.length ?? 0) > 0 ? (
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
