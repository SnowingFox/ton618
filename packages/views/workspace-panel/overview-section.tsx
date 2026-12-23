import * as React from "react";
import { ArrowUpRight } from "lucide-react";
import { Pressable, cn } from "@ton618/ui";
import { CollapsibleGroup, SectionHeader, type SectionHeaderProps } from "./panel-section";

interface OverviewSectionProps extends Pick<SectionHeaderProps, "label" | "count" | "actions" | "data-section"> {
  "data-slot"?: string;
  /** Only a settled, empty result has no panel. Errors and loading rows stay reachable. */
  empty?: boolean;
  className?: string;
  children: React.ReactNode;
}

export function OverviewSection({
  label,
  count,
  actions,
  empty = count === 0,
  className,
  children,
  ...attributes
}: OverviewSectionProps) {
  const id = React.useId();
  // Keep the user's choice independent of live counts and background refreshes.
  const [collapsed, setCollapsed] = React.useState(false);
  const open = !empty && !collapsed;
  return (
    <section {...attributes} className={cn("flex min-w-0 flex-col", className)}>
      <SectionHeader
        label={label}
        count={count}
        actions={actions}
        open={open}
        controls={id}
        disabled={empty}
        onToggle={() => setCollapsed((value) => !value)}
      />
      <CollapsibleGroup id={id} open={open}>
        {!empty && <div className="flex min-w-0 flex-col pt-0.5">{children}</div>}
      </CollapsibleGroup>
    </section>
  );
}

export function OverviewOpenAction({ label, onOpen }: { label: string; onOpen: () => void }) {
  return (
    <Pressable
      type="button"
      title={label}
      aria-label={label}
      onClick={onOpen}
      className="grid size-6 place-items-center rounded text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
    >
      <ArrowUpRight aria-hidden className="size-3.5" />
    </Pressable>
  );
}
