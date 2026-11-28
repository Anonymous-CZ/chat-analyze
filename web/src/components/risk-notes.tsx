import { AlertTriangle } from "lucide-react";
import { useEffect, useState } from "react";
import { cn } from "../lib/utils";

// RiskNotes 把「快」的代价写清楚，让用户在导出前自己判断：
// 不弹二次确认框，但在选了高占用档位 / 延后转码时自动展开并高亮相关条目。
export function RiskNotes({
  speed,
  deferImages,
  sessionsMode,
  mergeMode,
}: {
  speed: "safe" | "balanced" | "max";
  deferImages: boolean;
  sessionsMode: boolean;
  /** 按会话导出且写回当前数据根：合并而不是写快照 */
  mergeMode: boolean;
}) {
  const [open, setOpen] = useState(false);

  useEffect(() => {
    if (speed === "max" || deferImages) setOpen(true);
  }, [speed, deferImages]);

  const hot = "border-l-2 border-warning bg-warning/8 pl-2";

  return (
    <details
      open={open}
      onToggle={(e) => setOpen(e.currentTarget.open)}
      className="mt-4 rounded-md border border-line bg-inset"
    >
      <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-2 text-small text-secondary">
        <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-warning" />
        系统资源与数据风险
        <span className="ml-auto text-micro text-tertiary">点开看明细，不影响导出结果</span>
      </summary>

      <div className="grid gap-4 border-t border-line px-3 py-3 md:grid-cols-2">
        <section>
          <h3 className="mb-1.5 text-micro uppercase tracking-wide text-tertiary">系统资源</h3>
          <ul className="space-y-1.5 text-micro leading-relaxed text-secondary">
            <li className={cn(speed !== "safe" && hot)}>
              {speed === "safe"
                ? "保守档：一次只处理 1 个附件，CPU 与内存占用最低。"
                : speed === "balanced"
                  ? "均衡档：2 路并发，CPU 峰值约为保守档的两倍。"
                  : "极速档：最多 6 路并发，CPU 峰值与风扇噪音明显上升，导出期间其它程序可能变慢。"}
            </li>
            <li>
              内存：每个并发 worker 都会整文件读入一张图片；极速档的瞬时内存峰值约为
              保守档的数倍（单张大图的 2–3 倍大小 × 并发数）。
            </li>
            <li>
              磁盘：导出前会把微信数据库解密到系统临时目录，占用约等于库文件总大小；
              取消或崩溃后可能残留聊天记录明文临时目录。
            </li>
            <li className={cn(sessionsMode && hot)}>
              {sessionsMode && !mergeMode
                ? "片段快照与主归档并存：同一批附件会重复占一份磁盘空间。"
                : "归档附件与原文件各占一份空间；图片转成 JPEG 后体积会变化。"}
            </li>
            <li>
              ffmpeg：全进程最多 4 个转码进程；导出、按需转码、补转码共享这 4 个名额，
              同时进行只会互相排队。
            </li>
          </ul>
        </section>

        <section>
          <h3 className="mb-1.5 text-micro uppercase tracking-wide text-tertiary">数据与行为</h3>
          <ul className="space-y-1.5 text-micro leading-relaxed text-secondary">
            <li className={cn(sessionsMode && !mergeMode && hot)}>
              {sessionsMode && !mergeMode
                ? "片段快照独立存放，不并入主索引；主归档与检索结果不受影响，也不会因此变新。"
                : mergeMode
                  ? "合并导出只替换勾选的会话：这些会话在归档里的旧消息会被本次结果整段替换，其它会话保持原样、也不会被更新。"
                  : "导出完成后会自动重建该账号索引；期间界面查询读的是旧快照，不会看到半份数据。"}
            </li>
            <li>
              取消或崩溃会丢弃本次临时目录，已写入的账号保留上一次可用版本；
              磁盘可能残留 <code className="text-tertiary">.tmp-*</code> /{" "}
              <code className="text-tertiary">.old</code> 目录，可以手工删除。
            </li>
            <li className={cn(deferImages && hot)}>
              {deferImages
                ? "选择了「稍后转码」：归档里保留的是 .wxgf 原图，第三方工具可能打不开；本程序首次查看会按需转码，需要等一下。"
                : "导出时立即转码：归档内直接是 JPEG，任何工具都能打开，但每张图都要起一次 ffmpeg。"}
            </li>
            <li>
              补转码只写本机缓存，可随时删除；删除后不影响归档，只是下次查看要重新算。
            </li>
            <li>
              解密失败的旧 <code className="text-tertiary">.dat</code>（
              <code className="text-tertiary">image:raw</code>）无法在查看时补转，
              需要重新导出该账号。
            </li>
          </ul>
        </section>
      </div>
    </details>
  );
}
