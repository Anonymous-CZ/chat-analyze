import type { ExportSnapshot, ExportSpeed } from "../lib/types";
import { speedNames, speedStatus } from "../lib/export-task";
import { RiskNotes } from "./risk-notes";
import { Input, Panel } from "./ui";
import { cn } from "../lib/utils";

export type ExportScope = "account" | "sessions";

// ExportOptionsState 是导出页里「只影响本次导出」的一组开关。
export interface ExportOptionsState {
  dest: string;
  full: boolean;
  withMedia: boolean;
  withStickers: boolean;
  deferImages: boolean;
  speed: ExportSpeed;
}

const SPEEDS: { key: ExportSpeed; label: string; hint: string }[] = [
  { key: "safe", label: "保守", hint: "1 路并发，占用最低" },
  { key: "balanced", label: "均衡", hint: "2 路并发，速度与占用折中" },
  { key: "max", label: "极速", hint: "最多 6 路并发，CPU 峰值最高" },
];

export function ExportSettings({
  value,
  running,
  live,
  onSpeed,
  tuning,
  speedError,
  sessionsMode,
  mergeMode,
  onChange,
}: {
  value: ExportOptionsState;
  live?: ExportSnapshot;
  onSpeed?: (speed: ExportSpeed) => void;
  tuning: boolean;
  speedError?: string;
  running: boolean;
  sessionsMode: boolean;
  /** 按会话导出且保存位置就是当前数据根：合并进主归档，而不是写快照 */
  mergeMode: boolean;
  onChange: (patch: Partial<ExportOptionsState>) => void;
}) {
  const status = live && speedStatus(live);
  const speed = status?.selected ?? value.speed;
  const speedHint = SPEEDS.find((s) => s.key === speed)?.hint ?? "";
  return (
    <Panel className="mt-4 p-5">
      <h2 className="mb-3 text-subhead text-primary">导出设置</h2>

      <label className="flex flex-col gap-1.5">
        <span className="text-small text-secondary">保存到</span>
        <Input
          value={value.dest}
          onChange={(e) => onChange({ dest: e.target.value })}
          disabled={running}
        />
        <span className="text-micro text-tertiary">
          {sessionsMode
            ? mergeMode
              ? "勾选的会话会合并进当前数据根并更新索引，其它会话保持原样。"
              : "保存位置不是当前数据根：会写到 partial-<时间戳>/ 子目录，不并入索引。"
            : "建议放在空间充足的非系统盘；导出后可以用 -data 指向这里启动。"}
        </span>
      </label>

      <div className="mt-4 grid grid-cols-2 gap-4">
        <Toggle
          label="全量导出"
          hint="忽略上次进度，重新导出全部历史"
          checked={value.full}
          disabled={running}
          onChange={(v) => onChange({ full: v })}
        />
        <Toggle
          label="包含媒体文件"
          hint="图片、语音、视频、文件；关掉只导文本，最快"
          checked={value.withMedia}
          disabled={running}
          onChange={(v) => onChange({ withMedia: v })}
        />
        <Toggle
          label="同时下载表情包"
          hint={
            sessionsMode && !mergeMode
              ? "快照目录不会被索引，扫描不到那批消息，导出到别处时不抓表情"
              : "表情图的地址有时效，导出后立刻抓才抓得到；会多花两三分钟"
          }
          checked={sessionsMode && !mergeMode ? false : value.withStickers}
          disabled={running || (sessionsMode && !mergeMode)}
          onChange={(v) => onChange({ withStickers: v })}
        />
      </div>

      <div className="mt-5 grid gap-5 md:grid-cols-2">
        <div>
          <div className="mb-1.5 text-small text-secondary">图片转码时机</div>
          <Segmented
            value={value.deferImages ? "defer" : "now"}
            disabled={running || !value.withMedia}
            options={[
              { key: "now", label: "导出时转码", hint: "归档内就是 JPEG，任何工具都能打开" },
              { key: "defer", label: "稍后按需转码", hint: "保留 wxgf，导出最快；查看时再转" },
            ]}
            onChange={(v) => onChange({ deferImages: v === "defer" })}
          />
          <p className="mt-1.5 text-micro text-tertiary">
            {value.deferImages
              ? "归档内保留 .wxgf；在本程序里查看时自动转成 JPEG 并写本机缓存。"
              : "每张 wxgf 都要起一次 ffmpeg；这是导出耗时的大头。"}
          </p>
        </div>

        <div>
          <div className="mb-1.5 text-small text-secondary">速度 / 资源档位</div>
          <Segmented
            value={speed}
            disabled={running && !onSpeed}
            options={SPEEDS.map((s) => ({ key: s.key, label: s.label, hint: s.hint }))}
            onChange={(v) => onSpeed ? onSpeed(v) : onChange({ speed: v })}
          />
          {status ? (
            <div role="status" className="mt-2 space-y-1 text-micro text-secondary">
              <p>已选{speedNames[speed]} · {status.current}</p>
              {tuning ? <p>正在保存档位…</p> : status.note && <p className="text-accent">{status.note}</p>}
            </div>
          ) : <p className="mt-1.5 text-micro text-tertiary">{speedHint}</p>}
          {speedError && <p role="alert" className="mt-2 text-small text-danger">调档未确认，{speedError}。请核对当前档位。</p>}
          <p className="mt-1.5 text-micro text-tertiary">
            仅调节媒体处理并发，当前批次结束后切换。数据库读取和归档写入顺序不变，FFmpeg 全局最多 4 路。
          </p>
        </div>
      </div>

      <RiskNotes
        speed={speed}
        deferImages={value.deferImages}
        sessionsMode={sessionsMode}
        mergeMode={mergeMode}
      />
    </Panel>
  );
}

export function Segmented<T extends string>({
  value,
  options,
  onChange,
  disabled,
}: {
  value: T;
  options: { key: T; label: string; hint?: string }[];
  onChange: (v: T) => void;
  disabled?: boolean;
}) {
  return (
    <div className="inline-flex flex-wrap gap-0.5 rounded-md border border-line bg-inset p-0.5">
      {options.map((o) => (
        <button
          key={o.key}
          type="button"
          title={o.hint}
          disabled={disabled}
          aria-pressed={value === o.key}
          onClick={() => onChange(o.key)}
          className={cn(
            "h-7 rounded px-2.5 text-small transition-colors duration-150 ease-calm",
            value === o.key
              ? "bg-accent/15 text-accent-hover"
              : "text-secondary hover:bg-elevated hover:text-primary",
            disabled && "cursor-not-allowed opacity-50",
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

function Toggle({
  label,
  hint,
  checked,
  disabled,
  onChange,
}: {
  label: string;
  hint: string;
  checked: boolean;
  disabled: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label className="flex cursor-pointer items-start gap-2.5">
      <input
        type="checkbox"
        checked={checked}
        disabled={disabled}
        onChange={(e) => onChange(e.target.checked)}
        className="mt-0.5 h-4 w-4 cursor-pointer accent-[#6366F1] disabled:cursor-not-allowed"
      />
      <span>
        <span className="block text-small text-primary">{label}</span>
        <span className="block text-micro text-tertiary">{hint}</span>
      </span>
    </label>
  );
}
