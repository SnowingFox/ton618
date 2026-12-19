import * as React from "react";
import { ArrowRight } from "lucide-react";
import {
  Button, DotGridLoader, NumberRoll, cn } from "@ton618/ui";
import { DOCK_PILL_CLASS } from "./activity-tray";

/**
 * Captain chat, Overview not in view: one quiet pill above the composer that says how many crew
 * threads are working ("⠿ 3 crew working · Overview →") and opens the Overview. It lives in the
 * floating pill strip, so it never moves the composer.
 */
export function CrewWorkingPill({
  count,
  leaving,
  onOpen,
}: {
  count: number;
  leaving?: boolean;
  onOpen: () => void;
}): React.JSX.Element {
  return (
    <Button variant="ghost"
      type="button"
      data-slot="crew-working"
      onClick={onOpen}
      aria-hidden={leaving || undefined}
      tabIndex={leaving ? -1 : undefined}
      title="Open the Overview"
      className={cn(DOCK_PILL_CLASS, leaving ? "glass-sink-out" : "glass-rise-in")}
    >
      <DotGridLoader shape="sweep_3x3" size={10} label="Crew working" className="text-muted-foreground-1" />
      <span className="inline-flex items-baseline gap-1 text-foreground/90">
        <NumberRoll value={count} className="tabular-nums" />
        <span>crew working</span>
      </span>
      <span aria-hidden="true" className="text-muted-foreground-3">·</span>
      <span className="inline-flex items-center gap-0.5 text-muted-foreground-2">
        Overview
        <ArrowRight className="size-3" aria-hidden="true" />
      </span>
    </Button>
  );
}
