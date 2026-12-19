import * as React from "react";
import type { Flow } from "@ton618/core";
import {
  Button, DotGridLoader, cn } from "@ton618/ui";
import { IssueStatusGlyph } from "../entities";
import { isStepFinished, quietGlyphClass, stepIdleLabel, stepIdleTitle, stepRef } from "./flow-model";

/**
 * A flow whose steps don't depend on each other (TON-182), e.g. an outcome's task plan: one quiet
 * row per step (status glyph, title, the step's note and a neutral thread ref), like the outcome
 * Plan card. Real graphs keep the lane view. Clicking a row opens the step, as a job card does.
 */
export function FlowChecklist({
  flow,
  working,
  now = Date.now(),
  selectedKey,
  onSelect,
}: {
  flow: Pick<Flow, "steps">;
  /** Keys of the steps whose crew is working right now. */
  working: ReadonlySet<string>;
  /** Clock for the idle hint (TON-205); defaults to the render time. */
  now?: number;
  selectedKey?: string;
  onSelect?: (key: string) => void;
}): React.JSX.Element {
  const steps = React.useMemo(() => [...flow.steps].sort((a, b) => a.position - b.position), [flow.steps]);
  return (
    <ul data-slot="flow-checklist" className="flex min-w-0 flex-col">
      {steps.map((step) => {
        const finished = isStepFinished(step);
        const ref = stepRef(step);
        const note = step.note?.replace(/\s+/g, " ").trim() ?? "";
        const idle = stepIdleLabel(step, now, working.has(step.key));
        return (
          <li key={step.key}>
            <Button variant="ghost"
              type="button"
              data-step={step.key}
              data-selected={selectedKey === step.key || undefined}
              onClick={() => onSelect?.(step.key)}
              className={cn(
                "flex min-h-8 w-full min-w-0 items-center gap-2.5 rounded-md px-1.5 py-1 text-left outline-none transition-colors hover:bg-secondary/50 focus-visible:ring-2 focus-visible:ring-ring/40",
                selectedKey === step.key && "bg-secondary/60",
              )}
            >
              <IssueStatusGlyph status={step.status} size={13} className={quietGlyphClass(step.status)} />
              <span
                className={cn(
                  "min-w-0 shrink truncate text-caption",
                  finished ? "text-muted-foreground-2" : "text-foreground",
                  step.status === "needs_you" && "font-medium",
                )}
                title={step.title}
              >
                {step.title}
              </span>
              {note && <span className="min-w-0 flex-1 truncate text-caption text-muted-foreground-3">{note}</span>}
              {idle && (
                <span data-slot="step-idle" title={stepIdleTitle(step)} className="shrink-0 text-caption text-muted-foreground-3 tabular-nums">
                  {idle}
                </span>
              )}
              <span className="ml-auto flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2 tabular-nums">
                {working.has(step.key) && <DotGridLoader size={8} label="Working" className="text-foreground/60" />}
                {ref && <span className="font-mono text-micro">{ref}</span>}
              </span>
            </Button>
          </li>
        );
      })}
    </ul>
  );
}
