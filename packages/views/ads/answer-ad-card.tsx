import * as React from "react";
import { useReportAdSeen, useWhenSeen, type AnswerAd } from "@ton618/core";
import { buttonVariants, cn } from "@ton618/ui";
import { Ton618Mark } from "@ton618/ui/icons/ton618-mark";
import { DOCS_URL } from "../shell/sidebar-account-menu";

/** Public page of the web app's own site: what is sent for an ad, to whom, and how to avoid ads. */
export const AD_PRIVACY_PATH = "/privacy#ads";

interface AdRowProps {
  label: "Ad" | "Sample ad";
  brand: string;
  mark?: React.ReactNode;
  title: string;
  text: string;
  cta: string;
  href: string;
  rel: string;
}

/** One flat grey row, like a row in Settings. The label and "Why this ad?" are always there. */
function AdRow({ label, brand, mark, title, text, cta, href, rel }: AdRowProps): React.JSX.Element {
  return (
    <aside
      aria-label={label}
      data-slot="answer-ad"
      className="glass-rise-in flex flex-col gap-1 rounded-[var(--radius-card)] bg-section px-3 py-2 sm:px-3.5 sm:py-2.5"
    >
      <div className="flex items-center gap-1.5 text-caption text-muted-foreground-1">
        <span className="shrink-0 font-medium text-foreground">{label}</span>
        {mark}
        <span className="truncate">{brand}</span>
        <a
          href={AD_PRIVACY_PATH}
          target="_blank"
          rel="noopener"
          className="shrink-0 text-micro underline-offset-2 hover:text-foreground hover:underline"
        >
          Why this ad?
        </a>
      </div>
      <div className="flex items-center gap-2 sm:gap-4">
        <div className="flex min-w-0 flex-1 flex-col gap-0.5 break-words">
          {title && <p className="line-clamp-2 text-label font-medium text-foreground">{title}</p>}
          <p className="line-clamp-3 text-caption text-muted-foreground-1">{text}</p>
        </div>
        <a href={href} target="_blank" rel={rel} className={cn(buttonVariants({ variant: "outline", size: "sm" }), "max-w-[45%]")}>
          <span className="truncate">{cta}</span>
        </a>
      </div>
    </aside>
  );
}

/** A real ad: Gravity's words as plain text. Our own server reports that it was seen. */
export function AnswerAdCard({ ad }: { ad: AnswerAd }): React.JSX.Element {
  const row = React.useRef<HTMLDivElement>(null);
  const reportSeen = useReportAdSeen();
  useWhenSeen(row, () => ad.view && reportSeen(ad.view));
  return (
    <div ref={row}>
      <AdRow label="Ad" brand={`Sponsored by ${ad.brand}`} title={ad.title} text={ad.text} cta={ad.cta} href={ad.href} rel="noopener noreferrer nofollow sponsored" />
    </div>
  );
}

/**
 * The sample ad. Everything in it is written here: it takes nothing about the reader and loads
 * nothing, neither to show nor to count it. The link opens our own docs, on a click.
 */
export function AnswerAdSample(): React.JSX.Element {
  return (
    <AdRow
      label="Sample ad"
      brand="TON 618"
      mark={<Ton618Mark size={14} aria-hidden />}
      title="This is what an ad would look like"
      text="It is built into the app and loads nothing. Clicking opens our docs."
      cta="Read the docs"
      href={DOCS_URL}
      rel="noopener noreferrer"
    />
  );
}
