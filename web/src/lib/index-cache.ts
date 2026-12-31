import type { QueryClient } from "@tanstack/react-query";

// 归档发生变化后，统一刷新依赖本地索引的页面和检索结果。
export function invalidateIndex(client: QueryClient) {
  const keys = ["accounts", "overview", "sessions", "messages", "search", "insights", "group-filter", "journey", "relationship"];
  return client.invalidateQueries({ predicate: (q) => keys.includes(String(q.queryKey[0])) });
}
