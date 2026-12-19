import * as React from "react";
import { ChevronDown } from "lucide-react";
import { useSetCloudDefaultSize, type CloudConfig } from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
  toast,
} from "@ton618/ui";
import { cloudSizeLabel, formatCloudSizeSpec } from "./cloud-model";

/** Devices › Cloud. The API supplies the workspace permission and effective default. */
export function CloudSizePicker({ config }: { config: CloudConfig }): React.JSX.Element {
  const setSize = useSetCloudDefaultSize();
  const selected = config.defaultSize;
  const label = cloudSizeLabel({ size: selected }, config.sizes);
  if (!config.canSetDefaultSize || !config.sizes.length) {
    return <span className="truncate text-caption text-muted-foreground-1">{label}</span>;
  }

  const pick = (id: string) => {
    if (setSize.isPending || id === selected) return;
    // Selecting the deployment default removes a workspace override.
    setSize.mutate({ size: id === config.deploymentDefaultSize ? "" : id }, {
      onError: (error) => toast.error(error.message),
    });
  };

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button variant="ghost"
            type="button"
            data-slot="cloud-size-picker"
            aria-label={`Default cloud size: ${label}`}
            disabled={setSize.isPending}
            className="-mx-1 inline-flex h-7 min-w-0 cursor-pointer items-center gap-1 rounded-md px-1 text-caption text-muted-foreground-1 outline-none transition-colors hover:bg-row-hover hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25"
          />
        }
      >
        <span className="truncate">{label}</span>
        {setSize.isPending ? <DotGridLoader size={12} label="Saving" /> : <ChevronDown className="size-3 shrink-0" />}
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-80 max-w-[calc(100vw-24px)] flat-overlay">
        <DropdownMenuRadioGroup value={selected} onValueChange={pick} aria-label="Default cloud size">
          {config.sizes.map((size) => (
            <DropdownMenuRadioItem key={size.id} value={size.id} className="h-auto min-h-8 py-2">
              <span className="min-w-12 font-medium">{size.label}</span>
              <span className="text-caption text-muted-foreground-2 tabular-nums">{formatCloudSizeSpec(size)}</span>
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        <p className="px-2 py-1.5 text-micro text-muted-foreground-2">Applies to the next sandbox.</p>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
