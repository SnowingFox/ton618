import * as React from "react";
import { cn } from "@ton618/ui";

/** Why the computer (or the cloud) picked above doesn't fit the project. It has to be changed first. */
export function PlaceProblem({ children, className }: { children?: string; className?: string }): React.JSX.Element | null {
  if (!children) return null;
  return (
    <p role="alert" data-slot="place-problem" className={cn("text-micro text-destructive", className)}>
      {children}.
    </p>
  );
}
