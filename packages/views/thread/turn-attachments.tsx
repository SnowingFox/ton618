import * as React from "react";
import { FileCode2 } from "lucide-react";
import { ClipboardReference, REFERENCE_STYLE } from "../composer/pasted-card";
import { clipboardRanges, type PastedPart, type TurnAttachment } from "@ton618/core";
import {
  Dialog,
  DialogContent,
  DialogTitle,
  Pressable,
  Skeleton,
  cn,
} from "@ton618/ui";
import {
  getSkillNamesFromAttachments,
  mentionTokensFromAttachments,
  splitMentionSegments,
  tokenizeComposerText,
} from "../composer/composer-logic";
import { isFileCardAttachment } from "../composer/mention-tokens";
import { MentionChip } from "../composer/mention-chip";
import { SharedRefCards } from "./quoted-message";
import { SavedToDriveChip } from "./saved-to-drive-chip";

export const PLAN_PREFIX_RE = /^\s*\/plan\b\s*/i;

export const MESSAGE_ACTION_CLASS =
  "inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary focus-visible:text-foreground disabled:cursor-default disabled:opacity-40 disabled:hover:bg-transparent";

const useIsomorphicLayoutEffect =
  typeof window !== "undefined" ? React.useLayoutEffect : React.useEffect;

/** Pure-text colored inline slash tokens matching the composer. */
export function PlanToken(): React.JSX.Element {
  return (
    <span
      data-slot="plan-token"
      className="mr-1.5 text-token-plan decoration-[1.5px] underline-offset-[3px] hover:underline [[data-mine=true]_&]:font-medium [[data-mine=true]_&]:text-chat-bubble-mine-foreground"
    >
      /plan
    </span>
  );
}

export function InlineHighlightedText({ text, attachments, pasted }: {
  text: string;
  attachments?: readonly TurnAttachment[];
  pasted?: readonly PastedPart[];
}): React.JSX.Element {
  const parts = React.useMemo(() => pasted ?? clipboardRanges(text, attachments), [text, attachments, pasted]);
  if (!parts.length) return <HighlightedProse text={text} attachments={attachments} />;
  const content: React.ReactNode[] = [];
  let end = 0;
  parts.forEach(({ start, length, lost }, i) => {
    if (lost) return;
    const before = text.slice(end, start).replace(/^\n\n|\n\n$/g, " ");
    if (before) content.push(<HighlightedProse key={`prose-${i}`} text={before} attachments={attachments} />);
    end = start + length;
    content.push(<ClipboardReference key={i} text={text.slice(start, end)} number={i + 1} />);
  });
  return <>{content}<HighlightedProse text={text.slice(end).replace(/^\n\n/, " ")} attachments={attachments} /></>;
}

function HighlightedProse({
  text,
  attachments,
}: {
  text: string;
  attachments?: readonly TurnAttachment[];
}): React.JSX.Element {
  const skillNames = React.useMemo(
    () => getSkillNamesFromAttachments(attachments),
    [attachments],
  );
  const mentionTokens = React.useMemo(
    () => mentionTokensFromAttachments(attachments, "message"),
    [attachments],
  );
  // Hand-typed `@captain:ton618` tokens render as chips too, when they resolve (TON-186).
  const segments = React.useMemo(
    () =>
      splitMentionSegments(tokenizeComposerText(text, skillNames), mentionTokens, {
        typed: true,
      }),
    [text, skillNames, mentionTokens],
  );

  return (
    <>
      {segments.map((seg, idx) => {
        if (seg.kind === "text") return <React.Fragment key={idx}>{seg.text}</React.Fragment>;
        if (seg.kind === "mention") {
          return (
            <MentionChip
              key={idx}
              text={seg.text}
              kind={seg.mentionKind}
              attachment={attachments?.find((a) => a.id === seg.attachmentId)}
            />
          );
        }
        return (
          <span
            key={idx}
            data-slot={`${seg.kind}-token`}
            className={cn(
              "decoration-[1.5px] underline-offset-[3px] hover:underline [[data-mine=true]_&]:font-medium [[data-mine=true]_&]:text-chat-bubble-mine-foreground",
              (seg.kind === "plan" || seg.kind === "outcomes") && "text-token-plan",
              seg.kind === "btw" && "text-token-btw",
              seg.kind === "skill" && "text-token-skill",
            )}
          >
            {seg.text}
          </span>
        );
      })}
    </>
  );
}

