import * as React from "react";
import { Gauge, Plug, Plus, Star } from "lucide-react";
import type {
  EffortLevel,
  ModelCatalogEntry,
  ModelConnectTarget,
  QuotaStatus,
} from "@ton618/core";
import {
  BayerDitherCanvas,
  EffortSlider,
  ProviderLogo,
  QuotaSegments,
  Switch,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  formatResetTime,
} from "@ton618/ui";
import {
  formatContextCompact,
  formatUsdPer1M,
  getEffortLabel,
  getModelRouteMeta,
  resolveModelBrandLogo,
} from "../common/format";
import { modelEntryKey } from "./model-compat";
import { resolveQuotaRows } from "./model-quota";

export interface ModelDetailCardProps {
  model: ModelCatalogEntry;
  /** Other routes serving the same model (e.g. Subscription vs Magpie channels). */
  alternateRoutes: readonly ModelCatalogEntry[];
  quota?: QuotaStatus;
  effort: EffortLevel;
  fastMode: boolean;
  isFavorite: boolean;
  onEffortChange: (effort: EffortLevel) => void;
  onFastModeChange: (fastMode: boolean) => void;
  onSelectRoute: (entry: ModelCatalogEntry) => void;
  onToggleFavorite: () => void;
  /** Opens Settings → Models for a disabled entry (no connection, or Official unavailable). */
  onConnect?: (target: ModelConnectTarget) => void;
  /** Render flat inside a popover or mobile sheet (no outer floating border/height animation). */
  embedded?: boolean;
  /** Larger touch hit targets for phones. */
  touch?: boolean;
  /** Whether the hosting popover is open (pauses subtle dither animations when false). */
  active?: boolean;
  className?: string;
  style?: React.CSSProperties;
}

const ROW = "flex items-baseline justify-between gap-2 px-2 text-xs";
const MUTED = "text-muted-foreground-2";
const SECTION_LABEL =
  "mt-1 flex min-h-[22px] items-center justify-between px-2 text-xs font-medium text-muted-foreground-2";

function Separator(): React.JSX.Element {
  return <div aria-hidden="true" className="-mx-1 my-1 h-px shrink-0 bg-border-1" />;
}

function SpecRow({
  label,
  children,
}: {
  label: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className={ROW}>
      <span className={MUTED}>{label}</span>
      <span className="min-w-0 truncate font-medium text-foreground tabular-nums">
        {children}
      </span>
    </div>
  );
}

function clampEffort(
  efforts: readonly EffortLevel[],
  effort: EffortLevel,
): EffortLevel {
  if (efforts.includes(effort)) return effort;
  return efforts[Math.min(efforts.length - 1, 2)] ?? efforts[0] ?? "high";
}

function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    window.matchMedia?.("(prefers-reduced-motion: reduce)").matches === true
  );
}

/**
 * Side detail card for the model picker. In floating mode it stays mounted while
 * the pointer moves across rows: only the inner content re-renders (with a short
 * opacity settle), and the outer height animates smoothly. In `embedded` mode it
 * renders inline inside a narrow desktop popover or mobile full-screen sheet.
 */
