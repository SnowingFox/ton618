/**
 * Sharing controls used inside the Device settings drawer (TON-331): the Personal | Workspace
 * track, and the Everyone / Specific people choice as a radio group with one tab stop. Add a
 * device and the pairing dialogs keep `DeviceScope` from device-access-controls.
 */
import * as React from "react";
import { Check, Globe, LockKeyhole, Users } from "lucide-react";
import { Pressable, SegmentedControl, SegmentedControlItem, cn } from "@ton618/ui";
import { PERSONAL, type DeviceAccess, type DeviceSharing } from "./device-access-controls";
import { DeviceMemberPicker } from "./device-member-picker";

/** One line under the scope: who can use the device with this choice. */
export function scopeCaption(access: DeviceAccess): string {
  if (access === "personal") return "Only you";
  return access === "selected" ? "People you choose" : "Everyone in the workspace";
}

/** Personal | Workspace: the Capy segmented track with a raised card segment. */
export function DeviceScopeTrack({
  value,
  onChange,
}: {
  value: DeviceSharing;
  onChange: (next: DeviceSharing) => void;
}): React.JSX.Element {
  const personal = value.access === "personal";
  const item =
    "h-full rounded-[5px] px-3 data-[active]:dark:shadow-[var(--sh-plate),inset_0_1px_0_rgb(255_255_255/0.04)]";
  return (
    <SegmentedControl
      aria-label="Device scope"
      className="h-8 rounded-[7px] border-[0.5px] border-border-1 bg-secondary/75 p-[2px]"
    >
      <SegmentedControlItem active={personal} className={item} onClick={() => onChange(PERSONAL)}>
        <LockKeyhole /> Personal
      </SegmentedControlItem>
      <SegmentedControlItem
        active={!personal}
        className={item}
        onClick={() => personal && onChange({ access: "shared" })}
      >
        <Users /> Workspace
      </SegmentedControlItem>
    </SegmentedControl>
  );
}

export const AUDIENCE_OPTIONS = ["shared", "selected"] as const;
type Audience = (typeof AUDIENCE_OPTIONS)[number];

const AUDIENCE = {
  shared: { icon: Globe, title: "Everyone in workspace", hint: "Every current member can run threads on it." },
  selected: { icon: Users, title: "Specific people", hint: "Only the people you invite, plus admins." },
} as const;

/** Arrow keys move the selection through a radio group and wrap (WAI-ARIA radio pattern). */
export function nextAudience(current: Audience, key: string): Audience | null {
  const step = key === "ArrowDown" || key === "ArrowRight" ? 1 : key === "ArrowUp" || key === "ArrowLeft" ? -1 : 0;
  if (!step) return null;
  const i = AUDIENCE_OPTIONS.indexOf(current);
  return AUDIENCE_OPTIONS[(i + step + AUDIENCE_OPTIONS.length) % AUDIENCE_OPTIONS.length];
}

/**
 * Everyone in workspace | Specific people, as radio rows inside a card, with the member picker
 * under Specific people. Only the checked row is in the tab order; arrows move the selection.
 */
export function DeviceAudienceRows({
  value,
  onChange,
  fit = false,
}: {
  value: DeviceSharing;
  onChange: (next: DeviceSharing) => void;
  /** Inside a height-capped flex column (Add a device popover): the member list shrinks. */
  fit?: boolean;
}): React.JSX.Element {
  const refs = React.useRef<Partial<Record<Audience, HTMLElement | null>>>({});
  const checked: Audience = value.access === "selected" ? "selected" : "shared";
  const pick = (access: Audience) => {
    if (access === value.access) return;
    onChange(access === "selected" ? { access, memberUserIds: [] } : { access });
  };
  return (
    <>
      <div
        role="radiogroup"
        aria-label="Workspace visibility"
        className="flex shrink-0 flex-col p-1.5"
        onKeyDown={(e) => {
          const next = nextAudience(checked, e.key);
          if (!next) return;
          e.preventDefault();
          pick(next);
          refs.current[next]?.focus();
        }}
      >
        {AUDIENCE_OPTIONS.map((access) => {
          const active = checked === access;
          const { icon: Icon, title, hint } = AUDIENCE[access];
          return (
            <Pressable
              key={access}
              ref={(el: HTMLElement | null) => {
                refs.current[access] = el;
              }}
              role="radio"
              aria-checked={active}
              tabIndex={active ? 0 : -1}
              onClick={() => pick(access)}
              className="flex min-h-12 w-full items-center gap-3 rounded-[6px] px-2.5 py-2 text-left transition-colors duration-100 hover:bg-row-hover focus-visible:bg-row-hover"
            >
              <Icon
                aria-hidden
                className={cn("size-4 shrink-0", active ? "text-foreground" : "text-muted-foreground-2")}
                strokeWidth={1.6}
              />
              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className={cn("text-label", active ? "font-medium text-foreground" : "text-foreground/90")}>
                  {title}
                </span>
                <span className="text-caption text-muted-foreground-2">{hint}</span>
              </span>
              <Check
                aria-hidden
                className={cn(
                  "size-4 shrink-0 text-foreground transition-opacity duration-150",
                  active ? "opacity-100" : "opacity-0",
                )}
                strokeWidth={2}
              />
            </Pressable>
          );
        })}
      </div>
      {value.access === "selected" && (
        <DeviceMemberPicker
          ids={value.memberUserIds ?? []}
          onChange={(memberUserIds) => onChange({ access: "selected", memberUserIds })}
          fit={fit}
        />
      )}
    </>
  );
}
