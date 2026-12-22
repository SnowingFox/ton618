import * as React from "react";
import { GravityAd } from "@gravity-ai/react";
import type { AnswerAd } from "@ton618/core";
import { buttonVariants, cn } from "@ton618/ui";

/** The same object: the request and card packages only type the unused frame fields differently. */
type GravityAdData = React.ComponentProps<typeof GravityAd>["ad"];
type Slots = NonNullable<React.ComponentProps<typeof GravityAd>["slotProps"]>;

/**
 * Gravity's component styles itself inline. Setting a property to undefined takes its value away,
 * so the class names below decide and the ad is drawn with this app's own type, colours and Button.
 */
const UNSTYLED: React.CSSProperties = {
  background: undefined,
  border: undefined,
  borderRadius: undefined,
  boxShadow: undefined,
  color: undefined,
  fontFamily: undefined,
  fontSize: undefined,
  fontWeight: undefined,
  gap: undefined,
  height: undefined,
  letterSpacing: undefined,
  lineHeight: undefined,
  minHeight: undefined,
  padding: undefined,
  textTransform: undefined,
  transition: undefined,
  width: undefined,
};

/** A settings row on the quiet grey of a section bar: no border, no shadow, nothing moves. */
const SLOTS: Slots = {
  container: {
    style: { ...UNSTYLED, transform: "none" },
    className: "block w-full rounded-[var(--radius-card)] bg-section transition-colors hover:bg-secondary",
  },
  inner: {
    // One row at every width. The text column has no slot of its own, hence the child selector.
    style: { ...UNSTYLED, flexDirection: "row", alignItems: "center", flexWrap: "nowrap" },
    className: "gap-4 px-3.5 py-2.5 [&>div:first-child]:flex-1! [&>div:first-child]:gap-1!",
  },
  header: { style: UNSTYLED, className: "gap-1.5" },
  favicon: { style: UNSTYLED, className: "size-3.5 rounded-[3px]" },
  brand: { style: UNSTYLED, className: "text-caption text-muted-foreground-1" },
  label: { style: UNSTYLED, className: "text-micro text-muted-foreground-1" },
  body: { style: UNSTYLED, className: "gap-0.5" },
  title: { style: UNSTYLED, className: "text-label font-medium text-foreground" },
  text: { style: UNSTYLED, className: "text-caption text-muted-foreground-1" },
  cta: {
    style: { ...UNSTYLED, alignSelf: "center" },
    className: cn(buttonVariants({ variant: "outline", size: "sm" })),
  },
};

/** The component's keyboard focus outline, in the app's focus colour. */
const FOCUS_COLOUR = { "--gravity-accent": "var(--ring)" } as React.CSSProperties;
/** Wins over the lift the component adds on hover. */
const FLAT: React.CSSProperties = { boxShadow: "none", transform: "none" };

/** Ads this tab already reported as seen, by impression URL. */
const countedImpressions = new Set<string | undefined>();

/**
 * The ad under the newest answer. The official component on purpose: it carries the "Sponsored"
 * label, counts one impression when half of it is in view, and links through Gravity's click URL.
 */
export default function AnswerAdCard({ ad }: { ad: AnswerAd }): React.JSX.Element {
  // Leaving the thread and coming back shows the same ad again: still one impression.
  const [counted] = React.useState(() => countedImpressions.has(ad.impUrl));
  return (
    <div data-slot="answer-ad" className="glass-rise-in pb-3" style={FOCUS_COLOUR}>
      <GravityAd
        ad={ad as GravityAdData}
        variant="inline"
        // The classes follow the app's theme; the component must not add dark colours of its own.
        theme="light"
        style={FLAT}
        className={SLOTS.container!.className}
        slotProps={SLOTS}
        enableFrames={false}
        disableImpressionTracking={counted}
        onImpression={() => countedImpressions.add(ad.impUrl)}
      />
    </div>
  );
}
