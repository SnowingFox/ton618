import * as React from "react";
import type { WaitsForOwner } from "@ton618/core";
import { Notice, NoticeAction } from "@ton618/ui";
import { waitsForOwnerText } from "./waits-for-owner-model";

/** The quiet line at the end of a captain's chat, for its owner: another person set something off, and it waits. */
export function WaitsForOwnerLine({ items, onRead }: {
  items: readonly WaitsForOwner[];
  onRead: () => void;
}): React.JSX.Element | null {
  const line = waitsForOwnerText(items);
  if (!line) return null;
  return (
    <Notice
      data-slot="waits-for-owner-line"
      tone="neutral"
      hint={line.hint}
      live
      className="glass-rise-in py-[3px] text-muted-foreground-1"
      action={<NoticeAction onClick={onRead}>Read now</NoticeAction>}
    >
      {line.text}
    </Notice>
  );
}
