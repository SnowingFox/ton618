import * as React from "react";
import { ChevronRight } from "lucide-react";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  cn,
} from "@ton618/ui";

/** Quiet collapsed section of a connect sheet ("Other ways to connect", "More options"). */
export function Disclosure({
  label,
  open,
  onOpenChange,
  children,
  className,
}: {
  label: string;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  children: React.ReactNode;
  className?: string;
}): React.JSX.Element {
  return (
    <Collapsible
      open={open}
      onOpenChange={onOpenChange ? (next) => onOpenChange(next) : undefined}
      className={cn("flex flex-col", className)}
    >
      <CollapsibleTrigger className="group -ml-1 flex w-fit cursor-pointer items-center gap-1 rounded-md px-1 py-0.5 text-[12.5px] font-medium text-muted-foreground-2 transition-colors outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25">
        <ChevronRight className="size-3.5 transition-transform duration-150 group-data-[panel-open]:rotate-90" />
        <span>{label}</span>
      </CollapsibleTrigger>
      <CollapsibleContent className="pt-3">{children}</CollapsibleContent>
    </Collapsible>
  );
}

/** One row inside "Other ways to connect": title, one muted line, an action on the right. */
export function OtherWayRow({
  title,
  detail,
  action,
  children,
}: {
  title: string;
  detail?: React.ReactNode;
  action?: React.ReactNode;
  children?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex flex-col gap-2 py-3 first:pt-0 last:pb-0">
      <div className="flex items-center justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-[13px] font-medium text-foreground">{title}</span>
          {detail && (
            <span className="text-[12px] text-muted-foreground-2">{detail}</span>
          )}
        </div>
        {action}
      </div>
      {children}
    </div>
  );
}
