import * as React from "react";
import { ClipboardList } from "lucide-react";
import {
  AutoHeight,
  EdgeFadeScrollArea,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Pressable,
} from "@ton618/ui";
import { pasteLabel, pasteSizeLabel } from "./clipboard-paste-model";

/** Stands above the text box while the browser refuses to save what is in it. */
export function UnsavedDraftNote(): React.JSX.Element {
  return (
    <p role="status" className="w-full text-caption text-muted-foreground-1">
      This draft can't be saved in this browser
    </p>
  );
}

/** Image/file attachments above the text box, in one row. Opens and closes smoothly (TON-389). */
export function ComposerCardRow({ children }: { children: React.ReactNode }): React.JSX.Element {
  return (
    <AutoHeight>
      <div className="flex flex-wrap items-center gap-2 px-3.5 pt-3 empty:hidden">{children}</div>
    </AutoHeight>
  );
}

/** Ordinary file and mention links in sent messages. Clipboard has its own palette. */
export const REFERENCE_STYLE =
  "text-[var(--text-link)] underline decoration-current/40 decoration-1 underline-offset-[3px] hover:decoration-current [[data-mine=true]_&]:text-chat-bubble-mine-foreground [[data-mine=true]_&]:decoration-current/75";

// Use the same solid color for the icon, label and underline in sent bubbles.
const CLIPBOARD_STYLE =
  "text-[#886100] dark:text-[#fff36b] [[data-mine=true]_&]:text-[#fff36b] underline decoration-current decoration-1 underline-offset-[3px]";

/** Sent-message inline clipboard link (opens read-only preview popover on click). */
export function ClipboardReference({
  text,
  number,
}: {
  text: string;
  number: number;
}): React.JSX.Element {
  const label = React.useMemo(() => pasteLabel(text, number), [text, number]);
  const size = React.useMemo(() => pasteSizeLabel(text), [text]);
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Pressable
            data-slot="clipboard-reference"
            title={`${label} · ${size}`}
            onDoubleClick={(e) => e.stopPropagation()}
            className={`${CLIPBOARD_STYLE} inline-flex min-w-0 max-w-full cursor-pointer items-center gap-1 align-baseline text-[12.5px] leading-5 tabular-nums`}
          />
        }
      >
        <ClipboardList aria-hidden="true" strokeWidth={1.75} className="size-3.5 shrink-0" />
        <span className="truncate">{label}</span>
      </PopoverTrigger>
      <PopoverContent
        side="top"
        align="start"
        aria-label={label}
        data-slot="pasted-preview"
        className="w-[min(28rem,calc(100vw-1.5rem))] gap-0 overflow-hidden p-0 flat-overlay"
        onDoubleClick={(e) => e.stopPropagation()}
      >
        <EdgeFadeScrollArea
          slot="pasted-preview"
          fadeClassName="from-popover"
          hideScrollbar={false}
          viewportClassName="max-h-[min(24rem,calc(var(--available-height)-3rem))]"
        >
          <pre className="px-3 py-2.5 font-mono text-[11.5px] leading-[1.55] whitespace-pre-wrap wrap-anywhere text-foreground/90">
            {text}
          </pre>
        </EdgeFadeScrollArea>
        <div className="flex shrink-0 items-center border-t-[0.5px] border-border-1 px-3 py-1.5">
          <span className="ml-auto text-micro text-muted-foreground-2 tabular-nums">{size}</span>
        </div>
      </PopoverContent>
    </Popover>
  );
}
