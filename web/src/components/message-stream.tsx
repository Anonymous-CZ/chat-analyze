import { AnalysisView } from "./analysis-view";
import { SearchPalette } from "./search-palette";
import { useQuery } from "@tanstack/react-query";
import { ArrowDown, ArrowLeft, FileText, MapPin, Phone, Radio, Sparkles, Search, MessagesSquare, ChartNoAxesCombined } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type Ref } from "react";
import { api, mediaURL } from "../lib/api";
import { dayKey, formatClock, formatDay, formatSize, sourceLabel } from "../lib/format";
import { useApp } from "../lib/state";
import { cn } from "../lib/utils";
import type { Attachment, Message } from "../lib/types";
import { Badge, Button, EmptyState, Spinner } from "./ui";
import { TranscodeButton } from "./transcode-button";

const tabs = [
  ["messages", "对话框", MessagesSquare],
  ["search", "会话搜索", Search],
  ["insights", "洞察", ChartNoAxesCombined],
  ["ai", "分析", Sparkles],
] as const;

// MessageStream 是中栏：按日期分组、自己右对齐、对方左对齐。
export function MessageStream() {
  const { current, setCurrent, source, account, tab, setTab, anchor, setAnchor, openAnalysis, setSearchOpen } = useApp();
  const anchorId = anchor?.id;
  const sessionKey = JSON.stringify([current?.source, current?.account, current?.id]);

  const q = useQuery({
    queryKey: ["messages", current?.source, current?.account, current?.id, source, account, anchor],
    queryFn: ({ signal }) =>
      api.messages({
        source: anchor?.source || (current?.source === "mix" ? undefined : current?.source || undefined),
        account: anchor?.account || current?.account || undefined,
        session: anchor?.sessionId ?? current?.id ?? "",
        aroundId: anchorId || undefined,
        limit: anchorId ? 50 : 400,
      }, signal),
    enabled: Boolean(current?.id),
    retry: false,
  });

  const groups = useMemo(() => groupByDay(q.data?.messages ?? []), [q.data]);
  // 融合视图里 current.source 是 mix，来源要看 sources 或消息自身的 source。
  const srcs = current?.sources?.length
    ? current.sources
    : current?.source && current.source !== "mix"
      ? [current.source]
      : [];
  const bottomRef = useRef<HTMLDivElement>(null);
  const targetRef = useRef<HTMLDivElement>(null);
  const [flash, setFlash] = useState(false);

  // 跳转时先按来源、账号和会话 ID 定位，随后以服务端返回的会话替换占位信息。
  useEffect(() => {
    if (anchor && !anchor.local && !current?.type && q.data?.session && current !== q.data.session) {
      setCurrent(q.data.session);
      setAnchor(anchor);
    }
  }, [anchor, current, q.data?.session, setCurrent, setAnchor]);

  useEffect(() => {
    if (!q.isSuccess || tab !== "messages") return;
    if (anchorId) {
      targetRef.current?.scrollIntoView({ block: "center" });
      setFlash(true);
      const timer = window.setTimeout(() => setFlash(false), 2800);
      return () => window.clearTimeout(timer);
    }
    else bottomRef.current?.scrollIntoView({ block: "end" });
  }, [q.isSuccess, tab, current?.source, current?.account, current?.id, anchor]);

  if (!current) {
    return (
      <EmptyState
        title="选择一个会话"
        desc="从左侧列表选择会话，或用全局检索定位到具体一句话。"
      />
    );
  }

  return (
    <section className="flex h-full min-w-0 flex-1 flex-col bg-base">
      <div className="flex min-h-12 shrink-0 flex-wrap items-center gap-2 border-b border-line px-4 py-2">
        <h1 className="max-w-[45%] truncate text-title text-primary" title={current.remark || current.name}>{current.remark || current.name}</h1>
        {srcs.map((s) => (
          <span
            key={s}
            className={cn(
              "rounded-sm px-1.5 py-0.5 text-micro",
              s === "dingtalk" ? "bg-info/12 text-info" : "bg-success/12 text-success",
            )}
          >
            {sourceLabel(s)}
          </span>
        ))}
        {current.type === "group" ? (
          <Badge tone="info">{current.memberCount ?? 0} 人</Badge>
        ) : null}
        {current.messages > 0 ? <span className="text-small text-tertiary">{current.messages} 条消息</span> : null}
        <div role="tablist" aria-label="会话视图" className="flex max-w-full gap-1 overflow-x-auto">
          {tabs.map(([key, label, Icon], index) => (
            <button
              key={key}
              type="button"
              role="tab"
              id={`tab-${key}`}
              aria-controls="session-panel"
              aria-selected={tab === key}
              tabIndex={tab === key ? 0 : -1}
              onClick={() => setTab(key)}
              onKeyDown={(event) => {
                if (event.key !== "ArrowRight" && event.key !== "ArrowLeft") return;
                event.preventDefault();
                const step = event.key === "ArrowRight" ? 1 : -1;
                const next = tabs[(index + step + tabs.length) % tabs.length][0];
                setTab(next);
                document.getElementById(`tab-${next}`)?.focus();
              }}
              className="flex h-8 shrink-0 items-center gap-1.5 border-b-2 border-transparent px-2 text-small text-secondary hover:text-primary aria-selected:border-accent aria-selected:font-medium aria-selected:text-accent-hover"
            >
              <Icon className="hidden h-3.5 w-3.5 lg:block" />
              {label}
            </button>
          ))}
        </div>
        {/* 融合视图没有唯一来源，无法定位归档账号，补转码只在单来源会话里出现。 */}
        {current.source !== "mix" ? (
          <span className="ml-auto">
            <TranscodeButton
              source={current.source}
              account={current.account}
              sessionId={current.id}
            />
          </span>
        ) : null}
      </div>

      <div id="session-panel" role="tabpanel" aria-labelledby={`tab-${tab}`} className="relative min-h-0 flex-1">
        <div className={cn("flex h-full flex-col", tab !== "messages" && "invisible")} inert={tab !== "messages"}>
          {anchorId ? (
            <div className="flex shrink-0 flex-wrap items-center justify-between gap-1 border-b border-line bg-accent/5 px-2 py-1 text-small text-secondary">
              {anchor?.fromDay ? (
                <Button variant="ghost" size="sm" onClick={() => {
                  if (anchor.fromDay === "all") openAnalysis("all");
                  else setTab("insights");
                  setAnchor(null);
                }}><ArrowLeft className="h-3.5 w-3.5" />返回洞察</Button>
              ) : !anchor?.fromTopic && (
                <Button variant="ghost" size="sm" onClick={() => anchor?.local ? setTab("search") : setSearchOpen(true)}>
                  <ArrowLeft className="h-3.5 w-3.5" />返回检索结果
                </Button>
              )}
              <span className="max-w-[40%] truncate" title={anchor?.account}>{anchor?.account}</span>
              <Button variant="ghost" size="sm" onClick={() => setAnchor(null)}>
                <ArrowDown className="h-3.5 w-3.5" />回到最新消息
              </Button>
            </div>
          ) : null}

          <div className="flex-1 overflow-y-auto px-5 py-4">
            {q.isLoading ? (
              <div className="flex h-24 items-center justify-center">
                <Spinner />
              </div>
            ) : q.isError ? (
              <EmptyState
                title={anchorId ? "无法定位原文" : "加载消息失败"}
                desc={q.error.message}
                action={<Button size="sm" onClick={() => q.refetch()}>重试</Button>}
              />
            ) : anchorId && !q.data?.messages?.some((m) => m.id === anchorId) ? (
              <EmptyState title="目标消息已删除或不在当前归档中" desc="请返回检索结果并重新检索。" />
            ) : (q.data?.messages?.length ?? 0) === 0 ? (
              <EmptyState title="这个会话没有消息" desc="可能只导出了文本，或该会话已被清空。" />
            ) : (
              groups.map((g) => (
                <div key={g.day}>
                  {/* 只有标签本身有底色：整行铺背景会在消息之间切出一条横带，很突兀。 */}
                  <div className="sticky top-0 z-10 flex justify-center py-2">
                    <span className="rounded-full border border-line bg-panel/95 px-2.5 py-0.5 text-micro text-tertiary shadow-sm backdrop-blur">
                      {formatDay(g.firstAt)}
                    </span>
                  </div>
                  {g.items.map((m, i) => (
                    <Bubble
                      key={JSON.stringify([m.source, m.account, m.id])}
                      flash={flash}
                      targetRef={anchorId && m.id === anchorId ? targetRef : undefined}
                      msg={m}
                      prev={g.items[i - 1]}
                      showSource={current.source === "mix"}
                    />
                  ))}
                </div>
              ))
            )}
            <div ref={bottomRef} />
          </div>
        </div>
        <div className="absolute inset-0" hidden={tab !== "search"}>
          <SearchPalette key={sessionKey} inline />
        </div>
        {(tab === "insights" || tab === "ai" || anchor?.fromDay === "session") && (
          <div className={cn("absolute inset-0", tab !== "insights" && tab !== "ai" && "invisible")}
            inert={tab !== "insights" && tab !== "ai"}>
            <AnalysisView scope="session" ai={tab === "ai"} />
          </div>
        )}
      </div>
    </section>
  );
}

