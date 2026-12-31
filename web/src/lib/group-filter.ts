import type { GroupItem, GroupReport } from "./types";

export type GroupTab = "all" | "hidden" | "keep";

export function selectGroups(groups: GroupItem[], tab: GroupTab, query: string) {
  const term = query.trim().toLowerCase();
  return groups.filter(({ session: s, choice, hidden }) => {
    if (tab === "hidden" && !hidden) return false;
    if (tab === "keep" && choice !== "keep") return false;
    return !term || [s.name, s.remark, s.account, s.id, s.source].some(v => v?.toLowerCase().includes(term));
  });
}

export function groupCounts(r: GroupReport, analysis: boolean) {
  const exclude = !analysis || !r.include;
  const groups = r.total - (exclude ? r.hidden : 0);
  const messages = r.messages - (exclude ? r.hiddenMessages : 0);
  return `群聊 ${r.total} → ${groups} · 群消息 ${r.messages.toLocaleString("zh-CN")} → ${messages.toLocaleString("zh-CN")}`;
}

export function groupBadge(g: GroupItem) {
  if (g.choice === "keep") return "白名单";
  if (g.choice === "hide") return "手动隐藏";
  if (g.hidden) return "自动隐藏";
  if (g.matched) return "命中规则 · 自动筛选已关";
  return "正常显示";
}
