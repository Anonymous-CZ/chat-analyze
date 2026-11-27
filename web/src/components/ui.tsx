import { cva, type VariantProps } from "class-variance-authority";
import type {
  ButtonHTMLAttributes,
  InputHTMLAttributes,
  ReactNode,
  SelectHTMLAttributes,
} from "react";
import { cn } from "../lib/utils";

// 基础组件严格遵循 docs/DESIGN.md 第 6 节：高度、圆角、焦点环、禁用态都固定。

const buttonVariants = cva(
  "inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-md text-body font-medium transition-colors duration-150 ease-calm disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-base",
  {
    variants: {
      variant: {
        primary: "bg-accent text-inverse hover:bg-accent-hover active:bg-accent-pressed",
        secondary:
          "border border-line-strong bg-transparent text-primary hover:bg-elevated active:bg-elevated",
        ghost: "bg-transparent text-secondary hover:bg-elevated hover:text-primary",
        danger: "bg-transparent text-danger hover:bg-danger/10",
      },
      size: {
        sm: "h-7 px-3 text-small",
        md: "h-8 px-4",
        lg: "h-10 px-5",
      },
    },
    defaultVariants: { variant: "secondary", size: "md" },
  },
);

export interface ButtonProps
  extends ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {}

export function Button({ className, variant, size, ...props }: ButtonProps) {
  return <button className={cn(buttonVariants({ variant, size }), className)} {...props} />;
}

export function Input({ className, ...props }: InputHTMLAttributes<HTMLInputElement>) {
  return (
    <input
      className={cn(
        "h-8 w-full rounded-md border border-line-strong bg-inset px-3 text-body text-primary",
        "placeholder:text-tertiary",
        "transition-colors duration-150 ease-calm",
        "hover:border-line-strong focus:border-accent focus:outline-none",
        "disabled:cursor-not-allowed disabled:opacity-50",
        className,
      )}
      {...props}
    />
  );
}

export function Select({ className, ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <select
      className={cn(
        "h-8 w-full cursor-pointer rounded-md border border-line-strong bg-inset px-3 text-body text-primary",
        "transition-colors duration-150 ease-calm",
        "hover:border-line-strong focus:border-accent focus:outline-none",
        "disabled:cursor-not-allowed disabled:opacity-50",
        className,
      )}
      {...props}
    />
  );
}

export function Panel({ className, children }: { className?: string; children: ReactNode }) {
  return (
    <div className={cn("rounded-md border border-line bg-panel", className)}>{children}</div>
  );
}

export function Badge({
  children,
  tone = "neutral",
  className,
}: {
  children: ReactNode;
  tone?: "neutral" | "accent" | "success" | "warning" | "danger" | "info";
  className?: string;
}) {
  const tones: Record<string, string> = {
    neutral: "bg-elevated text-secondary",
    accent: "bg-accent/12 text-accent-hover",
    success: "bg-success/12 text-success",
    warning: "bg-warning/12 text-warning",
    danger: "bg-danger/12 text-danger",
    info: "bg-info/12 text-info",
  };
  return (
    <span
      className={cn(
        "inline-flex items-center rounded-sm px-1.5 py-0.5 text-micro",
        tones[tone],
        className,
      )}
    >
      {children}
    </span>
  );
}

// SourceDot 用一个小圆点表示来源，避免在列表里塞满文字标签。
export function SourceDot({ source }: { source: string }) {
  const color = source === "dingtalk" ? "bg-info" : "bg-success";
  const label = source === "dingtalk" ? "钉钉" : source === "wechat" ? "微信" : "融合";
  return (
    <span className="inline-flex items-center gap-1" title={label}>
      <span className={cn("h-1.5 w-1.5 rounded-full", color)} />
    </span>
  );
}

export function EmptyState({
  title,
  desc,
  action,
}: {
  title: string;
  desc?: string;
  action?: ReactNode;
}) {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-3 px-8 text-center">
      <div className="flex h-12 w-12 items-center justify-center rounded-full bg-elevated">
        <span className="text-tertiary">∅</span>
      </div>
      <div className="text-subhead text-primary">{title}</div>
      {desc ? <div className="max-w-sm text-small text-secondary">{desc}</div> : null}
      {action}
    </div>
  );
}

export function Spinner({ className }: { className?: string }) {
  return (
    <span
      className={cn(
        "inline-block h-3.5 w-3.5 animate-spin rounded-full border-2 border-line-strong border-t-accent",
        className,
      )}
    />
  );
}

export function Field({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: ReactNode;
}) {
  return (
    <label className="flex flex-col gap-1.5">
      <span className="text-small text-secondary">{label}</span>
      {children}
      {hint ? <span className="text-micro text-tertiary">{hint}</span> : null}
    </label>
  );
}