interface DayGroup {
  day: string;
  firstAt: string;
  items: Message[];
}

function groupByDay(list: Message[]): DayGroup[] {
  const out: DayGroup[] = [];
  for (const m of list) {
    const key = dayKey(m.sentAt);
    const last = out[out.length - 1];
    if (!last || last.day !== key) {
      out.push({ day: key, firstAt: m.sentAt, items: [m] });
    } else {
      last.items.push(m);
    }
  }
  return out;
}

function Bubble({
  msg,
  prev,
  showSource,
  flash,
  targetRef,
}: {
  msg: Message;
  prev?: Message;
  showSource: boolean;
  flash: boolean;
  targetRef?: Ref<HTMLDivElement>;
}) {
  const self = Boolean(msg.isSelf);
  const sameSender =
    prev &&
    prev.senderId === msg.senderId &&
    prev.isSelf === msg.isSelf &&
    prev.source === msg.source;
  const showMeta = !sameSender || !!targetRef;

  return (
    <div className={cn("flex flex-col", self ? "items-end" : "items-start", showMeta ? "mt-5" : "mt-2")}>
      {showMeta ? (
        <div className="mb-1 flex items-center gap-2 px-1 text-micro text-tertiary">
          {showSource ? (
            <span
              className={cn(
                "rounded-sm px-1 text-[10px] leading-4",
                msg.source === "dingtalk"
                  ? "bg-info/12 text-info"
                  : "bg-success/12 text-success",
              )}
            >
              {sourceLabel(msg.source)}
            </span>
          ) : null}
          <span>{self ? "我" : msg.senderName || msg.senderId}</span>
          {/* 只显示时分：日期已由上方分组贴片给出，重复日期反而看不清间隔 */}
          <span className="tnum">{formatClock(msg.sentAt)}</span>
        </div>
      ) : null}

      <div
        ref={targetRef}
        className={cn(
          "max-w-[min(68ch,72%)] rounded-lg px-3.5 py-2 text-body",
          self ? "bg-selfbubble text-primary" : "bg-elevated text-primary",
          targetRef && flash && "ring-2 ring-accent ring-offset-2 ring-offset-base",
        )}
      >
        {msg.quote?.text ? (
          <div className="mb-1.5 rounded-md border-l-2 border-line-strong bg-black/20 px-2 py-1 text-small text-secondary">
            <span className="text-tertiary">{msg.quote.sender}：</span>
            {truncate(msg.quote.text, 120)}
          </div>
        ) : null}

        <MessageBody msg={msg} />
      </div>
    </div>
  );
}

