import * as React from "react";
import { ImagePlus, Shuffle } from "lucide-react";
import type { CaptainAvatar as CaptainAvatarValue } from "@ton618/core";
import { Button, Popover, PopoverContent, PopoverTrigger, cn } from "@ton618/ui";
import {
  CAPTAIN_BACKGROUNDS,
  CaptainAvatar,
  captainAvatarRadius,
} from "./captain-avatar";
import { PIXEL_FACES } from "./pixel-faces";

function pickOther<T>(items: readonly T[], current: (item: T) => boolean): T {
  const pool = items.filter((item) => !current(item));
  const from = pool.length > 0 ? pool : items;
  return from[Math.floor(Math.random() * from.length)]!;
}

/**
 * Centered avatar picker trigger (pixel faces + background swatches + shuffle).
 * Trigger matches CaptainAvatar's exact width, height, and corner radius so focus rings sit
 * symmetrically on all four sides with zero baseline offset (TON-242).
 */
export function AvatarEditor({
  avatar,
  name,
  onChange,
  size = 72,
}: {
  avatar: CaptainAvatarValue;
  name: string;
  onChange: (next: CaptainAvatarValue) => void;
  /** Avatar size in px (80 in New Workstream, 72 in New Captain, 48 in settings header). */
  size?: number;
}): React.JSX.Element {
  const background = avatar.background || CAPTAIN_BACKGROUNDS[0]!.value;
  const radius = captainAvatarRadius(size);

  const shuffle = () => {
    const face = pickOther(
      PIXEL_FACES,
      (f) => avatar.kind === "pixel" && avatar.value === f.id,
    );
    const bg = pickOther(CAPTAIN_BACKGROUNDS, (b) => b.value === avatar.background);
    onChange({ kind: "pixel", value: face.id, background: bg.value });
  };

  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            aria-label="Change avatar"
            data-slot="avatar-editor-trigger"
            style={{ width: size, height: size, borderRadius: radius }}
            className="group/avatar relative inline-flex shrink-0 items-center justify-center border-0 p-0 hover:bg-transparent focus-visible:border-transparent focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:ring-offset-2 focus-visible:ring-offset-popover transition-transform duration-150 hover:scale-[1.02] active:scale-[0.98] motion-reduce:transform-none"
          />
        }
      >
        <CaptainAvatar avatar={avatar} name={name || "Captain"} size={size} />
        <span className="pointer-events-none absolute -right-1 -bottom-1 grid size-5 place-items-center rounded-full border-[0.5px] border-border-2 bg-popover text-muted-foreground-2 shadow-plate transition-colors duration-150 group-hover/avatar:border-border-3 group-hover/avatar:text-foreground sm:size-6">
          <ImagePlus className="size-3" aria-hidden="true" />
        </span>
      </PopoverTrigger>
      <PopoverContent align="center" className="w-80 gap-2 p-2 flat-overlay">
        <div className="flex h-6 items-center justify-between gap-2 pl-1">
          <span className="text-micro text-muted-foreground-2">Face</span>
          <Button type="button" variant="ghost" size="xs" onClick={shuffle}>
            <Shuffle aria-hidden="true" />
            Shuffle
          </Button>
        </div>
        <div role="radiogroup" aria-label="Face" className="grid grid-cols-8 gap-1">
          {PIXEL_FACES.map((face) => {
            const selected = avatar.kind === "pixel" && avatar.value === face.id;
            return (
              <Button
                key={face.id}
                type="button"
                variant="ghost"
                role="radio"
                aria-checked={selected}
                title={face.label}
                onClick={() =>
                  onChange({ kind: "pixel", value: face.id, background })
                }
                className={cn(
                  "h-auto aspect-square w-full p-0 rounded-md hover:bg-secondary",
                  selected && "bg-secondary-hover ring-1 ring-ring/45",
                )}
              >
                <CaptainAvatar
                  avatar={{ kind: "pixel", value: face.id, background }}
                  name={face.label}
                  size={28}
                />
              </Button>
            );
          })}
        </div>

        <div className="flex flex-col gap-1.5 border-t-[0.5px] border-border-1 pt-2">
          <span className="pl-1 text-micro text-muted-foreground-2">Background</span>
          <div role="radiogroup" aria-label="Background" className="grid grid-cols-8 gap-1">
            {CAPTAIN_BACKGROUNDS.map((bg) => {
              const selected = avatar.background === bg.value;
              return (
                <Button
                  key={bg.id}
                  type="button"
                  variant="ghost"
                  role="radio"
                  aria-checked={selected}
                  title={bg.label}
                  aria-label={bg.label}
                  onClick={() => onChange({ ...avatar, background: bg.value })}
                  className="h-6 w-full p-0 rounded-md hover:bg-secondary"
                >
                  <span
                    className={cn(
                      "size-4 rounded-[4px] shadow-[inset_0_0_0_0.5px_oklch(0%_0_0/0.16)] transition-transform duration-150",
                      selected && "ring-2 ring-foreground/60 ring-offset-1 ring-offset-popover",
                    )}
                    style={{ background: bg.value }}
                  />
                </Button>
              );
            })}
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}
