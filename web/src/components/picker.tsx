import {
  autoUpdate, flip, FloatingFocusManager, FloatingOverlay, FloatingPortal,
  offset, shift, size, useFloating,
} from "@floating-ui/react";
import { Check, ChevronDown, Search } from "lucide-react";
import { Children, isValidElement, useEffect, useId, useLayoutEffect, useState,
  type KeyboardEvent, type ReactNode } from "react";
import { cn } from "../lib/utils";

type Trigger = {
  label: string; title?: string; className?: string; disabled?: boolean;
  display: ReactNode; invalid?: boolean; calendar?: boolean;
  children: (close: () => void) => ReactNode;
};

// 弹层跟随最近的原生模态框，避免进入 inert 的页面背景。
export function Picker({ label, title, className, disabled, display, calendar, invalid, children }: Trigger) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const close = () => setOpen(false);
  const { refs, floatingStyles, context, elements } = useFloating<HTMLButtonElement>({
    open, onOpenChange: setOpen, placement: "bottom-start", strategy: "fixed",
    whileElementsMounted: autoUpdate,
    middleware: [
      offset(6), flip({ padding: 8 }), shift({ padding: 8, crossAxis: true }),
      size({ padding: 8, apply({ availableHeight, rects, elements }) {
        const style = elements.floating.style;
        style.maxHeight = Math.min(innerHeight - 16, Math.max(180, availableHeight)) + "px";
        style.minWidth = Math.min(innerWidth - 16, Math.max(176, rects.reference.width)) + "px";
      } }),
    ],
  });
  useEffect(() => { if (disabled) setOpen(false); }, [disabled]);
  return <>
    <button type="button" ref={refs.setReference} aria-label={label} aria-describedby={id + "-display"} title={title}
      aria-haspopup="dialog" aria-expanded={open} aria-controls={open ? id : undefined}
      aria-invalid={invalid || undefined} disabled={disabled}
      onClick={() => setOpen(true)}
      onKeyDown={e => {
        if (e.key === "ArrowDown" || e.key === "ArrowUp") {
          e.preventDefault();
          setOpen(true);
        }
      }}
      className={cn("inline-flex h-8 w-full min-w-0 max-w-full items-center justify-between gap-2 rounded-md border border-line-strong bg-inset px-2.5 text-left text-body text-primary transition-colors hover:border-accent/60 focus-visible:ring-2 focus-visible:ring-accent aria-expanded:border-accent aria-expanded:ring-2 aria-expanded:ring-accent/15 aria-invalid:border-danger disabled:cursor-not-allowed disabled:opacity-50", className)}>
      <span id={id + "-display"} className="min-w-0 truncate">{display}</span>
      <ChevronDown size={14} className={cn("shrink-0 text-secondary transition-transform", open && "rotate-180 text-accent-hover")} />
    </button>
    {open && !disabled && <FloatingPortal root={elements.reference instanceof Element ? elements.reference.closest("dialog") ?? undefined : undefined}>
      <FloatingOverlay lockScroll className="z-[150] overscroll-contain"
        onClick={e => { e.stopPropagation(); if (e.target === e.currentTarget) { e.preventDefault(); close(); } }}>
        <FloatingFocusManager context={context} returnFocus>
          <div ref={refs.setFloating} style={floatingStyles} id={id} role="dialog" aria-label={label}
            onKeyDown={e => {
              if (e.key === "Escape" && !e.nativeEvent.isComposing) {
                e.stopPropagation(); e.preventDefault(); close();
              }
            }}
            className={cn("flex max-w-[calc(100vw-16px)] flex-col overflow-y-auto overscroll-contain rounded-xl border border-line-strong bg-elevated text-small text-primary shadow-overlay outline-none",
              calendar ? "w-[21rem]" : "w-max")}>
            {children(close)}
          </div>
        </FloatingFocusManager>
      </FloatingOverlay>
    </FloatingPortal>}
  </>;
}

type Option = { value: string; label: string; disabled: boolean };
type SelectProps = {
  "aria-label": string; className?: string; title?: string; value: string | number;
  onValueChange: (value: string) => void; disabled?: boolean; children: ReactNode;
};

