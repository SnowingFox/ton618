import * as React from "react";
import { cn, durationSlotWidthCh } from "@ton618/ui";
import { sleepWords, type SleepNews } from "./sleep-news";

/** Two minutes before an open terminal or desktop lets its sandbox sleep: one line, with the time that is left. */
export function SleepPill({ news, screen, className }: { news: SleepNews; screen: "shell" | "desktop"; className?: string }): React.JSX.Element {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [news]);
  const { text, time } = sleepWords(news, screen, now);
  return (
    <div
      role="status"
      data-slot="sleep-pill"
      className={cn(
        "pointer-events-none absolute z-20 max-w-[calc(100%-24px)] rounded-md border-[0.5px] border-border-1 bg-panel/95 px-2.5 py-1 text-[11.5px] text-muted-foreground-1 backdrop-blur-xs",
        className,
      )}
    >
      {text}{" "}
      {time ? (
        <>
          in{" "}
          <span aria-live="off" className="inline-block tabular-nums" style={{ minWidth: `${durationSlotWidthCh(60_000)}ch` }}>
            {time}
          </span>
        </>
      ) : (
        "now"
      )}
    </div>
  );
}