/** Single lazy attachment thumbnail with a fixed-size Skeleton overlay and smooth fade-in. */
export function AttachmentThumbnailImage({
  src,
  alt,
  single,
  onOpen,
}: {
  src: string;
  alt: string;
  single: boolean;
  onOpen: () => void;
}): React.JSX.Element {
  const imgRef = React.useRef<HTMLImageElement>(null);
  const [loaded, setLoaded] = React.useState(false);

  useIsomorphicLayoutEffect(() => {
    const img = imgRef.current;
    if (img && img.complete && img.naturalWidth > 0) {
      setLoaded(true);
    } else {
      setLoaded(false);
    }
  }, [src]);

  return (
    <Pressable
      type="button"
      onClick={onOpen}
      aria-label={`Open ${alt}`}
      data-slot="attachment-thumbnail"
      data-loaded={loaded ? "true" : "false"}
      className={cn(
        "relative block shrink-0 cursor-zoom-in overflow-hidden rounded-md border-[0.5px] border-border-1 bg-background/40 outline-none transition-opacity hover:opacity-90 focus-visible:ring-1 focus-visible:ring-ring/40",
        single ? "h-20 w-28" : "size-14 sm:size-16",
      )}
    >
      {!loaded && (
        <Skeleton
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 size-full rounded-none"
        />
      )}
      <img
        ref={imgRef}
        src={src}
        alt={alt}
        loading="lazy"
        decoding="async"
        onLoad={() => setLoaded(true)}
        onError={() => setLoaded(true)}
        className={cn(
          "block size-full object-cover transition-opacity duration-200 ease-out",
          loaded ? "opacity-100" : "opacity-0",
        )}
      />
    </Pressable>
  );
}

/**
 * Image attachments as rounded thumbnails (click opens a lightbox) and real files as small
 * cards. Skills and @-mentions (threads, captains, issues, people...) are inline in the text.
 */
export function AttachmentThumbnails({
  attachments,
  onOpenDrivePath,
}: {
  attachments: readonly TurnAttachment[];
  onOpenDrivePath?: (drivePath: string) => void;
}): React.JSX.Element | null {
  const [openId, setOpenId] = React.useState<string | null>(null);
  const images = attachments.filter((a) => a.kind === "image" && a.dataUrl);
  const files = attachments.filter(isFileCardAttachment);
  const hasSavedDrive = attachments.some((a) => Boolean(a.drivePath?.trim()));
  const open = images.find((a) => a.id === openId);
  const hasShared = attachments.some((a) => a.kind === "quote" || a.kind === "drive");
  if (images.length === 0 && files.length === 0 && !hasSavedDrive && !hasShared) return null;
  return (
    <>
      {images.length > 0 && (
        <div
          data-slot="user-message-images"
          className="mb-2 flex flex-wrap items-center gap-1.5"
        >
          {images.map((image) => (
            <AttachmentThumbnailImage
              key={image.id}
              src={image.dataUrl!}
              alt={image.name}
              single={images.length === 1}
              onOpen={() => setOpenId(image.id)}
            />
          ))}
        </div>
      )}
      {files.length > 0 && (
        <div className="mb-1.5 flex flex-wrap items-center gap-1">
          {files.map((att) => (
            <span
              key={att.id}
              title={att.name}
              className={cn(REFERENCE_STYLE, "inline-flex h-5 max-w-full items-center gap-1 text-[12.5px]")}
            >
              <FileCode2 className="size-3.5 shrink-0" />
              <span className="truncate">{att.name}</span>
            </span>
          ))}
        </div>
      )}
      {hasSavedDrive && (
        <SavedToDriveChip
          attachments={attachments}
          onOpenDrivePath={onOpenDrivePath}
        />
      )}
      {hasShared && <SharedRefCards attachments={attachments} />}
      <Dialog open={open !== undefined} onOpenChange={(next) => !next && setOpenId(null)}>
        <DialogContent
          showCloseButton
          className="max-h-[90dvh] w-auto max-w-[min(92vw,1100px)] overflow-hidden p-0 sm:max-w-[min(92vw,1100px)]"
        >
          <DialogTitle className="sr-only">{open?.name ?? "Image"}</DialogTitle>
          {open && (
            <img
              src={open.dataUrl}
              alt={open.name}
              className="block max-h-[90dvh] max-w-full object-contain"
            />
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}
