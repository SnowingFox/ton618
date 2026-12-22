import * as React from "react";
import { buttonVariants, cn } from "@ton618/ui";
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark";
import { DOCS_URL } from "../shell/sidebar-account-menu";

/**
 * The sample ad under an answer. Everything in it is written here: it takes nothing about the
 * reader and loads nothing, neither to show nor to count it. The link opens our own docs, on a click.
 */
export function AnswerAdSample(): React.JSX.Element {
  return (
    <aside
      aria-label="Sample ad"
      data-slot="answer-ad"
      className="glass-rise-in mb-3 flex items-center gap-4 rounded-[var(--radius-card)] bg-section px-3.5 py-2.5"
    >
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <div className="flex items-center gap-1.5 text-caption text-muted-foreground-1">
          <Ton618Mark size={14} aria-hidden />
          <span>TON 618</span>
          <span className="text-micro">Sample ad</span>
        </div>
        <div className="flex flex-col gap-0.5">
          <p className="text-label font-medium text-foreground">This is what an ad would look like</p>
          <p className="text-caption text-muted-foreground-1">It is built into the app. Nothing about you or your message was sent.</p>
        </div>
      </div>
      <a href={DOCS_URL} target="_blank" rel="noopener noreferrer" className={cn(buttonVariants({ variant: "outline", size: "sm" }))}>
        Read the docs
      </a>
    </aside>
  );
}
