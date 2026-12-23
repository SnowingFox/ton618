import * as React from "react";
import { ChevronRight, MemoryStick } from "lucide-react";
import { useCloudMemory } from "@ton618/core";
import { Pressable, Skeleton } from "@ton618/ui";
import { gbText } from "./cloud-model";

/**
 * The person's Cloud memory, as one line in the composer's Cloud popover. It names all their
 * sandboxes, because the "Memory" above it is this one's. Its place is kept while it loads.
 */
export function CloudMemoryLink({ enabled, onOpen }: { enabled: boolean; onOpen: () => void }): React.JSX.Element | null {
  const { data, isError } = useCloudMemory({ enabled });
  if (!data && isError) return null;
  return (
    <Pressable
      data-slot="footer-cloud-memory"
      onClick={onOpen}
      className="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-caption text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary"
    >
      <MemoryStick className="size-3.5 shrink-0 text-muted-foreground-3" />
      <span className="min-w-0 flex-1 truncate tabular-nums">
        {data ? (
          `All your sandboxes · ${gbText(data.usedMb)}${data.allowedMb > 0 ? ` of ${gbText(data.allowedMb)}` : ""} GB`
        ) : (
          <Skeleton className="inline-block h-3 w-44 align-middle" />
        )}
      </span>
      <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3" />
    </Pressable>
  );
}
