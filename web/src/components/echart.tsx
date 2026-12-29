import { init, use, type EChartsCoreOption } from "echarts/core";
import { BarChart, LineChart, PieChart, ScatterChart } from "echarts/charts";
import { DataZoomSliderComponent, GridComponent, TooltipComponent } from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";
import { useEffect, useRef } from "react";

use([BarChart, PieChart, LineChart, ScatterChart, DataZoomSliderComponent, GridComponent, TooltipComponent, CanvasRenderer]);

export type ChartOption = EChartsCoreOption;

// ECharts 运行在 Canvas 里，不能直接解析 rgb(var(--token))；
// 读取 token 的 RGB 三元组后转换成 Canvas 能用的颜色。
export function cssRGB(name: string, alpha = 1): string {
  const raw = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  const [r = 99, g = 102, b = 241] = raw.split(/\s+/).map(Number);
  return alpha >= 1 ? `rgb(${r},${g},${b})` : `rgba(${r},${g},${b},${alpha})`;
}

export function chartTokens() {
  return {
    accent: cssRGB("--accent"),
    accentSoft: cssRGB("--accent", 0.48),
    accentArea: cssRGB("--accent", 0.08),
    primary: cssRGB("--text-primary"),
    secondary: cssRGB("--text-secondary"),
    tertiary: cssRGB("--text-tertiary"),
    border: cssRGB("--border-subtle"),
    panel: cssRGB("--bg-elevated"),
  };
}

export const CHART_COLORS = ["#6366F1", "#818CF8", "#4F46E5", "#60A5FA", "#34D399", "#FBBF24"];

export function chartTooltip(tokens = chartTokens()) {
  return {
    backgroundColor: tokens.panel,
    borderColor: tokens.border,
    borderWidth: 1,
    borderRadius: 10,
    textStyle: { color: tokens.primary, fontSize: 12 },
    extraCssText: "box-shadow:0 8px 24px rgba(0,0,0,.18);",
  };
}

// 轻封装替代 recharts：容器尺寸变化时重绘，数据或主题变化时全量替换配置。
export function EChart({ className, option, onPoint }: { className?: string; option: ChartOption; onPoint?: (index: number) => void }) {
  const host = useRef<HTMLDivElement>(null);
  const chart = useRef<ReturnType<typeof init> | null>(null);

  useEffect(() => {
    const el = host.current;
    if (!el) return;
    const instance = init(el, undefined, { renderer: "canvas" });
    chart.current = instance;
    const resize = new ResizeObserver(() => instance.resize());
    resize.observe(el);
    return () => {
      resize.disconnect();
      instance.dispose();
      chart.current = null;
    };
  }, []);

  useEffect(() => {
    const instance = chart.current;
    if (!instance || !onPoint) return;
    const click = (event: { dataIndex: number }) => onPoint(event.dataIndex);
    instance.on("click", click);
    return () => { instance.off("click", click); };
  }, [onPoint]);

  useEffect(() => {
    chart.current?.setOption(option, true);
  }, [option]);

  return <div ref={host} className={className} />;
}
