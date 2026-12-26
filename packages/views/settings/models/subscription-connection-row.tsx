import * as React from "react";
import {
  ChevronDown,
  MoreHorizontal,
  RefreshCw,
  SlidersHorizontal,
  Unplug,
} from "lucide-react";
import type { QuotaWindow } from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Pressable,
  ProviderLogo,
  QuotaSegments,
  SetupState,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  formatResetTime,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../../common/format";
import {
  findQuotaWindow,
  formatPlanTierLabel,
  formatSubscriptionHeading,
  sourceDisplayLabel,
} from "./connection-row-format";
import {
  subscriptionSetupState,
  type SubscriptionView,
} from "./model-catalog";

function QuotaCell({
  window,
}: {
  window?: QuotaWindow;
}): React.JSX.Element {
  if (!window) {
    return <span className="text-caption text-muted-foreground-3">—</span>;
  }
  const left = Math.round(Math.max(0, Math.min(100, window.leftPercent)));
  const reset = formatResetTime(window.resetsAt);

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span className="inline-flex cursor-default items-center gap-1.5 text-caption tabular-nums" />
        }
      >
        <QuotaSegments percent={left} />
        <span
          className={cn(
            "w-8 text-right",
            left === 0 ? "text-destructive" : "text-foreground",
          )}
        >
          {left}%
        </span>
      </TooltipTrigger>
      <TooltipContent>
        {window.label}: {left}% left
        {reset ? ` · resets ${reset}` : ""}
        {window.status ? ` · ${window.status}` : ""}
      </TooltipContent>
    </Tooltip>
  );
}

export interface SubscriptionConnectionRowProps {
  sub: SubscriptionView;
  /** Arrived here from a "Connect" deep link: scroll to the row and tint it briefly. */
  highlighted?: boolean;
  foundOn?: string;
  expanded: boolean;
  refreshing: boolean;
  disconnecting: boolean;
  reconnecting: boolean;
  onToggleExpand: () => void;
  onManage: () => void;
  onRefresh: () => void;
  onDisconnect: () => void;
  onReconnect: () => void;
}

