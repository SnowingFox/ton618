import * as React from "react";
import type { CloudSharedThreads, CloudThreadRef } from "@ton618/core";
import { cn } from "@ton618/ui";
import { ThreadGlyph } from "../entities/thread-glyph";
import { AppLink } from "../navigation";

/** The other threads of a shared sandbox, one line each (TON-430). Nothing when it was never shared. */
export function SharedSandboxThreads({ sandbox: sb, linked = true, className }: {
  sandbox: CloudSharedThreads;
  /** False: they are in another workspace, and don't open from here. */
  linked?: boolean;
  className?: string;
}): React.JSX.Element | null {
  const { sharedWith = [], sharedHidden = 0, leftUnsaved = [], leftUnsavedHidden = 0 } = sb;
  if (sharedWith.length + sharedHidden + leftUnsaved.length + leftUnsavedHidden === 0) return null;
  return (
    <ul data-slot="shared-sandbox-threads" aria-label="Other threads in this sandbox" className={cn("flex min-w-0 flex-col gap-0.5 text-caption", className)}>
      {sharedWith.map((t) => <ThreadLine key={t.id} thread={t} linked={linked} />)}
      {sharedHidden > 0 && <HiddenLine>{sharedHidden} more you can't open</HiddenLine>}
      {leftUnsaved.map((t) => <ThreadLine key={t.id} thread={t} linked={linked} note="left, its work isn't saved yet" />)}
      {leftUnsavedHidden > 0 && <HiddenLine>{leftUnsavedHidden} more left, work isn't saved yet</HiddenLine>}
    </ul>
  );
}

function ThreadLine({ thread, linked, note }: { thread: CloudThreadRef; linked: boolean; note?: string }): React.JSX.Element {
  const name = thread.title || thread.code || "Untitled thread";
  return (
    <li className="flex min-w-0 items-center gap-1.5">
      <span aria-hidden className="inline-flex shrink-0 items-center text-muted-foreground-3"><ThreadGlyph size={11} /></span>
      {linked ? (
        <AppLink to={`/threads/${encodeURIComponent(thread.id)}`} title={thread.code} className="min-w-0 truncate text-muted-foreground-1 underline-offset-[3px] hover:text-foreground hover:underline">
          {name}
        </AppLink>
      ) : (
        <span className="min-w-0 truncate text-muted-foreground-1">{name}</span>
      )}
      {note && <span className="shrink-0 text-micro text-muted-foreground-3">{note}</span>}
    </li>
  );
}

function HiddenLine({ children }: { children: React.ReactNode }): React.JSX.Element {
  return <li className="pl-[17px] text-micro text-muted-foreground-3 tabular-nums">{children}</li>;
}
