import * as React from "react";
import { Check, ImagePlus, Shuffle, Sparkles } from "lucide-react";
import { newId, type CaptainAvatar as CaptainAvatarValue } from "@ton618/core";
import {
  Button,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import {
  CAPTAIN_BACKGROUNDS,
  CaptainAvatar,
  captainAvatarRadius,
  defaultCaptainAvatar,
} from "./captain-avatar";
import { isNameSeed } from "./captain-avatar-model";
import { PIXEL_FACE_GROUPS, getPixelFace } from "./pixel-faces";

function AvatarChoice({
  label,
  selected,
  onClick,
  children,
}: {
  label: string;
  selected: boolean;
  onClick: () => void;
  children: React.ReactNode;
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            aria-label={label}
            aria-pressed={selected}
            onClick={onClick}
            className={cn(
              "h-auto w-8 justify-self-center rounded-lg border-0 p-0 ring-offset-2 ring-offset-popover hover:ring-2 hover:ring-foreground/30 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-foreground/70",
              selected && "ring-2 ring-foreground hover:ring-foreground",
            )}
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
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
  onMatchName,
  matchingName,
  onBackgroundChange,
  size = 72,
}: {
  avatar: CaptainAvatarValue;
  name: string;
  onChange: (next: CaptainAvatarValue) => void;
  onMatchName?: () => void;
  matchingName?: boolean;
  onBackgroundChange?: (color: string) => void;
  /** Avatar size in px (80 in New Workstream, 72 in New Captain, 48 in settings header). */
  size?: number;
}): React.JSX.Element {
  const background = avatar.background || CAPTAIN_BACKGROUNDS[0]!.value;
  const selectedFace = avatar.kind === "pixel" ? getPixelFace(avatar.value) : undefined;
  const radius = captainAvatarRadius(size);

  const byName = { ...defaultCaptainAvatar(name), background };
  const matches = matchingName ?? (avatar.kind === "pixel" && isNameSeed(avatar.value, name));
  const shuffle = () => onChange({ ...defaultCaptainAvatar(newId()), background });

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
      <PopoverContent
        align="center"
        className="flat-overlay w-[358px] max-w-[calc(100vw-1rem)] max-h-[var(--available-height)] gap-4 overflow-y-auto p-3.5"
      >
        <div className="flex items-center justify-between border-b-[0.5px] border-border-1 pb-2">
          <Button
            type="button"
            variant={matches ? "soft" : "ghost"}
            size="sm"
            aria-pressed={matches}
            onClick={onMatchName ?? (() => onChange(byName))}
          >
            {matches ? <Check aria-hidden="true" /> : <Sparkles aria-hidden="true" />}
            Match name
          </Button>
          <Button type="button" variant="ghost" size="sm" onClick={shuffle}>
            <Shuffle aria-hidden="true" />
            Shuffle
          </Button>
        </div>
        {PIXEL_FACE_GROUPS.map(({ label, faces }) => (
          <div key={label} role="group" aria-label={label} className="flex flex-col gap-2">
            <span className="px-1 text-caption font-medium">{label}</span>
            <div className="grid grid-cols-8 gap-y-3 max-[368px]:grid-cols-4">
              {faces.map((face) => (
                <AvatarChoice
                  key={face.id}
                  label={face.label}
                  selected={face === selectedFace}
                  onClick={() => onChange({ kind: "pixel", value: face.id, background })}
                >
                  <CaptainAvatar
                    avatar={{ kind: "pixel", value: face.id, background }}
                    name={face.label}
                    size={32}
                  />
                </AvatarChoice>
              ))}
            </div>
          </div>
        ))}
        <div
          role="group"
          aria-label="Background"
          className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3"
        >
          <span className="px-1 text-caption font-medium">Background</span>
          <div className="grid grid-cols-8 gap-y-3 max-[368px]:grid-cols-4">
            {CAPTAIN_BACKGROUNDS.map((bg) => (
              <AvatarChoice
                key={bg.id}
                label={bg.label}
                selected={background === bg.value}
                onClick={() => onBackgroundChange
                  ? onBackgroundChange(bg.value)
                  : onChange({ ...avatar, background: bg.value })
                }
              >
                <span className="grid h-6 w-full place-items-center rounded-lg" style={{ background: bg.value }}>
                  {background === bg.value && <Check className="size-3.5 text-white" aria-hidden="true" />}
                </span>
              </AvatarChoice>
            ))}
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}
