import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";

// cn 合并条件类名并去重冲突的 Tailwind 工具类。
export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}