function MessageBody({ msg }: { msg: Message }) {
  const { source, account } = useApp();
  const media = msg.attachments ?? [];
  const src = msg.source || source || "wechat";
  const acc = msg.account || account;

  switch (msg.kind) {
    case "image": {
      const img = media.find((a) => a.type.startsWith("image"));
      // 图片消息经常带一句说明文字（钉钉的「图片 + 文字」、微信的图文混排），
      // 只渲染图片会把用户自己写的那句话吃掉。
      const caption = msg.text ? (
        <p className="prose-msg mt-1.5 whitespace-pre-wrap">{msg.text}</p>
      ) : null;
      if (!img) {
        return (
          <>
            <Placeholder text="[图片未导出]" />
            {caption}
          </>
        );
      }
      if (isRemoteOnly(img.path)) {
        return (
          <>
            <RemoteImage
              url={img.url}
              note="[图片未缓存，仅存有远端地址]"
              className="max-h-[420px] max-w-full rounded-md object-contain shadow-media"
            />
            {caption}
          </>
        );
      }
      return (
        <>
          <a
            href={mediaURL(src, acc, img.path)}
            target="_blank"
            rel="noreferrer"
            className="block overflow-hidden rounded-md"
          >
            <img
              src={mediaURL(src, acc, img.path)}
              alt="图片消息"
              loading="lazy"
              className="max-h-[420px] max-w-full object-contain shadow-media"
            />
          </a>
          {caption}
        </>
      );
    }
    case "video": {
      const video = media.find((a) => a.type === "video");
      if (!video) return <Placeholder text="[视频未导出]" />;
      return (
        <video
          controls
          preload="metadata"
          src={mediaURL(src, acc, video.path)}
          className="max-h-[420px] max-w-full rounded-md shadow-media"
        />
      );
    }
    case "voice": {
      const voice = media.find((a) => a.type === "voice");
      if (!voice && !msg.voiceText) return <Placeholder text="[语音未导出]" />;
      return (
        <div className="flex flex-col gap-1.5">
          {voice ? (
            <div className="flex items-center gap-2">
              <audio controls preload="metadata" src={mediaURL(src, acc, voice.path)} className="w-64" />
              {voice.duration ? (
                <span className="text-micro text-tertiary">{voice.duration}″</span>
              ) : null}
            </div>
          ) : (
            <Placeholder text="[语音未导出]" />
          )}
          {msg.voiceText ? (
            <p className="prose-msg whitespace-pre-wrap border-l-2 border-line pl-2">
              <span className="mr-1 text-micro text-tertiary">转文字</span>
              {msg.voiceText}
            </p>
          ) : null}
        </div>
      );
    }
    case "quote": {
      // 钉钉的引用消息常是「图片 + 一句话」：两样都要给，缺一样用户就得回客户端核对。
      const img = media.find((a) => a.type.startsWith("image"));
      const hasLocal = img && !isRemoteOnly(img.path);
      return (
        <>
          {hasLocal ? (
            <a
              href={mediaURL(src, acc, img.path)}
              target="_blank"
              rel="noreferrer"
              className="mb-1.5 block overflow-hidden rounded-md"
            >
              <img
                src={mediaURL(src, acc, img.path)}
                alt="引用图片"
                loading="lazy"
                className="max-h-[360px] max-w-full object-contain"
              />
            </a>
          ) : img ? (
            <div className="mb-1.5">
              <RemoteImage
                url={img.url}
                note="[引用图片未缓存]"
                className="max-h-[360px] max-w-full rounded-md object-contain"
              />
            </div>
          ) : null}
          {msg.text ? (
            <p className="prose-msg whitespace-pre-wrap">{msg.text}</p>
          ) : (
            <Placeholder text="[引用消息]" />
          )}
        </>
      );
    }
    case "sticker": {
      const sticker = media.find((a) => a.type === "sticker");
      if (!sticker) return <Placeholder text="[表情]" />;
      if (isRemoteOnly(sticker.path)) {
        // 只有地址的表情：先按地址回查表情库，导出时抓下来的那张能直接显示。
        return (
          <RemoteImage
            url={sticker.url}
            note="[表情未缓存]"
            className="h-28 w-28 object-contain"
          />
        );
      }
      return (
        <img
          src={mediaURL(src, acc, sticker.path)}
          alt="表情"
          className="h-28 w-28 object-contain"
        />
      );
    }
    case "file": {
      const file = media.find((a) => a.type === "file");
      return (
        <a
          href={file ? mediaURL(src, acc, file.path) : undefined}
          target="_blank"
          rel="noreferrer"
          className="flex items-center gap-2 hover:text-accent-hover"
        >
          <FileText className="h-4 w-4 shrink-0 text-info" />
          <span className="truncate">{file?.fileName || msg.text || "文件"}</span>
          {file?.size ? <span className="text-micro text-tertiary">{formatSize(file.size)}</span> : null}
        </a>
      );
    }
    case "channel": {
      // 视频号是「封面 + 标题」的卡片，不是普通文字：之前没有分支会退化成一行正文，
      // 紧跟在语音后面时容易被误读成语音转写。视频本体微信只在线播放、不落盘，
      // 所以这里最多显示封面（extra.wechat:url = thumbUrl）。
      const cover = msg.extra?.["wechat:url"];
      return (
        <div className="flex max-w-sm flex-col gap-1.5">
          <span className="flex items-center gap-1 text-micro text-tertiary">
            <Radio className="h-3.5 w-3.5" />
            视频号
          </span>
          <RemoteCover url={cover} />
          {msg.text ? (
            <p className="prose-msg whitespace-pre-wrap">{msg.text}</p>
          ) : (
            <Placeholder text="[视频号]" />
          )}
        </div>
      );
    }
    case "location":
      return (
        <span className="flex items-center gap-1.5">
          <MapPin className="h-4 w-4 text-warning" />
          {msg.text || "位置"}
        </span>
      );
    case "call":
      return (
        <span className="flex items-center gap-1.5 text-secondary">
          <Phone className="h-4 w-4" />
          {msg.text || "通话"}
        </span>
      );
    case "recall":
      return <span className="text-small italic text-tertiary">{msg.text || "撤回了一条消息"}</span>;
    case "system":
      return <span className="text-small text-tertiary">{msg.text || "系统消息"}</span>;
    default:
      return <p className="prose-msg whitespace-pre-wrap">{msg.text || placeholderOf(msg.kind)}</p>;
  }
}

