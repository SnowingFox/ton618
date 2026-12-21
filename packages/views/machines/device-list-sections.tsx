/**
 * Pieces of the Devices list below the toolbar (TON-331, Capy issues.html anatomy): the
 * transparent collapsible section header, the Cloud Sandbox row and the empty state.
 */
import * as React from "react";
import { ChevronRight, Plus } from "lucide-react";
import type { CloudConfig } from "@ton618/core";
import { Button, Pressable, cn } from "@ton618/ui";
import { AppLink } from "../navigation";
import { CloudSizePicker } from "../cloud/cloud-size-picker";
import { DeviceKindBadge, DeviceStatus } from "./device-badges";
import { DeviceIllustration } from "./device-illustrations";

/**
 * A section of the list. The header is transparent at rest (no grey bar), a 12px medium label
 * with a small chevron and a muted count; hover and keyboard focus show a faint row wash.
 */
export function DeviceGroup({
  title,
  count,
  children,
}: React.PropsWithChildren<{ title: string; count?: number }>): React.JSX.Element | null {
  const [open, setOpen] = React.useState(true);
  if (count === 0) return null;
  return (
    <section aria-label={title} data-slot="device-group" className="mt-4 first:mt-1">
      <Pressable
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="group/section flex h-7 w-full items-center gap-1.5 rounded-[6px] px-2.5 text-left text-caption font-medium text-muted-foreground-1 transition-colors duration-100 hover:bg-row-hover hover:text-foreground focus-visible:bg-row-hover"
      >
        <ChevronRight
          aria-hidden
          className={cn(
            "-ml-0.5 size-3 text-muted-foreground-3 transition-transform duration-150 group-hover/section:text-muted-foreground-1",
            open && "rotate-90",
          )}
        />
        {title}
        {count !== undefined && <span className="font-normal text-muted-foreground-3 tabular-nums">{count}</span>}
      </Pressable>
      {open && <div className="mt-0.5 flex flex-col">{children}</div>}
    </section>
  );
}

/** The Cloud Sandbox, built like a device row: badge, name, size picker, status, History. */
export function CloudDevicesRow({ config }: { config: CloudConfig }): React.JSX.Element {
  const provider = config.provider;
  return (
    <div
      data-slot="devices-cloud-row"
      className="flex h-11 min-w-0 items-center gap-2.5 rounded-[6px] px-2.5 transition-colors duration-100 hover:bg-row-hover"
    >
      <DeviceKindBadge kind="cloud" />
      <span className="flex min-w-0 flex-1 items-center gap-2">
        <span className="shrink-0 truncate text-label font-medium text-foreground">Cloud Sandbox</span>
        <CloudSizePicker config={config} />
      </span>
      <span className="flex shrink-0 items-center gap-3">
        {provider?.available && <DeviceStatus online label="Available" className="w-[72px] max-sm:hidden" />}
        {provider && !provider.available && (
          <span className="max-w-[40vw] truncate text-caption text-warning-fg">{provider.problem || "Unavailable"}</span>
        )}
        <AppLink
          to="/devices/cloud"
          className="-mr-1 inline-flex h-7 shrink-0 items-center justify-end gap-1 rounded-[6px] px-1.5 text-caption text-muted-foreground-2 transition-colors duration-100 hover:bg-secondary hover:text-foreground sm:w-[127px]"
        >
          History <ChevronRight className="size-3.5 text-muted-foreground-3" />
        </AppLink>
      </span>
    </div>
  );
}

export function NoDeviceRow({ onAddDevice }: { onAddDevice: () => void }): React.JSX.Element {
  return (
    <div
      data-slot="no-device"
      className="flex min-h-[50vh] flex-col items-center justify-center gap-2 px-3 text-center"
    >
      <DeviceIllustration kind="empty" className="mb-1 h-16 w-24 text-muted-foreground-1" />
      <p className="text-label font-medium text-foreground">No devices yet</p>
      <p className="max-w-[300px] text-caption text-muted-foreground-2">
        Connect a computer or server and run threads on it.
      </p>
      <Button variant="plate" size="sm" className="mt-2" onClick={onAddDevice}>
        <Plus /> Add a device
      </Button>
    </div>
  );
}
