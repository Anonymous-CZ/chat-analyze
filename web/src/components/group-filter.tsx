import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import { X } from "lucide-react";
import { api } from "../lib/api";
import { groupBadge, groupCounts, selectGroups, type GroupTab } from "../lib/group-filter";
import { sourceLabel } from "../lib/format";
import { useApp } from "../lib/state";
import type { GroupItem, GroupReport } from "../lib/types";
import { Button, Input, Spinner } from "./ui";

export function useGroupReport(details: boolean) {
  const { source, account } = useApp();
  return useQuery({
    queryKey: ["group-filter", source, account, details],
    queryFn: () => api.groupFilter(source, account, details),
    staleTime: 30_000,
  });
}

function useGroupChange() {
  const qc = useQueryClient();
  const { current, setCurrent } = useApp();
  return useMutation({
    mutationFn: api.changeGroupFilter,
    retry: false,
    onSuccess: async (_, change) => {
      const keys = ["group-filter", "overview", "insights", "journey", "relationship"];
      if (change.action !== "include") keys.push("sessions", "messages", "search");
      await qc.invalidateQueries({ predicate: q => keys.includes(String(q.queryKey[0])) });
      if (current && "id" in change && current.id === change.id &&
          current.source === change.source && current.account === change.account && change.action === "hide") {
        setCurrent(null);
      }
    },
  });
}

function ScopeToggle({ data, change }: { data: GroupReport; change: ReturnType<typeof useGroupChange> }) {
  return (
    <label className="inline-flex cursor-pointer items-center gap-2 text-small text-primary">
      <input type="checkbox" checked={change.isPending && change.variables.action === "include" ? change.variables.enabled : data.include} disabled={change.isPending}
        onChange={e => change.mutate({ action: "include", enabled: e.target.checked })} />
      全局统计包含隐藏群
    </label>
  );
}

export function GroupScope() {
  const q = useGroupReport(false);
  const change = useGroupChange();
  if (q.isError) return <button className="text-small text-danger" onClick={() => q.refetch()}>统计口径读取失败，重试</button>;
  if (!q.data?.total) return null;
  return (
    <div className="my-2 flex flex-wrap items-center justify-between gap-2 rounded-md border border-line bg-panel px-3 py-2 text-micro text-secondary">
      <span>当前来源与账号 · 全时段 · {groupCounts(q.data, true)} · {q.data.include ? "已包含" : "已排除"} {q.data.hidden} 个隐藏群</span>
      <ScopeToggle data={q.data} change={change} />
      {change.error && <span role="alert" className="text-danger">{change.error.message}</span>}
    </div>
  );
}

const tabs = [["all", "全部群聊"], ["hidden", "已隐藏"], ["keep", "白名单"]] as const;
const pageSize = 30;

