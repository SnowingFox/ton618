/**
 * Onboarding "Bring a model subscription": Magpie as the first, recommended row (owner,
 * TON-196 follow-up 「这里也引导 magpie 吧」). Same anatomy as the rows below it: icon tile,
 * title, muted subtitle, one outline action. "Set up Magpie" opens the guide sheet (device
 * first when there is none, then install Magpie, then waiting → found). Once Magpie is found it
 * reads as connected with a muted check and no action, like the other found rows.
 */
import * as React from "react";
import { Check } from "lucide-react";
import { Button, IconTile, MagpieAppIcon, Pill } from "@galaxia/ui";

export function MagpieOnboardingRow({
  found,
  onSetUp,
}: {
  found: boolean;
  onSetUp: () => void;
}): React.JSX.Element {
  return (
    <div data-slot="onboarding-magpie" data-found={found ? "true" : "false"} className="flex items-center justify-between gap-3 px-4 py-3">
      <div className="flex min-w-0 items-center gap-3">
        <IconTile className="overflow-hidden bg-transparent">
          <MagpieAppIcon size={32} className="rounded-md ring-[0.5px] ring-border-2" />
        </IconTile>
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-2">
            <span className="shrink-0 text-label font-medium text-foreground">Magpie</span>
            {!found && (
              <Pill size="sm" className="max-sm:hidden">
                Recommended
              </Pill>
            )}
          </span>
          <span className="line-clamp-2 text-caption text-muted-foreground-2 sm:line-clamp-1">
            {found
              ? "Connected · your plans are relayed from your device"
              : "Use your Claude, ChatGPT and other plans through one local relay"}
          </span>
        </div>
      </div>
      {found ? (
        <span className="flex shrink-0 items-center gap-1 text-caption text-muted-foreground-2">
          <Check className="size-3.5" />
          <span className="max-sm:sr-only">Connected</span>
        </span>
      ) : (
        <Button type="button" variant="outline" size="xs" onClick={onSetUp} className="shrink-0">
          Set up Magpie
        </Button>
      )}
    </div>
  );
}
