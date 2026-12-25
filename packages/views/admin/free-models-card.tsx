import * as React from "react";
import type { BillingAccount } from "@ton618/core";
import { formatMicros } from "./admin-format";
import { AdminCard, Meter } from "./admin-shared";

/** Operator only: what all calls of Official models cost this month, whoever paid, against the cap of the service. */
export function FreeModelsCard({ service }: { service: NonNullable<BillingAccount["modelFreeService"]> }): React.JSX.Element {
  const { capMicros, usedMicros, heldMicros, resetsAt } = service;
  // UTC, like in Settings > Usage: the month begins at the same time for everybody.
  const again = new Date(resetsAt).toLocaleDateString("en-US", { month: "short", day: "numeric", year: "numeric", timeZone: "UTC" });
  return (
    <AdminCard title="Official models" aside={`Whole service · starts again ${again}`}>
      <div data-slot="free-models-service" className="flex flex-col gap-1.5">
        <div className="flex items-baseline justify-between gap-3 text-caption tabular-nums">
          <span className="text-foreground">{formatMicros(usedMicros)} of {formatMicros(capMicros)} spent</span>
          {heldMicros > 0 && <span className="text-muted-foreground-2">{formatMicros(heldMicros)} held by calls that run now</span>}
        </div>
        <Meter share={capMicros > 0 ? usedMicros / capMicros : 0} />
      </div>
    </AdminCard>
  );
}
