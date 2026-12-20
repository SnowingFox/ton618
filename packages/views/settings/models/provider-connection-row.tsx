import * as React from "react";
import {
  Activity,
  ChevronDown,
  MoreHorizontal,
  Pencil,
  RefreshCw,
  Trash2,
} from "lucide-react";
import {
  ADMIN_ONLY_HINT,
  useCanChangeWorkspaceConfig,
  type ProviderConfig,
} from "@ton618/core";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  ModelName,
  ProviderLogo,
  Switch,
  cn,
} from "@ton618/ui";
import { ConnectionStatusPill } from "./add-connection-sheet";
import { formatProviderSubtitle } from "./connection-row-format";
import { wireApiLabel } from "./provider-presets";

export interface ProviderConnectionRowProps {
  provider: ProviderConfig;
  expanded: boolean;
  toggling: boolean;
  probing: boolean;
  refreshing: boolean;
  deleting: boolean;
  onToggleExpand: () => void;
  onToggleEnabled: (enabled: boolean) => void;
  onRefresh: () => void;
  onProbe: () => void;
  onEdit: () => void;
  onDelete: () => void;
}

export function ProviderConnectionRow({
  provider,
  expanded,
  toggling,
  probing,
  refreshing,
  deleting,
  onToggleExpand,
  onToggleEnabled,
  onRefresh,
  onProbe,
  onEdit,
  onDelete,
}: ProviderConnectionRowProps): React.JSX.Element {
  const headerKeys = React.useMemo(
    () => Object.keys(provider.headers ?? {}).sort(),
    [provider.headers],
  );
  const models = provider.models ?? [];
  // TON-126: a shared (workspace) connection is changed by admins only; members use it.
  const { canChange } = useCanChangeWorkspaceConfig();
  const locked = provider.scope === "workspace" && !canChange;

  return (
    <div>
      <div className="flex items-center justify-between gap-3 px-4 py-3.5 transition-colors hover:bg-card-hover/50">
        {/* Left identity */}
        <div className="flex min-w-0 flex-1 items-center gap-3">
          <span
            className={cn(
              "flex size-9 shrink-0 items-center justify-center text-muted-foreground-1 transition-opacity",
              !provider.enabled && "opacity-45",
            )}
          >
            <ProviderLogo provider={provider.kind} size={16} mono />
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <div className="flex items-center gap-2">
              <span
                className={cn(
                  "truncate text-label font-medium",
                  provider.enabled
                    ? "text-foreground"
                    : "text-muted-foreground-2",
                )}
              >
                {provider.name}
              </span>
              {!provider.enabled && (
                <ConnectionStatusPill
                  tone="disconnected"
                  label="Off"
                  className="px-2 py-px text-[10.5px]"
                />
              )}
            </div>
            <span className="truncate text-caption text-muted-foreground-2">
              {formatProviderSubtitle(provider)}
            </span>
          </div>
        </div>

        {/* Right aligned controls: Switch, ... Menu, Expand chevron */}
        <div className="flex shrink-0 items-center justify-end gap-1.5 sm:w-[104px]">
          <Switch
            size="sm"
            checked={provider.enabled}
            disabled={toggling || locked}
            title={locked ? ADMIN_ONLY_HINT : undefined}
            aria-label={`${provider.enabled ? "Disable" : "Enable"} ${provider.name}`}
            onCheckedChange={(checked) => onToggleEnabled(Boolean(checked))}
          />

          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={`Actions for ${provider.name}`}
                />
              }
            >
              <MoreHorizontal className="size-3.5 text-muted-foreground-2" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-44">
              <DropdownMenuItem disabled={refreshing} onClick={onRefresh}>
                <RefreshCw
                  className={cn(
                    "size-3.5 text-muted-foreground-2",
                    refreshing && "animate-spin",
                  )}
                />
                <span>{refreshing ? "Refreshing…" : "Refresh models"}</span>
              </DropdownMenuItem>
              <DropdownMenuItem disabled={probing} onClick={onProbe}>
                <Activity className="size-3.5 text-muted-foreground-2" />
                <span>{probing ? "Checking…" : "Check connection"}</span>
              </DropdownMenuItem>
              {locked ? (
                <>
                  <DropdownMenuSeparator />
                  <div className="px-2 py-1.5 text-caption text-muted-foreground-3">{ADMIN_ONLY_HINT}</div>
                </>
              ) : (
                <>
                  <DropdownMenuItem onClick={onEdit}>
                    <Pencil className="size-3.5 text-muted-foreground-2" />
                    <span>Edit</span>
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    disabled={deleting}
                    onClick={onDelete}
                  >
                    <Trash2 className="size-3.5" />
                    <span>Remove</span>
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>

          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={
              expanded
                ? `Hide details for ${provider.name}`
                : `Show details for ${provider.name}`
            }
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
        </div>
      </div>

      {/* Expandable detail drawer */}
      {expanded && (
        <div className="flex flex-col gap-3 border-t-[0.5px] border-border-1 px-4 py-3 text-caption sm:pl-[64px]">
          <div className="grid grid-cols-1 gap-x-6 gap-y-1.5 sm:grid-cols-2">
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="shrink-0 text-muted-foreground-3">Endpoint</span>
              <code className="truncate font-mono text-micro text-muted-foreground-1">
                {provider.baseUrl || "—"}
              </code>
            </div>
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="shrink-0 text-muted-foreground-3">Format</span>
              <span className="truncate text-muted-foreground-1">
                {wireApiLabel(provider.wireApi)}
              </span>
            </div>
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="shrink-0 text-muted-foreground-3">API key</span>
              <span className="truncate font-mono text-micro text-muted-foreground-1">
                {provider.apiKeyHint
                  ? provider.apiKeyHint
                  : provider.hasApiKey
                    ? "Configured"
                    : "None"}
              </span>
            </div>
            {headerKeys.length > 0 && (
              <div className="flex min-w-0 items-baseline gap-2">
                <span className="shrink-0 text-muted-foreground-3">
                  Headers
                </span>
                <span className="truncate font-mono text-micro text-muted-foreground-1">
                  {headerKeys.join(", ")}
                </span>
              </div>
            )}
          </div>

          <div className="flex flex-col gap-1.5">
            <span className="text-micro text-muted-foreground-3">
              Served models ({models.length})
            </span>
            {models.length === 0 ? (
              <span className="text-micro text-muted-foreground-3">
                No models selected. Edit this connection to select or add models.
              </span>
            ) : (
              <div className="flex flex-wrap gap-1.5">
                {models.map((mid) => (
                  <ModelName
                    key={mid}
                    name={mid}
                    size={11}
                    className="gap-1 rounded-md bg-secondary/60 px-2 py-0.5 font-mono text-micro text-muted-foreground-1"
                  />
                ))}
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