export function SubscriptionConnectionRow({
  sub,
  highlighted = false,
  foundOn,
  expanded,
  refreshing,
  disconnecting,
  reconnecting,
  onToggleExpand,
  onManage,
  onRefresh,
  onDisconnect,
  onReconnect,
}: SubscriptionConnectionRowProps): React.JSX.Element {
  const disconnected = Boolean(sub.disconnected);
  const found = !disconnected && Boolean(sub.found);
  const connected =
    !disconnected &&
    !found &&
    (sub.authState === "subscription" || sub.authState === "api_key");
  const signedOut = !disconnected && !found && sub.authState === "signed_out";
  const setup = subscriptionSetupState(sub);
  const { title, subtitle } = formatSubscriptionHeading(sub, foundOn);
  const stateLabel =
    setup === "found"
      ? `Found on ${foundOn ?? "this computer"}`
      : setup === "connected"
        ? "Connected"
        : setup === "signed_out"
          ? "Signed out"
          : setup === "off"
            ? "Off"
            : "Not connected";
  const win5h = findQuotaWindow(sub.windows, "5h");
  const win7d = findQuotaWindow(sub.windows, "7d");
  const refreshIso =
    win5h?.resetsAt ||
    win7d?.resetsAt ||
    sub.windows.find((w) => w.resetsAt)?.resetsAt;
  const refreshLabel = formatResetTime(refreshIso);

  const hasDetails =
    connected &&
    (sub.sources.length > 0 ||
      sub.windows.length > 0 ||
      Boolean(sub.balance) ||
      Boolean(sub.updatedAt));

  const rowRef = React.useRef<HTMLDivElement>(null);
  React.useEffect(() => {
    if (highlighted) rowRef.current?.scrollIntoView({ behavior: "smooth", block: "center" });
  }, [highlighted]);

  return (
    <div ref={rowRef} data-slot="subscription-row" data-highlighted={highlighted || undefined}>
      <div
        data-on={highlighted || undefined}
        className="flex flex-col gap-2 rounded-(--radius-card) px-3 py-2.5 transition-colors duration-700 hover:bg-card-hover/50 data-[on]:bg-secondary/70 sm:grid sm:grid-cols-[minmax(0,1fr)_80px_80px_58px_104px] sm:items-center sm:gap-2.5"
      >
        {/* Account */}
        <div className="flex min-w-0 items-center gap-3">
          <span
            className={cn(
              "flex size-6 shrink-0 items-center justify-center text-muted-foreground-1 transition-opacity",
              !connected && "opacity-50",
            )}
          >
            <ProviderLogo provider={sub.logo} size={16} mono />
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span
              className={cn(
                "truncate text-label font-medium",
                connected || found ? "text-foreground" : "text-muted-foreground-1",
              )}
            >
              {title}
            </span>
            <SetupState
              size="micro"
              state={setup}
              label={stateLabel}
              detail={setup === "connected" || setup === "found" ? subtitle : undefined}
            />
          </div>

          {/* Mobile right actions */}
          <div className="flex shrink-0 items-center gap-1.5 sm:hidden">
            {disconnected ? (
              <Button
                type="button"
                disabled={reconnecting}
                onClick={onReconnect}
                variant="outline"
                size="sm"
              >
                {reconnecting && <DotGridLoader size={9} />}
                <span>{reconnecting ? "…" : "Connect"}</span>
              </Button>
            ) : connected ? (
              <>
                <DropdownMenu>
                  <DropdownMenuTrigger
                    render={
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label={`Actions for ${sub.label}`}
                      />
                    }
                  >
                    <MoreHorizontal className="size-3.5 text-muted-foreground-2" />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className="w-44">
                    <DropdownMenuItem disabled={refreshing} onClick={onRefresh}>
                      <RefreshCw className="size-3.5 text-muted-foreground-2" />
                      <span>Refresh status</span>
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={onManage}>
                      <SlidersHorizontal className="size-3.5 text-muted-foreground-2" />
                      <span>Manage</span>
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      variant="destructive"
                      disabled={disconnecting}
                      onClick={onDisconnect}
                    >
                      <Unplug className="size-3.5" />
                      <span>
                        {disconnecting ? "Disconnecting…" : "Disconnect"}
                      </span>
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
                {hasDetails && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={expanded ? "Collapse details" : "Expand details"}
                    aria-expanded={expanded}
                    onClick={onToggleExpand}
                  >
                    <ChevronDown
                      className={cn(
                        "size-3.5 text-muted-foreground-2 transition-transform duration-150",
                        expanded && "rotate-180",
                      )}
                    />
                  </Button>
                )}
              </>
            ) : (
              <Pressable
                type="button"
                disabled={found && reconnecting}
                onClick={found ? onReconnect : onManage}
                className="inline-flex h-7 cursor-pointer items-center gap-1 rounded-lg bg-secondary/75 px-2.5 text-micro font-medium text-foreground transition-colors hover:bg-secondary disabled:opacity-50"
              >
                {found && reconnecting && <DotGridLoader size={9} />}
                {signedOut ? "Sign in" : "Connect"}
              </Pressable>
            )}
          </div>
        </div>

        {/* Desktop quota columns */}
        <div className="hidden sm:flex sm:items-center">
          <QuotaCell window={connected ? win5h : undefined} />
        </div>
        <div className="hidden sm:flex sm:items-center">
          <QuotaCell window={connected ? win7d : undefined} />
        </div>
        <div className="hidden sm:flex sm:items-center">
          <span className="text-caption text-muted-foreground-2 tabular-nums">
            {connected && refreshLabel ? refreshLabel : "—"}
          </span>
        </div>

        {/* Desktop trailing actions */}
        <div className="hidden sm:flex sm:items-center sm:justify-end sm:gap-1.5">
          {disconnected ? (
            <Button
              type="button"
              disabled={reconnecting}
              onClick={onReconnect}
              variant="outline"
              size="sm"
            >
              {reconnecting && <DotGridLoader size={10} />}
              <span>{reconnecting ? "…" : "Connect"}</span>
            </Button>
          ) : connected ? (
            <>
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label={`Actions for ${sub.label}`}
                    />
                  }
                >
                  <MoreHorizontal className="size-3.5 text-muted-foreground-2" />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="w-44">
                  <DropdownMenuItem disabled={refreshing} onClick={onRefresh}>
                    <RefreshCw className="size-3.5 text-muted-foreground-2" />
                    <span>Refresh status</span>
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={onManage}>
                    <SlidersHorizontal className="size-3.5 text-muted-foreground-2" />
                    <span>Manage</span>
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    disabled={disconnecting}
                    onClick={onDisconnect}
                  >
                    <Unplug className="size-3.5" />
                    <span>
                      {disconnecting ? "Disconnecting…" : "Disconnect"}
                    </span>
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
              {hasDetails ? (
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={expanded ? "Collapse details" : "Expand details"}
                  aria-expanded={expanded}
                  onClick={onToggleExpand}
                >
                  <ChevronDown
                    className={cn(
                      "size-3.5 text-muted-foreground-2 transition-transform duration-150",
                      expanded && "rotate-180",
                    )}
                  />
                </Button>
              ) : (
                <span className="size-6 shrink-0" aria-hidden="true" />
              )}
            </>
          ) : (
            <Button
              type="button"
              disabled={found && reconnecting}
              onClick={found ? onReconnect : onManage}
              variant={found ? "outline" : "ghost"}
              size="sm"
            >
              {found && reconnecting && <DotGridLoader size={10} />}
              {signedOut ? "Sign in" : "Connect"}
            </Button>
          )}
        </div>

        {/* Mobile compact quota strip */}
        {connected && (win5h || win7d) && (
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 pl-9 sm:hidden">
            {win5h && (
              <span className="inline-flex items-center gap-1.5 text-caption">
                <span className="text-muted-foreground-3">5h</span>
                <QuotaCell window={win5h} />
              </span>
            )}
            {win7d && (
              <span className="inline-flex items-center gap-1.5 text-caption">
                <span className="text-muted-foreground-3">7d</span>
                <QuotaCell window={win7d} />
              </span>
            )}
            {refreshLabel && (
              <span className="text-micro text-muted-foreground-3 tabular-nums">
                resets {refreshLabel}
              </span>
            )}
          </div>
        )}
      </div>

      {/* Inline subscription detail drawer */}
      {expanded && hasDetails && (
        <div className="flex flex-col gap-2 border-t-[0.5px] border-border-1 px-4 py-3 text-caption sm:pl-[64px]">
          <div className="grid grid-cols-1 gap-x-6 gap-y-1.5 sm:grid-cols-2">
            {sub.sources.length > 0 && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Source</span>
                <span className="text-muted-foreground-1">
                  {sub.sources.map(sourceDisplayLabel).join(", ")}
                </span>
              </div>
            )}
            {sub.planTier && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Plan</span>
                <span className="text-muted-foreground-1">
                  {formatPlanTierLabel(sub.planTier)}
                </span>
              </div>
            )}
            {sub.windows.filter((w) => w !== win5h && w !== win7d).map((w) => (
              <div key={w.id} className="flex items-center gap-2">
                <span className="text-muted-foreground-3">{w.label}</span>
                <QuotaCell window={w} />
              </div>
            ))}
            {sub.balance && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Balance</span>
                <span className="font-mono text-muted-foreground-1">
                  {sub.balance}
                </span>
              </div>
            )}
            {sub.updatedAt && (
              <div className="flex items-baseline gap-2">
                <span className="text-muted-foreground-3">Updated</span>
                <span className="text-muted-foreground-1">
                  {formatRelativeTimeAgo(sub.updatedAt)}
                </span>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
