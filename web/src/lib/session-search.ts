import type { Identity } from "./type-stats";

export const categories = [
  ["", "全部"], ["text", "文本"], ["file", "文件"], ["visual", "图片与视频"],
  ["link", "链接"], ["music", "音乐"], ["mini_program", "小程序"], ["channel", "视频号"],
] as const;

export function searchFilters(from: string, to: string, member?: Identity) {
  return {
    from: from ? new Date(`${from}T00:00:00`).getTime() : undefined,
    to: to ? new Date(`${to}T23:59:59.999`).getTime() : undefined,
    senderSource: member?.source, senderAccount: member?.account, sender: member?.sender,
    self: member?.self ? 1 : undefined,
  };
}
