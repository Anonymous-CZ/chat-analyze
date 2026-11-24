import type { Config } from "tailwindcss";
import animate from "tailwindcss-animate";

// 所有颜色 token 与 docs/DESIGN.md 一一对应，实现值是 src/styles/tokens.css 里的 RGB 三元组。
// 禁止在组件中硬编码色值；新增 token 必须先改 DESIGN.md。
const rgb = (name: string) => `rgb(var(--${name}) / <alpha-value>)`;

export default {
  darkMode: "class",
  content: ["./index.html", "./src/**/*.{ts,tsx}"],
  theme: {
    extend: {
      colors: {
        base: rgb("bg-base"),
        panel: rgb("bg-panel"),
        elevated: rgb("bg-elevated"),
        inset: rgb("bg-inset"),
        line: rgb("border-subtle"),
        "line-strong": rgb("border-strong"),
        primary: rgb("text-primary"),
        secondary: rgb("text-secondary"),
        tertiary: rgb("text-tertiary"),
        inverse: rgb("text-inverse"),
        accent: {
          DEFAULT: rgb("accent"),
          hover: rgb("accent-hover"),
          pressed: rgb("accent-pressed"),
          soft: "rgb(var(--accent) / 0.12)",
        },
        selfbubble: rgb("bubble-self"),
        success: rgb("success"),
        warning: rgb("warning"),
        danger: rgb("danger"),
        info: rgb("info"),
      },
      fontFamily: {
        sans: ["Noto Sans SC", "PingFang SC", "Microsoft YaHei", "sans-serif"],
        mono: ["JetBrains Mono", "Cascadia Code", "Consolas", "monospace"],
      },
      fontSize: {
        micro: ["11px", { lineHeight: "16px", fontWeight: "500" }],
        small: ["13px", { lineHeight: "20px" }],
        body: ["14px", { lineHeight: "22px" }],
        subhead: ["15px", { lineHeight: "22px", fontWeight: "500" }],
        title: ["18px", { lineHeight: "26px", fontWeight: "600" }],
        display: ["24px", { lineHeight: "32px", fontWeight: "600" }],
      },
      spacing: {
        // 4px 基线之外的少量常用组合，避免写 pt-[48px] 这类魔数
        topbar: "48px",
        sidebar: "320px",
        drawer: "420px",
      },
      borderRadius: {
        sm: "6px",
        md: "10px",
        lg: "14px",
        xl: "18px",
      },
      boxShadow: {
        overlay:
          "0 16px 40px rgba(0,0,0,0.45), 0 0 0 1px rgb(var(--border-subtle))",
        media: "inset 0 0 0 1px rgb(255 255 255 / 0.04)",
      },
      transitionTimingFunction: {
        calm: "cubic-bezier(.2,.8,.2,1)",
      },
      keyframes: {
        "fade-up": {
          from: { opacity: "0", transform: "translateY(4px)" },
          to: { opacity: "1", transform: "translateY(0)" },
        },
        pulseHit: {
          "0%": { backgroundColor: "rgb(var(--accent) / 0.28)" },
          "100%": { backgroundColor: "transparent" },
        },
      },
      animation: {
        "fade-up": "fade-up 150ms cubic-bezier(.2,.8,.2,1) both",
        "pulse-hit": "pulseHit 1.2s cubic-bezier(.2,.8,.2,1) both",
      },
    },
  },
  plugins: [animate],
} satisfies Config;
