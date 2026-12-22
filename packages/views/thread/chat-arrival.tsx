import * as React from "react";
import { HISTORY_SETTLE_MS, type RowOrigin } from "@ton618/ui";

/**
 * Whether a turn's row is past its first moment on screen (TON-389). What appears in it from then on is
 * new to the viewer and fades in; what came with the row does not, so opening a chat and loading older
 * messages never animate.
 */
const RowIsLiveContext = React.createContext<React.RefObject<boolean>>({ current: false });

export function RowIsLive({ origin, children }: { origin: RowOrigin; children: React.ReactNode }): React.JSX.Element {
  const live = React.useRef(false);
  React.useEffect(() => {
    if (origin !== "history") {
      live.current = true;
      return;
    }
    const timer = window.setTimeout(() => {
      live.current = true;
    }, HISTORY_SETTLE_MS);
    return () => window.clearTimeout(timer);
  }, [origin]);
  return <RowIsLiveContext.Provider value={live}>{children}</RowIsLiveContext.Provider>;
}

/** The entrance class for something that just appeared in a row on screen, else nothing. */
export function useArrival(): string | undefined {
  const live = React.useContext(RowIsLiveContext);
  const [arrived] = React.useState(() => live.current);
  return arrived ? "ton-arrive" : undefined;
}

/** A card, note or avatar that fades in when it appears later than its row. */
export function Arrival({ className, children }: { className?: string; children: React.ReactNode }): React.JSX.Element {
  const arrival = useArrival();
  return <div className={[arrival, className].filter(Boolean).join(" ") || undefined}>{children}</div>;
}