export function Select({ "aria-label": label, className, title, value, onValueChange, disabled, children }: SelectProps) {
  const options: Option[] = [];
  Children.forEach(children, item => {
    if (!isValidElement<{ children: ReactNode; value?: number | string; disabled?: boolean }>(item)) return;
    const text = Children.toArray(item.props.children).join("").trim();
    options.push({ value: String(item.props.value ?? text), label: text, disabled: !!item.props.disabled });
  });
  const current = options.find(o => o.value === String(value));
  const display = current?.label || (options.length ? "请选择" : "暂无选项");
  return <Picker label={label} title={title || display} disabled={disabled || !options.length}
    display={display} className={className}>
    {close => <Options options={options} current={current} label={label} commit={option => {
      close();
      if (option !== current) onValueChange(option.value);
    }} />}
  </Picker>;
}

function Options({ options, current, label, commit }: {
  options: Option[]; current?: Option; label: string; commit: (o: Option) => void;
}) {
  const id = useId();
  const [term, setTerm] = useState("");
  const searchable = options.length >= 7 || options.some(o => o.label.length > 20) || /成员|账号|模型|会话|联系人/.test(label);
  const matches = options.filter(o => o.label.toLowerCase().includes(term.trim().toLowerCase()));
  const [active, setActive] = useState(current && !current.disabled ? options.indexOf(current) : -1);
  const index = matches[active] && !matches[active].disabled ? active : matches.findIndex(o => !o.disabled);
  const activeId = index < 0 ? undefined : id + "-" + index;
  useLayoutEffect(() => {
    if (activeId) document.getElementById(activeId)?.scrollIntoView({ block: "nearest" });
  }, [activeId, term]);

  function keys(e: KeyboardEvent) {
    if (e.nativeEvent.isComposing || index < 0) return;
    if (e.key === "Enter" || (!searchable && e.key === " ")) {
      e.preventDefault(); commit(matches[index]); return;
    }
    if (!["ArrowUp", "ArrowDown", "Home", "End"].includes(e.key)) return;
    e.preventDefault();
    const delta = e.key === "ArrowUp" || e.key === "End" ? -1 : 1;
    let next = e.key === "Home" ? -1 : e.key === "End" ? matches.length : index;
    do { next = (next + delta + matches.length) % matches.length; } while (matches[next].disabled);
    setActive(next);
  }

  return <>
    {searchable && <div className="flex shrink-0 items-center gap-2 border-b border-line px-3 py-2.5 focus-within:border-accent">
      <Search size={15} className="text-secondary" />
      <input role="combobox" aria-label={`搜索${label}`} aria-autocomplete="list" aria-controls={id}
        aria-expanded="true" aria-activedescendant={activeId} onKeyDown={keys}
        className="min-w-0 flex-1 bg-transparent text-body outline-none" placeholder="输入关键词筛选"
        value={term} onChange={e => { setTerm(e.target.value); setActive(-1); }} />
    </div>}
    <div role="listbox" id={id} aria-label={label} tabIndex={searchable ? -1 : 0}
      onKeyDown={keys} aria-activedescendant={searchable ? undefined : activeId}
      className="max-h-72 min-h-0 overflow-auto overscroll-contain p-1.5 outline-none">
      {matches.map((option, i) => (
        <div key={option.value + ":" + i} id={id + "-" + i} role="option"
          aria-selected={option === current} aria-disabled={option.disabled}
          onMouseDown={e => e.preventDefault()}
          onClick={() => { if (!option.disabled) commit(option); }}
          className={cn("flex min-h-9 max-w-[26rem] cursor-pointer items-center justify-between gap-3 rounded-md px-2.5 py-2 aria-selected:font-medium aria-selected:text-accent-hover",
            option.disabled ? "cursor-not-allowed opacity-40" : "hover:bg-accent/10",
            i === index && "bg-accent/15")}>
          <span className="break-all">{option.label}</span>
          <Check size={15} className={cn("shrink-0", option !== current && "invisible")} />
        </div>
      ))}
      {!matches.length && <p role="status" className="p-4 text-center text-secondary">没有匹配的选项</p>}
    </div>
  </>;
}
