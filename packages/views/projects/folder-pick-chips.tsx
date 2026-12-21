import * as React from "react";
import { AlertTriangle, FolderGit2, MoreHorizontal, X } from "lucide-react";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  PROPERTY_CHIP_STATIC,
  Pressable,
  cn,
} from "@ton618/ui";
import { basenameOfPath } from "./new-project-model";

/**
 * The picked Git folders as removable chips above the folder browser (TON-194), in selection order.
 * The first is the primary (the thread working directory) and says so; any chip can become primary
 * from its ⋯ menu. A folder inside another picked folder carries a quiet warning.
 */
export function FolderPickChips({
  picks,
  nested,
  primaryLabel,
  onRemove,
  onMakePrimary,
}: {
  picks: readonly string[];
  nested: ReadonlyMap<string, string>;
  /** Shown on the first chip; undefined when adding to a project (its primary stays). */
  primaryLabel?: string;
  onRemove: (path: string) => void;
  onMakePrimary: (path: string) => void;
}): React.JSX.Element {
  return (
    <div
      data-slot="folder-pick-chips"
      className="flex flex-wrap gap-1.5 border-b-[0.5px] border-border-1 px-4 py-2.5"
    >
      {picks.map((p, i) => {
        const overlap = nested.get(p);
        const primary = i === 0 && Boolean(primaryLabel);
        return (
          <span
            key={p}
            data-slot="folder-pick-chip"
            title={overlap ? `Overlaps ${overlap}` : p}
            className={cn(
              PROPERTY_CHIP_STATIC,
              "h-6 max-w-[220px] gap-1 pr-0.5 pl-1.5 font-normal",
            )}
          >
            {overlap ? (
              <AlertTriangle
                className="size-3 shrink-0 text-warning-fg"
                aria-label={`Inside ${overlap}`}
              />
            ) : (
              <FolderGit2 className="size-3 shrink-0 text-muted-foreground-2" />
            )}
            <span className="min-w-0 truncate">{basenameOfPath(p) || p}</span>
            {primary && (
              <span className="shrink-0 text-micro text-muted-foreground-2">
                {primaryLabel}
              </span>
            )}
            {primaryLabel && picks.length > 1 && !primary ? (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Pressable
                      type="button"
                      aria-label={`More for ${basenameOfPath(p)}`}
                      className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-[3px] text-muted-foreground-2 outline-none hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary"
                    />
                  }
                >
                  <MoreHorizontal className="size-3" />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="w-44">
                  <DropdownMenuItem onClick={() => onMakePrimary(p)}>
                    Make primary
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    variant="destructive"
                    onClick={() => onRemove(p)}
                  >
                    Remove
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            ) : (
              <Pressable
                type="button"
                aria-label={`Remove ${basenameOfPath(p)}`}
                onClick={() => onRemove(p)}
                className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-[3px] text-muted-foreground-2 outline-none hover:bg-secondary hover:text-foreground"
              >
                <X className="size-3" />
              </Pressable>
            )}
          </span>
        );
      })}
    </div>
  );
}
