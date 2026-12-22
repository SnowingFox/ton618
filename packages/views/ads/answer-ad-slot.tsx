import * as React from "react";
import type { AnswerAd } from "@ton618/core";

// Gravity's component is large and most servers show no ads: load it with the first one.
const AnswerAdCard = React.lazy(() => import("./answer-ad-card"));

/** Nothing until there is an ad: no placeholder, since most of the time there is none. */
export function AnswerAdSlot({ ad }: { ad: AnswerAd | null }): React.JSX.Element | null {
  return ad ? (
    <React.Suspense fallback={null}>
      <AnswerAdCard key={ad.impUrl} ad={ad} />
    </React.Suspense>
  ) : null;
}