function Placeholder({ text }: { text: string }) {
  return <span className="text-small text-tertiary">{text}</span>;
}

// 导出时本地没有文件、只留了 CDN 地址的附件，path 是 remote/<hash>.url 占位。
// 这种路径请求 /media 必然 404，直接当 <img src> 会显示破图，所以要单独判断。
export function isRemoteOnly(path?: string): boolean {
  return Boolean(path && path.replace(/\\/g, "/").startsWith("remote/"));
}

function MissingImage({ url, note }: { url?: string; note: string }) {
  return (
    <div className="flex flex-col gap-1">
      <span className="text-small text-tertiary">{note}</span>
      {url ? (
        <a
          href={url}
          target="_blank"
          rel="noreferrer"
          className="truncate text-micro text-info hover:underline"
          title={url}
        >
          打开原始地址（可能已过期）
        </a>
      ) : null}
    </div>
  );
}

// RemoteCover 是视频号封面：外链可能过期，加载失败就静默隐藏，只留标题。
function RemoteCover({ url }: { url?: string }) {
  const [broken, setBroken] = useState(false);
  if (!url || broken) return null;
  return (
    <img
      src={url}
      alt="视频号封面"
      loading="lazy"
      onError={() => setBroken(true)}
      className="max-h-[320px] w-full rounded-md object-cover shadow-media"
    />
  );
}

