import * as React from "react";
import { DotGridLoader, Pressable } from "@ton618/ui";

/** The row above the first turn on screen: earlier ones load, or can be asked for. */
export function LoadEarlierRow({ loading, remaining, onLoad }: {
  loading: boolean;
  /** Earlier turns not on screen yet, when known. */
  remaining: number | null;
  onLoad: () => void;
}): React.JSX.Element {
  return (
    <div data-slot="transcript-load-earlier" className="mb-3 flex h-8 items-center justify-center">
      {loading ? (
        <span className="inline-flex items-center gap-2 text-caption text-muted-foreground-2">
          <DotGridLoader size={10} label="Loading earlier turns" />
          <span>Loading earlier turns…</span>
        </span>
      ) : (
        <Pressable
          type="button"
          onClick={onLoad}
          className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md border border-border-2/80 bg-transparent px-2.5 text-caption text-muted-foreground-1 transition-colors hover:bg-secondary/70 hover:text-foreground"
        >
          <span>Load earlier turns</span>
          {remaining !== null && remaining > 0 && (
            <span className="font-mono text-micro text-muted-foreground-3 tabular-nums">({remaining})</span>
          )}
        </Pressable>
      )}
    </div>
  );
}
