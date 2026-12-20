import * as React from "react";
import { ArrowLeft, Laptop, RefreshCw, Unplug, X } from "lucide-react";
import type { ModelCatalogEntry } from "@ton618/core";
import {
  Button,
  DotGridLoader,
  ModelName,
  Pressable,
  ProviderLogo,
  SheetTitle,
  cn,
} from "@ton618/ui";
import { formatHostFromUrl, type ProviderPreset } from "./provider-presets";
import { ConnectionStatusPill } from "./connection-status-pill";

export interface ConnectionMagpieStepProps {
  selectedPreset: ProviderPreset;
  showBackButton: boolean;
  isDesktop: boolean;
  magpieUrl?: string;
  magpieDisconnected: boolean;
  magpieConnected: boolean;
  magpieModels: readonly ModelCatalogEntry[];
  magpieRefreshing: boolean;
  magpieDisconnecting: boolean;
  magpieReconnecting: boolean;
  onBack: () => void;
  onClose: () => void;
  onRefresh: () => void;
  onDisconnect: () => void;
  onReconnect: () => void;
  onConfigureUrl: () => void;
}

export function ConnectionMagpieStep({
  showBackButton,
  isDesktop,
  magpieUrl,
  magpieDisconnected,
  magpieConnected,
  magpieModels,
  magpieRefreshing,
  magpieDisconnecting,
  magpieReconnecting,
  onBack,
  onClose,
  onRefresh,
  onDisconnect,
  onReconnect,
  onConfigureUrl,
}: ConnectionMagpieStepProps): React.JSX.Element {
  return (
    <>
      <div className="flex shrink-0 items-center justify-between gap-3 border-b border-border-1 px-6 py-4">
        <div className="flex min-w-0 items-center gap-2.5">
          {showBackButton && (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label="Back to providers"
              onClick={onBack}
              className="rounded-lg text-muted-foreground-2 hover:text-foreground"
            >
              <ArrowLeft className="size-4" />
            </Button>
          )}
          <span className="flex size-8 shrink-0 items-center justify-center rounded-xl bg-secondary/65 text-foreground">
            <ProviderLogo provider="magpie" size={16} />
          </span>
          <SheetTitle className="truncate text-[15px] font-semibold tracking-[-0.015em] text-foreground">
            Magpie Gateway
          </SheetTitle>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label="Close"
          onClick={onClose}
          className="rounded-lg text-muted-foreground-2 hover:text-foreground"
        >
          <X className="size-4" />
        </Button>
      </div>

      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto px-6 py-6">
        {/* Local gateway status */}
        <div className="flex flex-col gap-3.5 pb-6">
          <div className="flex flex-col gap-1">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-[14px] font-semibold text-foreground">
                Local Magpie relay
              </h3>
              <ConnectionStatusPill
                tone={
                  magpieDisconnected
                    ? "disconnected"
                    : magpieConnected
                      ? "connected"
                      : "muted"
                }
                label={
                  magpieDisconnected
                    ? "Off"
                    : magpieConnected
                      ? "Connected"
                      : "Offline"
                }
              />
            </div>
            <p className="text-[13px] leading-relaxed text-muted-foreground-2">
              {magpieDisconnected
                ? "Disconnected from this workspace. Models from Magpie stay hidden until you reconnect."
                : magpieConnected
                  ? `${formatHostFromUrl(magpieUrl) || "127.0.0.1:3425"} · ${magpieModels.length} ${magpieModels.length === 1 ? "model" : "models"} available · Owner-only at $0 markup.`
                  : "Start Magpie locally on your machine to relay its models privately at $0 platform fee."}
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2 pt-0.5">
            {magpieDisconnected ? (
              <Button
                type="button"
                disabled={magpieReconnecting}
                onClick={onReconnect}
                variant="outline"
              >
                {magpieReconnecting ? (
                  <DotGridLoader size={11} />
                ) : (
                  <RefreshCw className="size-3.5" />
                )}
                <span>
                  {magpieReconnecting ? "Reconnecting…" : "Reconnect"}
                </span>
              </Button>
            ) : (
              <>
                <Button
                  type="button"
                  disabled={magpieRefreshing}
                  onClick={onRefresh}
                  variant={magpieConnected ? "soft" : "outline"}
                >
                  <RefreshCw
                    className={cn(
                      "size-3.5",
                      magpieConnected && "text-muted-foreground-1",
                      magpieRefreshing && "animate-spin",
                    )}
                  />
                  <span>
                    {magpieRefreshing ? "Refreshing…" : "Refresh models"}
                  </span>
                </Button>
                <Pressable
                  type="button"
                  disabled={magpieDisconnecting}
                  onClick={onDisconnect}
                  className="ml-auto inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg px-3 text-[13px] font-medium text-muted-foreground-2 transition-colors hover:bg-destructive-soft/50 hover:text-destructive disabled:pointer-events-none disabled:opacity-50"
                >
                  {magpieDisconnecting ? (
                    <DotGridLoader size={11} />
                  ) : (
                    <Unplug className="size-3.5" />
                  )}
                  <span>
                    {magpieDisconnecting ? "Disconnecting…" : "Disconnect"}
                  </span>
                </Pressable>
              </>
            )}
          </div>

          {!isDesktop && !magpieConnected && !magpieDisconnected && (
            <div className="mt-1 flex items-start gap-2.5 rounded-xl bg-secondary/45 px-4 py-3 text-[12.5px]">
              <Laptop className="mt-0.5 size-4 shrink-0 text-muted-foreground-2" />
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="font-medium text-foreground">
                  Local Magpie uses TON 618 Desktop
                </span>
                <span className="leading-relaxed text-muted-foreground-2">
                  Open TON 618 Desktop to relay local Magpie on 127.0.0.1 to
                  this browser session, or configure a custom URL below.
                </span>
              </div>
            </div>
          )}
        </div>

        {/* Live discovered Magpie models list */}
        {!magpieDisconnected && magpieModels.length > 0 && (
          <div className="flex flex-col gap-2.5 border-t border-border-1 py-6">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[13px] font-medium text-foreground">
                Gateway models
              </span>
              <span className="rounded-full bg-secondary/75 px-2 py-0.5 text-[11px] font-medium text-muted-foreground-1 tabular-nums">
                {magpieModels.length}
              </span>
            </div>
            <div className="max-h-56 divide-y divide-border-1/60 overflow-y-auto rounded-xl bg-secondary/40">
              {magpieModels.map((model) => (
                <div
                  key={model.id}
                  className="flex items-center justify-between gap-3 px-3.5 py-2"
                >
                  <ModelName
                    name={model.name}
                    model={`${model.key} ${model.name}`}
                    maker={model.maker}
                    size={13}
                    className="text-[13px] text-foreground"
                  />
                  <code className="shrink-0 font-mono text-[11.5px] text-muted-foreground-2">
                    {model.key}
                  </code>
                </div>
              ))}
            </div>
          </div>
        )}

        {/* Custom Magpie endpoint override */}
        <div className="flex items-center justify-between gap-4 border-t border-border-1 pt-6">
          <div className="flex min-w-0 flex-col gap-0.5">
            <span className="text-[13.5px] font-medium text-foreground">
              Custom Magpie endpoint?
            </span>
            <span className="text-[12.5px] text-muted-foreground-2">
              Connect a remote or non-default Magpie URL and token.
            </span>
          </div>
          <Pressable
            type="button"
            onClick={onConfigureUrl}
            className="inline-flex h-8 shrink-0 cursor-pointer items-center rounded-lg bg-secondary/75 px-3.5 text-[12.5px] font-medium text-foreground transition-colors hover:bg-secondary"
          >
            Configure URL
          </Pressable>
        </div>
      </div>

      <div className="flex shrink-0 items-center justify-end gap-2 border-t border-border-1 bg-card px-6 py-3.5">
        <Pressable
          type="button"
          onClick={onClose}
          className="inline-flex h-8 cursor-pointer items-center rounded-lg bg-secondary/75 px-4 text-[13px] font-medium text-foreground transition-colors hover:bg-secondary"
        >
          Done
        </Pressable>
      </div>
    </>
  );
}
