/**
 * The quiet scope switch in Add a device's footer (TON-190 look, restored in TON-340):
 * Personal | Workspace as two small text radios, then who can use the device. With Workspace,
 * that line opens a small popover to narrow it to specific people (TON-331 invites). The choice
 * applies to every way in.
 */
import * as React from "react";
import { ChevronDown } from "lucide-react";
import { Popover, PopoverContent, PopoverTrigger, Pressable, cn } from "@ton618/ui";
import { PERSONAL, type DeviceSharing } from "./device-access-controls";
import { DeviceAudienceRows, scopeCaption } from "./device-audience-controls";

type Scope = "personal" | "workspace";
const SCOPES: readonly Scope[] = ["personal", "workspace"];
const ARROWS = new Set(["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"]);

export function AddDeviceScope({
  value,
  onChange,
  canShare,
}: {
  value: DeviceSharing;
  onChange: (next: DeviceSharing) => void;
  canShare: boolean;
}): React.JSX.Element {
  const workspace = value.access !== "personal";
  const refs = React.useRef<Partial<Record<Scope, HTMLElement | null>>>({});
  const pick = (scope: Scope) => {
    if (scope === "personal" && workspace) onChange(PERSONAL);
    if (scope === "workspace" && !workspace && canShare) onChange({ access: "shared" });
  };
  return (
    <span className="flex min-w-0 items-center gap-2" data-slot="add-device-scope">
      <span
        role="radiogroup"
        aria-label="Scope"
        className="inline-flex shrink-0 items-center gap-0.5"
        onKeyDown={(e) => {
          if (!ARROWS.has(e.key)) return;
          e.preventDefault();
          const next: Scope = workspace ? "personal" : "workspace";
          if (next === "workspace" && !canShare) return;
          pick(next);
          refs.current[next]?.focus();
        }}
      >
        {SCOPES.map((scope) => {
          const checked = (scope === "workspace") === workspace;
          const disabled = scope === "workspace" && !canShare;
          return (
            <Pressable
              key={scope}
              ref={(el: HTMLElement | null) => {
                refs.current[scope] = el;
              }}
              role="radio"
              aria-checked={checked}
              tabIndex={checked ? 0 : -1}
              disabled={disabled}
              title={disabled ? "Only admins can share devices" : undefined}
              onClick={() => pick(scope)}
              className={cn(
                "h-6 rounded-md px-1.5 text-caption transition-colors duration-100 disabled:pointer-events-auto disabled:cursor-not-allowed disabled:opacity-40",
                checked ? "bg-row-hover text-foreground" : "text-muted-foreground-2 hover:text-foreground",
              )}
            >
              {scope === "personal" ? "Personal" : "Workspace"}
            </Pressable>
          );
        })}
      </span>
      {workspace ? (
        <AudiencePicker value={value} onChange={onChange} />
      ) : (
        <span className="truncate text-muted-foreground-3 max-sm:hidden">Only you can use it</span>
      )}
    </span>
  );
}

/** "Everyone in the workspace ⌄": opens Everyone / Specific people with the member picker. */
function AudiencePicker({
  value,
  onChange,
}: {
  value: DeviceSharing;
  onChange: (next: DeviceSharing) => void;
}): React.JSX.Element {
  const invited = value.access === "selected" ? (value.memberUserIds?.length ?? 0) : 0;
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Pressable
            data-slot="add-device-audience-trigger"
            className="inline-flex h-6 min-w-0 items-center gap-1 rounded-md px-1.5 text-caption text-muted-foreground-2 transition-colors duration-100 hover:bg-row-hover hover:text-foreground aria-expanded:bg-row-hover aria-expanded:text-foreground"
          />
        }
      >
        <span className="truncate">{scopeCaption(value.access)}</span>
        {invited > 0 && <span className="shrink-0 tabular-nums">· {invited}</span>}
        <ChevronDown className="size-3 shrink-0" />
      </PopoverTrigger>
      <PopoverContent
        data-slot="add-device-audience"
        // The palette sits high (top 18%, or the top of the phone sheet), so below the footer
        // is the roomier side. Flip above only when below is tighter; never jump sideways.
        side="bottom"
        align="start"
        sideOffset={8}
        collisionAvoidance={{ side: "flip", align: "shift", fallbackAxisSide: "none" }}
        // Short phones (TON-340 review M1): the popup never grows past the space Base UI
        // measured and the member list shrinks and scrolls, so search and the admin note stay
        // visible. If even the shortest list cannot fit, the whole popup scrolls instead.
        className="max-h-(--available-height) w-80 max-w-[calc(100vw-2rem)] gap-0 overflow-x-hidden overflow-y-auto overscroll-contain p-0"
      >
        <DeviceAudienceRows value={value} onChange={onChange} fit />
      </PopoverContent>
    </Popover>
  );
}
