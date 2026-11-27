import { useQuery } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { useMemo, useState } from "react";
import { api } from "../lib/api";
import { formatDateTime } from "../lib/format";
import { cn } from "../lib/utils";
import type { ExportSession } from "../lib/types";
import { Badge, Button, Input, Spinner } from "./ui";

// SessionPicker 是「按会话导出」的清单：直接读归档，所以未导出过的账号
// 会明确提示先完整导出一次，而不是给一个空列表。
export function SessionPicker({
  account,
  value,
  onChange,
  disabled,
}: {
  account: string;
  value: string[];
  onChange: (ids: string[]) => void;
  disabled: boolean;
}) {
  const [keyword, setKeyword] = useState("");
  const q = useQuery({
    queryKey: ["export-sessions", account],
    queryFn: () => api.exportSessions(account),
    enabled: Boolean(account),
    staleTime: 30_000,
  });

  const all = q.data?.sessions ?? [];
  const list = useMemo(() => {
    const k = keyword.trim().toLowerCase();
    if (!k) return all;
    return all.filter((s) =>
      `${s.name} ${s.remark ?? ""} ${s.id}`.toLowerCase().includes(k),
    );
  }, [all, keyword]);

  const chosen = useMemo(() => new Set(value), [value]);
  const chosenMessages = all
    .filter((s) => chosen.has(s.id))
    .reduce((sum, s) => sum + s.messages, 0);

  const toggle = (id: string) => {
    if (disabled) return;
    const next = new Set(chosen);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    onChange([...next]);
  };

  if (!account) {
    return (
      <div className="rounded-md border border-line bg-inset px-3 py-6 text-center text-small text-tertiary">
        先在上面选一个账号，再挑选要导出的会话。
      </div>
    );
  }

  if (q.isLoading) {
    return (
      <div className="flex h-20 items-center justify-center">
        <Spinner />
      </div>
    );
  }

  if (q.data?.needsExport) {
    return (
      <div className="rounded-md border border-warning/30 bg-warning/10 px-3 py-3 text-small">
        <div className="text-warning">这个账号还没有归档</div>
        <div className="mt-0.5 text-secondary">
          会话清单来自归档，请先切回「整账号导出」完整导出一次，之后就能只挑部分会话。
        </div>
      </div>
    );
  }

  if (all.length === 0) {
    return (
      <div className="rounded-md border border-line bg-inset px-3 py-6 text-center text-small text-tertiary">
        归档里没有会话。换一个账号，或先完整导出。
      </div>
    );
  }

  return (
    <div className="rounded-md border border-line bg-inset">
      <div className="flex flex-wrap items-center gap-2 border-b border-line px-3 py-2">
        <div className="relative min-w-[160px] flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-tertiary" />
          <Input
            className="pl-8"
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            placeholder="搜索会话名 / 备注 / ID"
            disabled={disabled}
          />
        </div>
        <span className="text-micro text-tertiary tnum">
          已选 {value.length} 个 · 约 {chosenMessages} 条消息
        </span>
        <Button
          variant="ghost"
          size="sm"
          disabled={disabled || list.length === 0}
          onClick={() => onChange(mergeUnique(value, list.map((s) => s.id)))}
        >
          全选
        </Button>
        <Button variant="ghost" size="sm" disabled={disabled || value.length === 0} onClick={() => onChange([])}>
          清空
        </Button>
      </div>

      <ul className="max-h-[280px] divide-y divide-line overflow-y-auto">
        {list.length === 0 ? (
          <li className="px-3 py-6 text-center text-small text-tertiary">没有匹配的会话</li>
        ) : (
          list.map((s) => (
            <SessionRow
              key={s.id}
              session={s}
              checked={chosen.has(s.id)}
              disabled={disabled}
              onToggle={() => toggle(s.id)}
            />
          ))
        )}
      </ul>
    </div>
  );
}

function SessionRow({
  session,
  checked,
  disabled,
  onToggle,
}: {
  session: ExportSession;
  checked: boolean;
  disabled: boolean;
  onToggle: () => void;
}) {
  return (
    <li>
      <label
        className={cn(
          "flex cursor-pointer items-center gap-3 px-3 py-2 transition-colors duration-150 ease-calm",
          checked ? "bg-accent/8" : "hover:bg-elevated",
          disabled && "cursor-not-allowed opacity-50",
        )}
      >
        <input
          type="checkbox"
          checked={checked}
          disabled={disabled}
          onChange={onToggle}
          className="h-3.5 w-3.5 shrink-0 cursor-pointer accent-[#6366F1] disabled:cursor-not-allowed"
        />
        <span className="min-w-0 flex-1">
          <span className="flex items-center gap-2">
            <span className="truncate text-small text-primary">{session.remark || session.name}</span>
            {session.type === "group" ? <Badge tone="info">群聊</Badge> : null}
          </span>
          <span className="block truncate text-micro text-tertiary">
            {session.remark && session.name ? `${session.name} · ` : ""}
            {session.lastAt ? formatDateTime(session.lastAt) : "无消息"}
          </span>
        </span>
        <span className="shrink-0 text-micro text-tertiary tnum">{session.messages} 条</span>
      </label>
    </li>
  );
}

function mergeUnique(a: string[], b: string[]): string[] {
  return [...new Set([...a, ...b])];
}