export function GroupManager({ report, close }: { report: ReturnType<typeof useGroupReport>; close: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const { setCurrent } = useApp();
  const [tab, setTab] = useState<GroupTab>("all");
  const [query, setQuery] = useState("");
  const [limit, setLimit] = useState(pageSize);
  const change = useGroupChange();
  const { data } = report;
  const groups = useMemo(() => selectGroups(data?.groups ?? [], tab, query), [data, tab, query]);
  useEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);
  const decide = (g: GroupItem, action: GroupItem["choice"]) => {
    const { source, account, id } = g.session;
    change.mutate({ source, account, id, action });
  };
  return (
    <dialog ref={dialog} onCancel={close} aria-label="智能筛群"
      className="m-auto max-h-[88vh] w-[min(46rem,95vw)] rounded-lg border border-line bg-base text-primary shadow-overlay backdrop:bg-black/40">
      <header className="sticky top-0 z-10 flex items-center justify-between border-b border-line bg-panel px-4 py-3">
        <h2 className="text-subhead">智能筛群 <span className="ml-2 text-micro text-secondary">本地规则 · 仅群聊</span></h2>
        <Button size="sm" variant="ghost" aria-label="关闭智能筛群" onClick={close}><X size={16} /></Button>
      </header>
      {report.isError ? <Button onClick={() => report.refetch()}>读取失败，重试</Button> : !data ?
        <div className="p-6"><Spinner /></div> :
        <div className="space-y-3 p-3 sm:p-4">
          <div className="space-y-2 rounded-lg border border-line bg-panel p-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label className="inline-flex cursor-pointer items-center gap-2 text-small">
                <input type="checkbox" checked={change.isPending && change.variables.action === "automatic" ? change.variables.enabled : data.automatic} disabled={change.isPending}
                  onChange={e => change.mutate({ action: "automatic", enabled: e.target.checked })} />
                自动隐藏高置信广告群
              </label>
              <ScopeToggle data={data} change={change} />
            </div>
            <p className="text-small text-accent">列表筛选前后 · {groupCounts(data, false)}</p>
            <p className="text-micro leading-relaxed text-secondary">
              数量按当前来源与账号、全时段、同名合并前计算。两项开关适用于所有账号。白名单和手动隐藏始终优先。
              统计开关影响概览、全局分析和足迹，不影响全局检索、单群查看、归档和导出。
            </p>
            <details className="text-micro leading-relaxed text-secondary">
              <summary className="cursor-pointer text-primary">查看判定规则</summary>
              本人身份明确，全时段有效发言不超过 3 条、占比不超过 0.5%，且群内最后一条消息前 7 天本人未发言。
              最近最多 2,000 条有时间的有效消息需至少 100 条、覆盖至少 5 天。仅检查他人文本前 512 字，
              优惠与购买线索同时出现至少 60 条、占样本至少 45%、分布至少 4 天。
              忽略数字、链接差异及符号后，重复促销至少 20 条且占促销至少 30%。公告提醒达到样本 10% 时保留。
              系统、撤回、通话和未知类型不计入有效发言。群名不参与判断，数据不上传。
            </details>
          </div>
          <Input aria-label="筛选群聊" value={query} placeholder="查找群名、账号或群 ID"
            onChange={e => { setQuery(e.target.value); setLimit(pageSize); }} />
          <div className="flex flex-wrap items-center gap-1">
            {tabs.map(([id, label]) => (
              <Button key={id} size="sm" variant={id === tab ? "primary" : "ghost"} aria-pressed={id === tab}
                onClick={() => { setTab(id); setLimit(pageSize); }}>{label}</Button>
            ))}
            <span className="ml-auto text-micro text-tertiary">{groups.length} 个群</span>
          </div>
          {change.error && <p role="alert" className="text-small text-danger">{change.error.message}</p>}
          {!groups.length && <p className="py-6 text-center text-small text-secondary">没有符合条件的群聊</p>}
          {groups.slice(0, limit).map(g => {
            const { session: s, evidence: e } = g;
            return (
              <article key={JSON.stringify([s.source, s.account, s.id])} className="space-y-2 rounded-lg border border-line bg-panel p-3 text-small">
                <div className="flex flex-wrap items-center justify-between gap-1">
                  <h3 className="min-w-0 break-all font-medium">{s.remark || s.name || s.id}</h3>
                  <span className={g.hidden ? "text-warning" : "text-secondary"}>{groupBadge(g)}</span>
                </div>
                <p className="break-all text-micro text-tertiary">{sourceLabel(s.source)} · {s.account} · {s.id}</p>
                <p>{e.reason}</p>
                <p className="text-micro leading-relaxed text-secondary">
                  {e.reliable && e.real ? `本人 ${e.self}/${e.real} 条（${(100 * e.self / e.real).toFixed(2)}%）` : "本人占比无法确认"}
                  {e.reliable && e.lastSelf > 0 && ` · 上次发言 ${new Date(e.lastSelf).toLocaleDateString()}`}
                  <br />样本 {e.sample} 条 · 活跃 {e.days} 天 · 促销 {e.promo} 条 / {e.promoDays} 天 · 重复 {e.repeats} 条 · 公告提醒 {e.notices} 条
                </p>
                <div className="flex flex-wrap gap-1">
                  <Button size="sm" variant="ghost" onClick={() => { setCurrent(s); close(); }}>查看会话</Button>
                  {g.choice !== "keep" && <Button size="sm" variant="secondary" disabled={change.isPending}
                    onClick={() => decide(g, "keep")}>{g.hidden ? "恢复并加入白名单" : "加入白名单"}</Button>}
                  {g.choice !== "hide" && <Button size="sm" variant="secondary" disabled={change.isPending}
                    onClick={() => decide(g, "hide")}>强制隐藏</Button>}
                  {g.choice !== "auto" && <Button size="sm" variant="ghost" disabled={change.isPending}
                    onClick={() => decide(g, "auto")}>跟随自动规则</Button>}
                </div>
              </article>
            );
          })}
          {groups.length > limit && <Button variant="secondary" onClick={() => setLimit(n => n + pageSize)}>显示更多群聊</Button>}
        </div>}
    </dialog>
  );
}
