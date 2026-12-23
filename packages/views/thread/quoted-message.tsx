import * as React from "react";
import { CircleAlert, FileText, Lock, Quote } from "lucide-react";
import { isClosedToMe, parseSharedRef, useSharedContent, type SharedContent, type SharedRef, type TurnAttachment } from "@ton618/core";
import { Skeleton, cn } from "@ton618/ui";
import { REPLY_FADE_MASK_STYLE, useOverflowFade } from "../composer/composer-reply-banner";
import { ThreadLink } from "../entities/open-thread-beside";

const LOOK = "mb-1.5 flex h-7 max-w-full min-w-0 items-center gap-1.5 rounded-md border-[0.5px] border-border-1 px-2 text-[12px] leading-4 text-muted-foreground-2";
const LINK = "transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-ring-inset";

/** One quiet line: what it is, and how it starts. */
function Line({ icon, label, preview = "" }: { icon: React.ReactNode; label: string; preview?: string }): React.JSX.Element {
  const textRef = React.useRef<HTMLSpanElement>(null);
  const faded = useOverflowFade(textRef, label + preview);
  return (
    <>
      {icon}
      <span ref={textRef} style={faded ? REPLY_FADE_MASK_STYLE : undefined} className="min-w-0 flex-1 overflow-hidden whitespace-nowrap text-left">
        <span className="font-medium text-muted-foreground-1">{label}</span>
        {preview && <span className="ml-1.5">{preview}</span>}
      </span>
    </>
  );
}

/**
 * Something a message hands over from another chat or a Drive (`--quote`, `--drive`, TON-428). The message holds only
 * where it is. The card reads it with the viewer's own rights, and says nothing about it to anybody without them.
 */
function SharedRefCard({ shared }: { shared: SharedRef }): React.JSX.Element {
  const { data, error } = useSharedContent(shared);
  return <SharedRefView shared={shared} data={data} error={error} />;
}

export function SharedRefView({ shared, data, error }: { shared: SharedRef; data?: SharedContent; error?: unknown }): React.JSX.Element {
  if (!data && !error) return <Skeleton data-slot="shared-ref-loading" className="mb-1.5 h-7 w-full rounded-md" />;
  if (error || !data) {
    const what = shared.kind === "quote" ? "message" : "file";
    const closed = isClosedToMe(error);
    return (
      <div data-slot={closed ? "shared-ref-closed" : "shared-ref-failed"} className={LOOK}>
        {closed ? <Lock className="size-3 shrink-0" aria-hidden="true" /> : <CircleAlert className="size-3 shrink-0" aria-hidden="true" />}
        <span>{closed ? `A ${what} you can't open` : `Couldn't load this ${what}`}</span>
      </div>
    );
  }
  if (data.kind === "drive") {
    const { file } = data;
    return (
      <a data-slot="shared-drive-file" href={file.url} target="_blank" rel="noreferrer" className={cn(LOOK, LINK)}>
        <Line icon={<FileText className="size-3 shrink-0" aria-hidden="true" />} label={file.name} preview={file.path} />
      </a>
    );
  }
  const { message, threadCode, isCaptain } = data;
  const threadId = shared.kind === "quote" ? shared.threadId : "";
  const files = message.attachments?.filter((a) => a.kind === "image" || a.kind === "file").length ?? 0;
  const label = `Message in ${threadCode || "another chat"}`;
  const preview = message.text.replace(/\s+/g, " ").trim() || (files === 1 ? "1 file" : `${files} files`);
  return (
    <ThreadLink
      thread={{ id: threadId, isCaptain }}
      turnId={message.ref}
      data-slot="quoted-message"
      aria-label={`${label}: ${preview}`}
      className={cn(LOOK, LINK)}
    >
      <Line icon={<Quote className="size-3 shrink-0" aria-hidden="true" />} label={label} preview={preview} />
    </ThreadLink>
  );
}

/** The cards of a message's references, in the order they were handed over. */
export function SharedRefCards({ attachments }: { attachments?: readonly TurnAttachment[] }): React.JSX.Element | null {
  const refs = (attachments ?? []).flatMap((a) => {
    const shared = parseSharedRef(a);
    return shared ? [{ id: a.id, shared }] : [];
  });
  if (refs.length === 0) return null;
  return (
    <>
      {refs.map(({ id, shared }) => (
        <SharedRefCard key={id} shared={shared} />
      ))}
    </>
  );
}