// RemoteImage 处理「本地没有文件、只有 CDN 地址」的图片。
//
// 关键点：先问后端「这个地址在表情缓存里吗」——导出时抓下来的表情图
// 就是按地址存进表情库的，能命中就直接显示，不必再依赖可能过期的外链。
function RemoteImage({
  url,
  note,
  className,
}: {
  url?: string;
  note: string;
  className?: string;
}) {
  const [failed, setFailed] = useState(false);
  if (!url || failed) {
    return <MissingImage url={url} note={note} />;
  }
  return (
    <img
      src={`/api/stickers/lookup?url=${encodeURIComponent(url)}`}
      alt="表情"
      loading="lazy"
      className={className}
      onError={() => setFailed(true)}
    />
  );
}

function placeholderOf(kind: string): string {
  const map: Record<string, string> = {
    link: "[链接]",
    card: "[卡片]",
    quote: "[引用]",
    transfer: "[转账]",
    red_packet: "[红包]",
    mini_program: "[小程序]",
    music: "[音乐]",
    channel: "[视频号]",
    forward: "[聊天记录]",
    contact: "[名片]",
  };
  return map[kind] ?? "[非文本消息]";
}

function truncate(s: string, n: number): string {
  return s.length <= n ? s : `${s.slice(0, n)}…`;
}

export type { Attachment };
