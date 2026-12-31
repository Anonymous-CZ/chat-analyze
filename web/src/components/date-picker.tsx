import { CalendarDays, ChevronLeft, ChevronRight } from "lucide-react";
import { useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { dateError, localDay, monthGrid, quickRanges, shiftDay, shiftMonth, validDay } from "../lib/calendar";
import { cn } from "../lib/utils";
import { Picker } from "./picker";
import { Button } from "./ui";

type Props = {
  label: string; start: string; end: string; max?: string; required?: boolean;
  monthOnly?: boolean; className?: string; onApply: (start: string, end: string) => void;
};

function format(day: string) {
  return day.replace("-", "年").replace("-", "月") + (day.length === 7 ? "月" : "日");
}

export function DatePicker(props: Props) {
  const { label, start, end, monthOnly, className } = props;
  const title = monthOnly ? start && format(start.slice(0, 7))
    : start && end ? format(start) + " – " + format(end)
    : start ? format(start) + " 起" : end ? "至 " + format(end) : "";
  return <Picker calendar label={label} title={title || label}
    className={cn("w-auto text-small", className)}
    display={<span className="flex items-center gap-2">
      <CalendarDays size={15} className="shrink-0 text-accent-hover" />
      <span className="truncate tnum">{title || label}</span>
    </span>}>
    {close => <Calendar {...props} close={close} />}
  </Picker>;
}

const control = "rounded-md px-2 py-1.5 hover:bg-accent/10 hover:text-accent-hover disabled:opacity-30";
const minDay = "1970-01-01";

function Calendar({ start, end, max = "9998-12-31", required = false, monthOnly, onApply, close }: Props & { close: () => void }) {
  const today = localDay();
  const [a, setA] = useState(start);
  const [b, setB] = useState(end);
  const [edge, setEdge] = useState<0 | 1>(0);
  const [cursor, move] = useState(validDay(start) ? start : validDay(end) ? end : today);
  const [view, setView] = useState<"year" | "month" | "day">(monthOnly ? "month" : "day");
  const year = Number(cursor.slice(0, 4));
  const month = Number(cursor.slice(5, 7));
  const yearBase = Math.floor(year / 12) * 12;
  const grid = useRef<HTMLDivElement>(null);
  const focusGrid = useRef(false);
  const error = dateError(a, monthOnly ? a : b, max, required);
  const clamp = (d: string) => d.startsWith("+") || d > max ? max : d < minDay ? minDay : d;

  useLayoutEffect(() => {
    if (focusGrid.current) {
      grid.current?.querySelector<HTMLButtonElement>("button[tabindex='0']")?.focus();
      focusGrid.current = false;
    }
  }, [cursor, view]);

  function pick(day: string) {
    move(day);
    if (view === "year") {
      setView("month");
    } else if (view === "month" && !monthOnly) {
      setView("day");
    } else if (monthOnly) {
      setA(day.slice(0, 7) + "-01");
    } else if (edge === 0) {
      setA(day);
      if (b < day) setB("");
      setEdge(1);
    } else {
      setB(day);
      setEdge(0);
    }
  }

  const step = view === "year" ? 144 : view === "month" ? 12 : 1;
  const cols = view === "day" ? 7 : 3;
  function navigate(e: KeyboardEvent) {
    const delta: Record<string, number> = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -cols, ArrowDown: cols };
    let day: string;
    if (e.key in delta) day = view === "day" ? shiftDay(cursor, delta[e.key])
      : shiftMonth(cursor, delta[e.key] * (view === "year" ? 12 : 1));
    else if (e.key === "PageUp" || e.key === "PageDown") {
      day = shiftMonth(cursor, (e.key === "PageUp" ? -1 : 1) * (e.shiftKey && view === "day" ? 12 : step));
    } else return;
    e.preventDefault();
    if (clamp(day) !== cursor) { focusGrid.current = true; move(clamp(day)); }
  }

  const days = view === "day" ? monthGrid(cursor) : Array.from({ length: 12 }, (_, i) =>
    view === "year" ? String(yearBase + i) + "-01-01" : year + "-" + String(i + 1).padStart(2, "0") + "-01");
  const length = view === "year" ? 4 : view === "month" ? 7 : 10;
  const unit = view === "day" ? "个月" : view === "month" ? "年" : "组年份";
  const arrow = (dir: number) => {
    const next = clamp(shiftMonth(cursor, dir * step));
    const disabled = view === "year" ? Math.floor(Number(next.slice(0,4)) / 12) * 12 === yearBase :
      next.slice(0, length - 3) === cursor.slice(0, length - 3);
    return <button type="button" className={control} disabled={disabled}
      aria-label={(dir < 0 ? "上一" : "下一") + unit} onClick={() => move(next)}>
      {dir < 0 ? <ChevronLeft size={17} /> : <ChevronRight size={17} />}
    </button>;
  };

  return <div className="space-y-2.5 p-3">
    {!monthOnly && <>
      <div className="flex flex-wrap justify-between gap-1">
        {quickRanges(today).map(([name, first, last]) =>
          <button key={name} type="button" className="rounded-md bg-inset px-2 py-1.5 text-micro text-secondary hover:bg-accent/15 hover:text-accent-hover"
            onClick={() => { setA(first); setB(last); setEdge(0); move(last); setView("day"); }}>{name}</button>)}
      </div>
      <div className="flex items-center gap-2">
        {([0, 1] as const).map(i => {
          const value = i === 0 ? a : b;
          const label = i === 0 ? "开始日期" : "结束日期";
          return <label key={i} className={cn("min-w-0 flex-1 rounded-lg border px-2 py-1.5 text-micro",
            edge === i ? "border-accent bg-accent/10 text-accent-hover" : "border-line text-secondary")}>
            {label}
            <input aria-label={label} placeholder="YYYY-MM-DD" maxLength={10}
              className="block w-full bg-transparent text-body text-primary outline-none aria-invalid:text-danger tnum"
              aria-invalid={!!value && (!validDay(value) || value > max || !!(a && b && a > b))} value={value}
              onFocus={e => { setEdge(i); if (validDay(value)) move(clamp(value)); setView("day"); e.target.select(); }}
              onChange={e => {
                const next = e.target.value;
                if (i === 0) setA(next); else setB(next);
                if (validDay(next)) move(clamp(next));
              }} />
          </label>;
        })}
      </div>
    </>}
    <div className="flex items-center justify-between">
      {arrow(-1)}
      <div className="flex items-center gap-1 font-medium tnum" aria-live="polite">
        {view === "year" ? <span>{yearBase} – {yearBase + 11}</span> :
          <button type="button" className={control} aria-label="切换年份" onClick={() => { focusGrid.current = true; setView("year"); }}>{year} 年</button>}
        {view === "day" && <button type="button" className={control} aria-label="切换月份" onClick={() => { focusGrid.current = true; setView("month"); }}>{month} 月</button>}
      </div>
      {arrow(1)}
    </div>
    {view === "day" && <div className="grid grid-cols-7 text-center text-micro text-secondary">
      {Array.from("一二三四五六日").map(s => <span key={s}>{s}</span>)}
    </div>}
    <div ref={grid} role="group" aria-label={view === "day" ? "日期" : view === "year" ? "年份" : "月份"}
      className={cn("grid gap-y-1 tnum", cols === 7 ? "grid-cols-7" : "grid-cols-3 gap-x-1")} onKeyDown={navigate}>
      {days.map((d, i) => {
        const value = d.slice(0, length);
        const current = cursor.slice(0, length) === value;
        const chosen = view === "day" ? d === a || d === b : monthOnly && view === "month" ? value === a.slice(0, 7) : current;
        return <button type="button" key={d} tabIndex={current ? 0 : -1}
          disabled={value < minDay.slice(0, length) || value > max.slice(0, length)}
          aria-label={view === "year" ? value + " 年" : format(value)} aria-pressed={chosen}
          aria-current={d === today && view === "day" ? "date" : undefined}
          className={cn("rounded-lg hover:bg-accent/15 disabled:opacity-30 focus-visible:ring-2 focus-visible:ring-accent",
            cols === 7 ? "h-8" : "h-10", view === "day" && d.slice(0, 7) !== cursor.slice(0, 7) && "text-tertiary",
            view === "day" && a && d > a && d < b && "rounded-none bg-accent/10 text-accent-hover",
            d === today && "font-semibold text-accent-hover",
            chosen && "rounded-lg bg-accent text-inverse hover:bg-accent-pressed")}
          onClick={() => { focusGrid.current = d !== cursor || view === "year" || (view === "month" && !monthOnly); pick(d); }}>
          {view === "year" ? value : view === "month" ? (i + 1) + " 月" : Number(d.slice(8))}
        </button>;
      })}
    </div>
    <div role="status" className="text-micro text-danger">{error}</div>
    <div className="flex items-center gap-1 border-t border-line pt-2">
      {!monthOnly && <Button type="button" size="sm" variant="ghost" onClick={() => { setA(""); setB(""); setEdge(0); }}>清除</Button>}
      <Button type="button" className="mr-auto" size="sm" variant="ghost" onClick={() => {
        move(today); setView(monthOnly ? "month" : "day"); if (monthOnly) setA(today.slice(0, 7) + "-01");
      }}>{monthOnly ? "本月" : "回今天"}</Button>
      <Button type="button" size="sm" variant="ghost" onClick={close}>取消</Button>
      <Button type="button" size="sm" variant="primary" disabled={!!error} onClick={() => {
        if (a !== start || (!monthOnly && b !== end)) onApply(a, b);
        close();
      }}>应用</Button>
    </div>
  </div>;
}
