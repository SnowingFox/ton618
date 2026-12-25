import * as React from "react";
import { ClipboardList, X } from "lucide-react";
import type { PastedCard } from "@ton618/core";
import {
  AutoHeight,
  Button,
  EdgeFadeScrollArea,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Pressable,
} from "@ton618/ui";
import { pasteLabel, pasteSizeLabel } from "./clipboard-paste-model";

interface PastedCardActions {
  /** Shows the pasted text in the text box, and drops its card. */
  onShowAsText: (id: string) => void;
  onRemove: (id: string) => void;
}

/** The way back from a chip, on the chip itself and in its preview (TON-494). */
const PUT_INTO_TEXT = "Put into the text";

/** A pasted text, and whether a reload would lose it: there is no room to store it. */
type ShownCard = PastedCard & { lostOnReload: boolean };

/** Stands above the text box while the browser refuses to save what is in it. */
export function UnsavedDraftNote(): React.JSX.Element {
  return (
    <p role="status" className="w-full text-caption text-muted-foreground-1">
      This draft can't be saved in this browser
    </p>
  );
}

/** Attachments and large pastes above the text box, in one row. It opens and closes smoothly (TON-389). */
export function ComposerCardRow({ children }: { children: React.ReactNode }): React.JSX.Element {
  return (
    <AutoHeight>
      <div className="flex flex-wrap items-center gap-2 px-3.5 pt-3 empty:hidden">{children}</div>
    </AutoHeight>
  );
}

/** Number large pastes in draft order; only drafts have edit and remove actions. */
export function PastedCards({
  cards,
  ...actions
}: PastedCardActions & { cards: readonly ShownCard[] }): React.JSX.Element {
  return (
    <>
      {cards.map(({ id, text, lost, lostOnReload }, index) => (
        <PastedTextCard
          number={index + 1}
          key={id}
          id={id}
          text={text}
          lost={lost}
          lostOnReload={lostOnReload}
          {...actions}
        />
      ))}
    </>
  );
}

/** Ordinary file and mention links in sent messages. Clipboard has its own palette. */
export const REFERENCE_STYLE =
  "text-[var(--text-link)] underline decoration-current/40 decoration-1 underline-offset-[3px] hover:decoration-current [[data-mine=true]_&]:text-chat-bubble-mine-foreground [[data-mine=true]_&]:decoration-current/75";

const PastedTextCard = React.memo(function PastedTextCard({
  id,
  number,
  text,
  lost,
  lostOnReload,
  onShowAsText,
  onRemove,
}: PastedCardActions & Omit<ShownCard, "at"> & { number: number }): React.JSX.Element {
  const label = lost ? `Clipboard ${number}` : pasteLabel(text, number);
  return (
    <span
      data-slot="pasted-card"
      className="inline-flex min-w-0 max-w-full items-center gap-0.5 text-[12.5px]"
    >
      {lost ? (
        <span className="text-destructive">{label} · Not kept. Paste it again</span>
      ) : (
        <ClipboardReference
          text={text}
          number={number}
          onInsert={() => onShowAsText(id)}
          onRemove={() => onRemove(id)}
        />
      )}
      {lostOnReload && !lost && <span className="text-warning-fg"> · Lost on reload</span>}
      {!lost && (
        <Button
          variant="ghost"
          size="xs"
          aria-label={`${PUT_INTO_TEXT}: ${label}`}
          onClick={() => onShowAsText(id)}
          className="h-5 shrink-0 px-1.5 text-muted-foreground"
        >
          {PUT_INTO_TEXT}
        </Button>
      )}
      <Button
        variant="ghost"
        size="icon-xs"
        aria-label={`Remove ${label}`}
        onClick={() => onRemove(id)}
        className="size-5 text-muted-foreground"
      >
        <X strokeWidth={1.75} />
      </Button>
    </span>
  );
});

// Use the same solid color for the icon, label and underline, even inside a blue bubble.
const CLIPBOARD_STYLE =
  "text-[#886100] dark:text-[#fff36b] [[data-mine=true]_&]:text-[#fff36b] underline decoration-current decoration-1 underline-offset-[3px]";

export function ClipboardReference({
  text,
  number,
  onInsert,
  onRemove,
}: {
  text: string;
  number: number;
  onInsert?: () => void;
  onRemove?: () => void;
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
        <ClipboardList aria-hidden="true" className="size-3.5 shrink-0" />
        <span className="truncate">{label}</span>
      </PopoverTrigger>
      <ClipboardPreview text={text} label={label} size={size} onInsert={onInsert} onRemove={onRemove} />
    </Popover>
  );
}

function ClipboardPreview({ text, label, size, onInsert, onRemove }: {
  text: string;
  label: string;
  size: string;
  onInsert?: () => void;
  onRemove?: () => void;
}): React.JSX.Element {
  return (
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
      <div className="flex shrink-0 items-center gap-1 px-1.5 pb-1.5">
        {onInsert && (
          <Button variant="ghost" size="xs" onClick={onInsert}>
            {PUT_INTO_TEXT}
          </Button>
        )}
        {onRemove && (
          <Button variant="ghost" size="xs" onClick={onRemove}>
            Remove
          </Button>
        )}
        <span className="ml-auto pr-1.5 text-micro text-muted-foreground-2">{size}</span>
      </div>
    </PopoverContent>
  );
}
