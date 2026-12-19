import { ADMIN_ONLY_HINT } from "@galaxia/core";
import { cn } from "@galaxia/ui";

/**
 * The one quiet line under a workspace setting a member can read but not change (TON-126).
 * Same muted caption as the other read-only hints (lark access, captain settings); never red.
 */
export function AdminOnlyNote({ className }: { className?: string }): React.JSX.Element {
  return (
    <p data-slot="admin-only-note" className={cn("text-caption text-muted-foreground-3", className)}>
      {ADMIN_ONLY_HINT}
    </p>
  );
}
