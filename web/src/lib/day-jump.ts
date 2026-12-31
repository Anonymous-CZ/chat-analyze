// 优先在日格下方显示，空间不足时翻到上方并限制在视窗内。
export function dayPosition(cell: Pick<DOMRect, "left" | "width" | "top" | "bottom">,
  width: number, height: number, viewportWidth: number, viewportHeight: number) {
  const clamp = (value: number, max: number) => Math.max(8, Math.min(value, max - 8));
  const below = cell.bottom + 8;
  return {
    left: clamp(cell.left + (cell.width - width) / 2, viewportWidth - width),
    top: clamp(below + height + 8 <= viewportHeight ? below : cell.top - height - 8, viewportHeight - height),
  };
}
