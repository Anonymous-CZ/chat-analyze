import { autoUpdate, flip, FloatingPortal, offset, shift, useFloating } from "@floating-ui/react";
import { ImageDown } from "lucide-react";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { mediaURL } from "../lib/api";
import { imageDiagnostic, transcodeImage, type ImageResult, type ImageTarget } from "../lib/image-transcode";
import { Spinner } from "./ui";

const running: ImageResult = { state: "running" };

// 只保存待查询的标识，不保存图片、调试内容或远端地址。重新挂载不会发起转换。
function pending(key: string, value?: boolean) {
  try {
    if (value === true) sessionStorage.setItem(key, "1");
    if (value === false) sessionStorage.removeItem(key);
    return sessionStorage.getItem(key) === "1";
  } catch { return false; }
}

export function ChatImage({ target, remote, quote }: {
  target: ImageTarget; remote?: ReactNode; quote: boolean;
}) {
  const stableTarget = useRef(target).current;
  const key = "image-job:" + JSON.stringify(stableTarget);
  const [result, setResult] = useState<ImageResult | null>(() => pending(key) ? running : null);
  const [revision, setRevision] = useState(0);
  const [refreshing, setRefreshing] = useState(false);
  const [copied, setCopied] = useState("");
  const [show, setShow] = useState(false);
  const [broken, setBroken] = useState(false);
  const lock = useRef(false);
  const tip = useId();
  const polling = result?.state === "running";
  const busy = polling || refreshing;
  const failed = result?.state === "failed";
  const label = busy ? "正在补转码" : failed ? "重试这张图片" : "仅补转码这张图片";
  const { refs, floatingStyles } = useFloating({
    placement: "top", strategy: "fixed", whileElementsMounted: autoUpdate,
    middleware: [offset(5), flip(), shift({ padding: 6 })],
  });

  useEffect(() => {
    if (!polling) return;
    let stopped = false;
    let timer: number;
    const poll = async () => {
      if (!lock.current) {
        const next = await transcodeImage(stableTarget, true);
        if (stopped) return;
        if (next.state !== "running") {
          pending(key, false);
          setResult(next);
          if (next.state !== "failed") {
            setRefreshing(true);
            setRevision(Date.now());
          }
          return;
        }
      }
      if (!stopped) timer = window.setTimeout(poll, 400);
    };
    timer = window.setTimeout(poll, 200);
    return () => { stopped = true; clearTimeout(timer); };
  }, [polling, key, stableTarget]);

  async function start() {
    if (busy || lock.current) return;
    lock.current = true;
    setCopied("");
    pending(key, true);
    setResult(running);
    const next = await transcodeImage(target, false);
    lock.current = false;
    if (next.state !== "running") pending(key, false);
    setResult(next);
  }

  const url = mediaURL(target.source, target.account, target.path) + (revision ? "?image=" + revision : "");
  const details = failed && result ? imageDiagnostic(target, result) : "";
  return <div className="mb-1 max-w-full">
    {remote ?? <a href={url} target="_blank" rel="noreferrer" className="block overflow-hidden rounded-md">
      <img src={url} alt={quote ? "引用图片" : "图片消息"} loading={revision ? "eager" : "lazy"}
        className={broken ? "hidden" : "max-w-full object-contain shadow-media " + (quote ? "max-h-[360px]" : "max-h-[420px]")}
        onLoad={() => { setBroken(false); setRefreshing(false); }}
        onError={() => {
          setBroken(true);
          setRefreshing(false);
          if (refreshing) setResult({ state: "failed", code: "DISPLAY", reason: "浏览器无法显示该图片，请检查文件完整性" });
        }} />
      {broken && <span className="text-small text-secondary">图片加载失败</span>}
    </a>}
    <div className="flex flex-wrap items-center gap-1 text-micro text-secondary">
      <button type="button" ref={refs.setReference} aria-label={label} aria-busy={busy} aria-disabled={busy}
        onMouseEnter={() => setShow(true)} onMouseLeave={() => setShow(false)}
        onFocus={() => setShow(true)} onBlur={() => setShow(false)} onKeyDown={e => { if (e.key === "Escape") setShow(false); }}
        aria-describedby={show ? tip : undefined} onClick={start}
        className="inline-flex h-8 w-8 items-center justify-center rounded-lg hover:bg-panel hover:text-accent-hover focus-visible:ring-2 focus-visible:ring-accent">
        {busy ? <Spinner className="h-4 w-4" /> : <ImageDown size={15} />}
      </button>
      {show && <FloatingPortal><div ref={refs.setFloating} style={floatingStyles} id={tip} role="tooltip"
        className="pointer-events-none z-[200] rounded-md border border-line bg-panel px-2 py-1 text-small text-primary shadow-lg">{label}</div></FloatingPortal>}
      <span role="status">{refreshing ? "刷新图片…" : busy ? "处理中…" : failed ? "补转码失败" : result?.state === "native" ? "普通图片，无需转码" : result ? "JPEG 已就绪" : ""}</span>
    </div>
    {details && <div className="max-w-full text-small">
      <p className="text-danger">{result?.reason}</p>
      <button type="button" className="py-1 text-accent hover:underline" onClick={async () => {
        try { await navigator.clipboard.writeText(details); setCopied("已复制"); }
        catch { setCopied("请展开详情手动复制"); }
      }}>{copied || "复制调试详情"}</button>
      <details><summary className="cursor-pointer text-secondary">调试详情</summary>
        <pre className="select-text whitespace-pre-wrap break-all text-micro">{details}</pre>
      </details>
    </div>}
  </div>;
}