export function ModelDetailCard({
  model,
  alternateRoutes,
  quota,
  effort,
  fastMode,
  isFavorite,
  onEffortChange,
  onFastModeChange,
  onSelectRoute,
  onToggleFavorite,
  onConnect,
  embedded = false,
  touch = false,
  active = true,
  className,
  style,
}: ModelDetailCardProps): React.JSX.Element {
  const innerRef = React.useRef<HTMLDivElement>(null);
  const contentRef = React.useRef<HTMLDivElement>(null);
  const [height, setHeight] = React.useState<number | undefined>(undefined);
  const identity = modelEntryKey(model);
  const lastIdentity = React.useRef(identity);

  React.useLayoutEffect(() => {
    if (embedded) {
      setHeight(undefined);
      return;
    }
    const el = innerRef.current;
    if (!el) return;
    const measure = () => setHeight(el.offsetHeight);
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [embedded]);

  React.useLayoutEffect(() => {
    if (lastIdentity.current === identity) return;
    lastIdentity.current = identity;
    const el = contentRef.current;
    if (!el || prefersReducedMotion() || typeof el.animate !== "function") return;
    el.animate([{ opacity: 0.45 }, { opacity: 1 }], {
      duration: 160,
      easing: "cubic-bezier(0, 0, 0.2, 1)",
    });
  }, [identity]);

  const efforts = model.efforts ?? [];
  const effectiveEffort = efforts.length > 0 ? clampEffort(efforts, effort) : effort;
  const { rows: quotaRows, earliestReset } = resolveQuotaRows(quota);
  const resetDisplay = formatResetTime(earliestReset);
  const routeMeta = getModelRouteMeta(model);
  const runsOn =
    model.routeKind === "magpie" && routeMeta !== "Magpie"
      ? `${model.routeLabel} · ${routeMeta}`
      : model.routeLabel;
  const disabled = model.disabled === true;
  // A disabled entry can't run: no reasoning / fast controls until it is connected.
  const hasControls = !disabled && (efforts.length > 1 || model.supportsFast === true);
  const maker = model.maker ?? (model.routeKind === "official" ? model.provider : "");

  return (
    <div
      data-slot="picker-detail-card"
      data-embedded={embedded || undefined}
      style={embedded ? style : { ...style, height }}
      className={cn(
        embedded
          ? "text-popover-foreground"
          : "overflow-hidden rounded-(--radius-overlay) border-[0.5px] border-border-2 bg-popover text-popover-foreground shadow-[var(--sh-overlay)] transition-[height] duration-200 ease-out motion-reduce:transition-none",
        className,
      )}
    >
      <div ref={innerRef} className="relative flex flex-col p-1 text-label">
        {!embedded && (
          <div className="pointer-events-none absolute inset-x-0 top-0 h-16 overflow-hidden rounded-t-(--radius-overlay)">
            <BayerDitherCanvas
              from={0}
              to={0.55}
              start={0.5}
              slant={-0.45}
              matrix="8x8"
              twinkle
              active={active}
              className="inset-x-0 top-0 h-16 w-full text-primary opacity-40 [mask-image:linear-gradient(to_bottom,black,transparent)]"
            />
          </div>
        )}

        <div ref={contentRef} className="relative flex flex-col">
          <div className="flex h-(--h-menu-row) items-center gap-2 px-2 font-medium text-foreground">
            <ProviderLogo provider={resolveModelBrandLogo(model)} size={14} />
            <span className="min-w-0 truncate">{model.name}</span>
          </div>

          <div className="flex flex-col gap-1 pt-0.5 pb-1.5">
            <SpecRow label="Context">{formatContextCompact(model.contextWindow)}</SpecRow>
            {alternateRoutes.length < 2 && <SpecRow label="Runs on">{runsOn}</SpecRow>}
            {maker && model.providerModelId && (
              <SpecRow label="ID">{model.providerModelId}</SpecRow>
            )}
            {model.pricing?.inputPer1M !== undefined && (
              <SpecRow label="Input per 1M">{formatUsdPer1M(model.pricing.inputPer1M)}</SpecRow>
            )}
            {model.pricing?.cacheReadPer1M !== undefined && (
              <SpecRow label="Cached input per 1M">
                {formatUsdPer1M(model.pricing.cacheReadPer1M)}
              </SpecRow>
            )}
            {model.pricing?.outputPer1M !== undefined && (
              <SpecRow label="Output per 1M">{formatUsdPer1M(model.pricing.outputPer1M)}</SpecRow>
            )}
            {model.priceNote && (
              <p className="px-2 text-micro text-muted-foreground-2">{model.priceNote}</p>
            )}
            {model.byok && <SpecRow label="Own key">Supported</SpecRow>}
            {quota?.planTier && <SpecRow label="Plan">{quota.planTier}</SpecRow>}
            {quotaRows.map((row) => (
              <div key={row.id} className="flex items-center justify-between gap-2 px-2 text-xs">
                <span className={cn("min-w-0 truncate", MUTED)}>{row.label} left</span>
                <span className="flex shrink-0 items-center gap-1.5 font-medium tabular-nums text-foreground">
                  <QuotaSegments percent={row.leftPercent} />
                  <span className="w-8 text-right">{row.leftPercent}%</span>
                </span>
              </div>
            ))}
            {resetDisplay && <SpecRow label="Resets">{resetDisplay}</SpecRow>}
            {quota?.balance && <SpecRow label="Balance">{quota.balance}</SpecRow>}
          </div>

          {hasControls && <Separator />}

          {!disabled && efforts.length > 1 && (
            <>
              <div className={SECTION_LABEL}>
                <span>Reasoning</span>
                <span className="text-label font-normal text-foreground">
                  {getEffortLabel(effectiveEffort)}
                </span>
              </div>
              <div className="px-2 pt-0.5 pb-1.5">
                <EffortSlider
                  efforts={efforts}
                  value={effectiveEffort}
                  onChange={(next) => onEffortChange(next)}
                  formatLabel={getEffortLabel}
                  touch={touch}
                  animate={active}
                />
              </div>
            </>
          )}

          {!disabled && model.supportsFast === true && (
            <div
              role="menuitemcheckbox"
              aria-checked={fastMode}
              tabIndex={0}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => onFastModeChange(!fastMode)}
              onKeyDown={(e) => {
                if (e.key === "Enter" || e.key === " ") {
                  e.preventDefault();
                  onFastModeChange(!fastMode);
                }
              }}
              className={cn(
                "flex cursor-pointer items-center gap-2 rounded px-2 text-label text-foreground outline-none select-none hover:bg-popover-hover focus-visible:bg-popover-hover",
                touch ? "min-h-10" : "h-(--h-menu-row)",
              )}
            >
              <Gauge className="size-(--icon-sm) shrink-0 text-icon-muted" />
              <span className="min-w-0 flex-1 truncate">Fast mode</span>
              <Switch
                size={touch ? "default" : "sm"}
                checked={fastMode}
                tabIndex={-1}
                aria-hidden="true"
                className="pointer-events-none"
              />
            </div>
          )}

          {alternateRoutes.length >= 2 && (
            <>
              <Separator />
              <div className={SECTION_LABEL}>
                <span>Runs on</span>
                <span className="min-w-0 truncate pl-2 text-label font-normal text-foreground">
                  {runsOn}
                </span>
              </div>
              <div className="px-2 pt-0.5 pb-1.5">
                <div
                  role="group"
                  aria-label="Runs on"
                  className="flex w-full gap-0.5 rounded-md bg-secondary p-0.5"
                >
                  {alternateRoutes.map((route) => {
                    const active = modelEntryKey(route) === identity;
                    const meta = getModelRouteMeta(route);
                    return (
                      <Tooltip key={modelEntryKey(route)}>
                        <TooltipTrigger
                          render={
                            <button
                              type="button"
                              aria-pressed={active}
                              onMouseDown={(e) => e.preventDefault()}
                              onClick={() => onSelectRoute(route)}
                              className={cn(
                                "flex min-w-0 flex-auto cursor-pointer items-center justify-center truncate rounded-[5px] px-2 text-micro font-medium transition-colors outline-none focus-visible:ring-1 focus-visible:ring-ring/40",
                                touch ? "h-8" : "h-6",
                                active
                                  ? "bg-card text-foreground shadow-plate"
                                  : "text-muted-foreground-1 hover:text-foreground",
                              )}
                            />
                          }
                        >
                          {meta}
                        </TooltipTrigger>
                        <TooltipContent side="top">{route.routeLabel}</TooltipContent>
                      </Tooltip>
                    );
                  })}
                </div>
              </div>
            </>
          )}

          <Separator />
          {disabled ? (
            <div className="flex flex-col gap-1.5 px-1 pt-0.5">
              <p className="px-1 text-caption text-muted-foreground-1">
                {model.disabledReason ?? "Not available yet"}
              </p>
              {model.connect && onConnect && (
                <button
                  type="button"
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => onConnect(model.connect!)}
                  className={cn(
                    "flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-md bg-primary text-caption font-medium text-primary-foreground transition-opacity outline-none hover:opacity-90 focus-visible:ring-1 focus-visible:ring-ring/40",
                    touch ? "h-9" : "h-7",
                  )}
                >
                  <Plug className="size-3.5" />
                  <span>Connect</span>
                </button>
              )}
            </div>
          ) : (
          <button
            type="button"
            onMouseDown={(e) => e.preventDefault()}
            onClick={onToggleFavorite}
            className={cn(
              "flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-md bg-secondary text-caption font-medium text-foreground transition-colors outline-none hover:bg-secondary-hover focus-visible:ring-1 focus-visible:ring-ring/40",
              touch ? "h-9" : "h-7",
            )}
          >
            {isFavorite ? (
              <>
                <Star className="size-3.5 fill-current" />
                <span>Remove from favorites</span>
              </>
            ) : (
              <>
                <Plus className="size-3.5" />
                <span>Add to favorites</span>
              </>
            )}
          </button>
          )}
        </div>
      </div>
    </div>
  );
}
