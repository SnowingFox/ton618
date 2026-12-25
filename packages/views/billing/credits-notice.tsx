import * as React from "react";
import { ArrowUpRight, Info } from "lucide-react";
import { useCloudConfig } from "@ton618/core";
import { Button, cn } from "@ton618/ui";
import { openModelPicker } from "../model-picker/model-picker";
import { AppLink } from "../navigation";
import {
  creditsNeeds,
  creditsNoticeCopy,
  refusedAtTheCap,
  usageCreditsNotice,
  type CreditsContext,
} from "./credits-model";
import { useCreditsAccount, useLastError } from "./credits-account";
import { FundingSheet, toFundingNeeds } from "./funding-sheet";

/**
 * A calm line above the composer, shown only when the chosen model or machine is billed by
 * ton618 and the workspace can't pay for it (TON-92). Nothing for subscriptions, own keys,
 * own devices, or local and self-hosted servers. One action: add credits (or pick a plan).
 */
export function ComposerCreditsNotice({
  usesOfficialModel,
  runsOnCloud,
  onUseLocal,
  className,
}: CreditsContext & {
  /** Switch the composer to the user's own device (cloud notice alternative). */
  onUseLocal?: () => void;
  className?: string;
}): React.JSX.Element | null {
  const { account } = useCreditsAccount();
  // The last turn's own notice is right above.
  const saidAbove = refusedAtTheCap(useLastError());
  const [sheetOpen, setSheetOpen] = React.useState(false);
  const needs = creditsNeeds(account, { usesOfficialModel, runsOnCloud });
  const copy = creditsNoticeCopy(account, needs, saidAbove);
  if (!copy) return null;

  const alternative =
    copy.alternative?.kind === "own-model"
      ? { label: copy.alternative.label, onClick: () => openModelPicker() }
      : copy.alternative?.kind === "local" && onUseLocal
        ? { label: copy.alternative.label, onClick: onUseLocal }
        : null;

  return (
    <>
      <div
        role="status"
        data-slot="credits-notice"
        data-needs={needs.join(" ")}
        className={cn(
          "flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl border-[0.5px] border-border-2 bg-secondary/60 px-3.5 py-2.5 text-caption",
          className,
        )}
      >
        <Info className="size-4 shrink-0 text-muted-foreground-1" aria-hidden />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="font-medium text-foreground">{copy.title}</span>
          <span className="text-muted-foreground-1">{copy.body}</span>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {alternative && (
            <Button type="button" size="xs" variant={copy.actionLabel ? "ghost" : "outline"} onClick={alternative.onClick}>
              {alternative.label}
            </Button>
          )}
          {copy.actionLabel && (
            <Button type="button" size="xs" variant="outline" onClick={() => setSheetOpen(true)}>
              {copy.actionLabel}
            </Button>
          )}
        </div>
      </div>
      <FundingSheet
        open={sheetOpen}
        onOpenChange={setSheetOpen}
        needs={toFundingNeeds(needs)}
        onSwitchToLocal={onUseLocal}
      />
    </>
  );
}

/**
 * The Usage page line when a hosted workspace's credits are used up: what's paused, what
 * isn't, one action. Renders nothing otherwise (and nothing at all on self-hosted servers).
 */
export function UsageCreditsNotice({ className }: { className?: string }): React.JSX.Element | null {
  const { account, modelsLoading } = useCreditsAccount();
  const cloud = useCloudConfig();
  const notice = usageCreditsNotice(account, cloud.data?.enabled);
  // Not before Cloud's and the models' answers: the text would change under the reader's eyes.
  if (!notice || cloud.isLoading || modelsLoading) return null;
  return (
    <div
      role="status"
      data-slot="usage-credits-notice"
      className={cn(
        "flex flex-wrap items-center gap-x-3 gap-y-2 rounded-[var(--radius-card)] border-[0.5px] border-border-2 bg-secondary/60 px-4 py-3 text-caption",
        className,
      )}
    >
      <Info className="size-4 shrink-0 text-muted-foreground-1" aria-hidden />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="font-medium text-foreground">{notice.title}</span>
        <span className="text-muted-foreground-1">{notice.body}</span>
      </div>
      {notice.addCredits && (
        <AppLink
          to="/settings/billing"
          className="inline-flex h-6 shrink-0 items-center gap-1 rounded-md border-[0.5px] border-border-2 bg-background px-2 text-micro font-medium text-foreground transition-colors hover:bg-secondary"
        >
          Add credits
          <ArrowUpRight className="size-3" />
        </AppLink>
      )}
    </div>
  );
}
