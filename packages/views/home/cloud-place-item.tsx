import * as React from "react";
import { Check, Cloud } from "lucide-react";
import type { CloudConfig } from "@ton618/core";
import { DropdownMenuItem, Skeleton } from "@ton618/ui";
import { sandboxesPath } from "../cloud/cloud-model";
import { useNavigation } from "../navigation";

/**
 * The Cloud entry of the place menu (TON-204): one row, no size picker (size lives in the
 * project's setup). When the server has no provider it reads "Cloud · not set up", muted.
 */
export function CloudPlaceItem({
  config,
  loading,
  selected,
  unavailable,
  onSelect,
}: {
  config: CloudConfig | undefined;
  loading: boolean;
  selected: boolean;
  /** Why the project can't run there. */
  unavailable?: string;
  onSelect: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  if (loading) {
    return (
      <div aria-hidden className="flex h-8 items-center gap-2 px-2">
        <Cloud className="size-3.5 shrink-0 text-muted-foreground-3" />
        <Skeleton className="h-3 w-24 rounded-[3px]" />
      </div>
    );
  }
  if (!config?.enabled || unavailable) {
    return (
      <DropdownMenuItem disabled data-slot="cloud-place-off" className="text-muted-foreground-2">
        <Cloud className="size-3.5 shrink-0 text-muted-foreground-3" />
        <span className="flex-1">Cloud</span>
        <span className="text-micro text-muted-foreground-3">{config?.enabled ? unavailable : "not set up"}</span>
      </DropdownMenuItem>
    );
  }
  const running = config.running > 0 ? `${config.running} running` : "";
  return (
    <>
      <DropdownMenuItem data-slot="cloud-place" onClick={onSelect}>
        <Cloud className="size-3.5 shrink-0 text-muted-foreground-1" />
        <span className="flex-1 font-medium text-foreground">Cloud</span>
        {running && <span className="text-micro text-muted-foreground-2 tabular-nums">{running}</span>}
        {selected && <Check className="size-3.5 shrink-0 text-foreground" />}
      </DropdownMenuItem>
      {config.running > 0 && (
        <DropdownMenuItem
          onClick={() => nav.push(sandboxesPath())}
          className="pl-7 text-micro text-muted-foreground-2 hover:text-foreground"
        >
          Your sandboxes
        </DropdownMenuItem>
      )}
    </>
  );
}
