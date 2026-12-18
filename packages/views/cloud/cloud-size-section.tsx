import * as React from "react";
import { Check } from "lucide-react";
import { useCloudConfig, useSetCloudDefaultSize, type CloudSize } from "@ton618/core";
import { DotGridLoader, SettingsCard, SettingsSection, Skeleton, cn, toast } from "@ton618/ui";
import { formatCloudCost, formatCloudSizeSpec } from "./cloud-model";

/**
 * Devices › Cloud › Default size (TON-209; Capy's machine-size picker is the reference): the
 * deployment's size ladder as rows (name, vCPU / RAM / disk, a price only when the operator set
 * rates), a check on the workspace's default. Owners and admins pick; everyone else reads it.
 * Precedence: a project's own "Cloud size" > this > the deployment default. A change applies to
 * the next sandbox; running ones keep their size.
 */
export function CloudSizeSection(): React.JSX.Element | null {
  const configQuery = useCloudConfig();
  const setSize = useSetCloudDefaultSize();
  const [pending, setPending] = React.useState<string | null>(null);
  const cfg = configQuery.data;

  if (configQuery.isLoading) {
    return (
      <SettingsSection title="Default size" description="New cloud sandboxes use this size unless a project sets its own.">
        <SettingsCard>
          {[0, 1].map((i) => (
            <div key={i} aria-hidden className="flex h-12 items-center gap-3 px-3.5">
              <Skeleton className="h-3.5 w-16 rounded-[3px]" />
              <Skeleton className="h-3 w-40 rounded-[3px]" />
            </div>
          ))}
        </SettingsCard>
      </SettingsSection>
    );
  }
  if (!cfg?.enabled || cfg.sizes.length === 0) return null;

  const selected = cfg.workspaceDefaultSize || cfg.deploymentDefaultSize || cfg.defaultSize;
  const canSet = Boolean(cfg.canSetDefaultSize);
  const pick = (size: CloudSize) => {
    if (!canSet || setSize.isPending || size.id === selected) return;
    // Picking the deployment's own default clears the workspace override.
    const value = size.id === cfg.deploymentDefaultSize ? "" : size.id;
    setPending(size.id);
    setSize.mutate(
      { size: value },
      {
        onSuccess: () => toast.success(`New sandboxes use ${size.label}`),
        onError: (e) => toast.error(e.message),
        onSettled: () => setPending(null),
      },
    );
  };

  return (
    <SettingsSection
      title="Default size"
      description="New cloud sandboxes use this size unless a project sets its own in Setup environment."
    >
      <SettingsCard>
        <div role="radiogroup" aria-label="Default cloud sandbox size" data-slot="cloud-size-picker" className="flex flex-col">
          {cfg.sizes.map((size) => {
            const isSelected = size.id === selected;
            const rate = cfg.ratesSet && size.ratePerHourMicros ? `${formatCloudCost(size.ratePerHourMicros)}/h` : "";
            return (
              <button
                key={size.id}
                type="button"
                role="radio"
                aria-checked={isSelected}
                disabled={!canSet}
                data-size={size.id}
                onClick={() => pick(size)}
                className={cn(
                  "flex min-h-12 w-full items-center gap-3 border-b-[0.5px] border-border-1 px-3.5 py-2 text-left outline-none last:border-b-0",
                  canSet
                    ? "cursor-pointer transition-colors duration-100 hover:bg-row-hover focus-visible:bg-row-active"
                    : "cursor-default",
                )}
              >
                <span className="w-20 shrink-0 text-label font-medium text-foreground">{size.label}</span>
                <span className="min-w-0 flex-1 truncate text-caption text-muted-foreground-2 tabular-nums">
                  {formatCloudSizeSpec(size)}
                </span>
                {rate && <span className="shrink-0 text-caption text-muted-foreground-3 tabular-nums">{rate}</span>}
                {size.id === cfg.deploymentDefaultSize && !isSelected && (
                  <span className="hidden shrink-0 text-micro text-muted-foreground-3 sm:inline">server default</span>
                )}
                <span className="inline-flex size-4 shrink-0 items-center justify-center">
                  {pending === size.id ? (
                    <DotGridLoader size={9} label="Saving" className="text-muted-foreground-1" />
                  ) : isSelected ? (
                    <Check className="size-3.5 text-foreground" aria-label="Selected" />
                  ) : null}
                </span>
              </button>
            );
          })}
        </div>
      </SettingsCard>
      <p data-slot="cloud-size-note" className="px-1 pt-1.5 text-caption text-muted-foreground-3">
        Applies to the next sandbox; a running one keeps its size.
        {canSet ? "" : " Workspace owners and admins can change it."}
      </p>
    </SettingsSection>
  );
}
