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
import { PASTE_PREVIEW_CHARS, pasteLabel, pasteSizeLabel } from "./clipboard-paste-model";

interface PastedCardActions {
  /** Shows the pasted text in the text box, and drops its card. */
  onShowAsText: (id: string) => void;
  onRemove: (id: string) => void;
}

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

/** The large pastes of a composer, drawn like its file cards, in the same row (TON-220). */
export function PastedCards({
  cards,
  ...actions
}: PastedCardActions & { cards: readonly ShownCard[] }): React.JSX.Element {
  return (
    <>
      {cards.map(({ id, text, lost, lostOnReload }) => (
        <PastedTextCard key={id} id={id} text={text} lost={lost} lostOnReload={lostOnReload} {...actions} />
      ))}
    </>
  );
}

const PastedTextCard = React.memo(function PastedTextCard({
  id,
  text,
  lost,
  lostOnReload,
  onShowAsText,
  onRemove,
}: PastedCardActions & Pick<ShownCard, "id" | "text" | "lost" | "lostOnReload">): React.JSX.Element {
  const label = React.useMemo(() => (lost ? "Clipboard" : pasteLabel(text)), [text, lost]);
  const size = React.useMemo(() => pasteSizeLabel(text), [text]);
  const face = (
    <>
      <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-muted/65">
        <ClipboardList
          aria-hidden="true"
          className="size-4 shrink-0 text-muted-foreground-1"
          strokeWidth={1.65}
        />
      </span>
      <span className="flex min-w-0 flex-1 flex-col justify-center gap-0.5">
        <span className="block truncate text-[13px] font-medium leading-[17px] text-foreground tabular-nums">
          {label}
        </span>
        <span className="block truncate text-[11.5px] leading-[15px] tabular-nums text-muted-foreground">
          {lost ? "Not kept. Paste it again" : lostOnReload ? `${size} · Lost on reload` : size}
        </span>
      </span>
    </>
  );
  return (
    <Popover>
      <div
        data-slot="pasted-card"
        title={lost ? text : undefined}
        className="inline-flex h-[56px] min-w-[208px] max-w-[272px] shrink-0 items-center rounded-lg border-[0.5px] border-border-2 bg-card pr-2.5 shadow-none transition-colors hover:bg-card-hover/50 has-aria-expanded:bg-card-hover/50"
      >
        {lost ? (
          <div className="flex h-full min-w-0 flex-1 items-center gap-2.5 pl-2.5">{face}</div>
        ) : (
          <PopoverTrigger
            render={
              <Pressable className="flex h-full min-w-0 flex-1 items-center gap-2.5 rounded-lg pl-2.5 text-left" />
            }
          >
            {face}
          </PopoverTrigger>
        )}
        <Button
          variant="ghost"
          size="icon-xs"
          aria-label={`Remove ${label}`}
          onClick={() => onRemove(id)}
          className="ml-1 text-muted-foreground"
        >
          <X strokeWidth={1.75} />
        </Button>
      </div>
      <PopoverContent
        side="top"
        align="start"
        aria-label={label}
        data-slot="pasted-preview"
        className="w-[min(28rem,calc(100vw-1.5rem))] gap-0 overflow-hidden p-0 flat-overlay"
      >
        <EdgeFadeScrollArea
          slot="pasted-preview"
          fadeClassName="from-popover"
          hideScrollbar={false}
          viewportClassName="max-h-[min(18rem,calc(var(--available-height)-3rem))]"
        >
          <pre className="px-3 py-2.5 font-mono text-[11.5px] leading-[1.55] whitespace-pre-wrap wrap-anywhere text-foreground/90">
            {text.slice(0, PASTE_PREVIEW_CHARS)}
          </pre>
        </EdgeFadeScrollArea>
        <div className="flex shrink-0 items-center gap-1 px-1.5 pb-1.5">
          <Button variant="ghost" size="xs" onClick={() => onShowAsText(id)}>
            Insert as text
          </Button>
          <Button variant="ghost" size="xs" onClick={() => onRemove(id)}>
            Remove
          </Button>
          {text.length > PASTE_PREVIEW_CHARS && (
            <span className="ml-auto truncate pr-1.5 text-micro text-muted-foreground-2">
              Start of the text. All of it is sent.
            </span>
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
});
