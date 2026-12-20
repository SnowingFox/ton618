import * as React from "react";
import { Laptop, Search, X } from "lucide-react";
import { ADMIN_ONLY_HINT } from "@ton618/core";
import { Button, Input, Pressable, ProviderLogo, SheetTitle } from "@ton618/ui";
import type { SubscriptionView } from "./model-catalog";
import {
  PROVIDER_PRESETS,
  type ProviderPreset,
  type ProviderPresetGroup,
} from "./provider-presets";
import {
  ConnectionStatusPill,
  type ConnectionStatusTone,
} from "./connection-status-pill";

export interface ConnectionPickerStepProps {
  search: string;
  onSearchChange: (value: string) => void;
  filteredGroups: readonly {
    id: ProviderPresetGroup;
    label: string;
    items: readonly ProviderPreset[];
  }[];
  isDesktop: boolean;
  canShare: boolean;
  subscriptionByKey: ReadonlyMap<string, SubscriptionView>;
  disconnectedProviders?: ReadonlySet<string>;
  magpieDisconnected: boolean;
  magpieConnected: boolean;
  onSelectPreset: (preset: ProviderPreset) => void;
  onClose: () => void;
}

export function ConnectionPickerStep({
  search,
  onSearchChange,
  filteredGroups,
  isDesktop,
  canShare,
  subscriptionByKey,
  disconnectedProviders,
  magpieDisconnected,
  magpieConnected,
  onSelectPreset,
  onClose,
}: ConnectionPickerStepProps): React.JSX.Element {
  return (
    <>
      <div className="flex shrink-0 items-center justify-between gap-3 border-b border-border-1 px-6 py-4">
        <SheetTitle className="text-[15px] font-semibold tracking-[-0.015em] text-foreground">
          Add a connection
        </SheetTitle>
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

      <div className="shrink-0 px-6 pt-4 pb-2">
        <div className="flex h-10 items-center gap-2.5 rounded-xl bg-secondary/55 px-3.5 transition-all focus-within:bg-secondary/75 focus-within:ring-2 focus-within:ring-ring/15">
          <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
          <Input
            type="text"
            value={search}
            onChange={(e) => onSearchChange(e.target.value)}
            placeholder="Search providers…"
            autoFocus
            className="h-full min-w-0 flex-1 border-0 bg-transparent px-0 py-0 text-[13px] text-foreground shadow-none outline-none focus-visible:border-0 focus-visible:ring-0 placeholder:text-muted-foreground-2"
          />
          {search && (
            <Pressable
              type="button"
              aria-label="Clear search"
              onClick={() => onSearchChange("")}
              className="flex size-5 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:text-foreground"
            >
              <X className="size-3" />
            </Pressable>
          )}
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto px-6 py-4">
        {filteredGroups.length === 0 ? (
          <div className="flex flex-col items-center gap-3 py-12 text-center">
            <p className="text-[13px] text-muted-foreground-2">
              No providers match “{search.trim()}”.
            </p>
            <Pressable
              type="button"
              onClick={() => {
                const customPreset = PROVIDER_PRESETS.find(
                  (p) => p.id === "custom",
                );
                if (customPreset) onSelectPreset(customPreset);
              }}
              className="inline-flex h-8 cursor-pointer items-center rounded-lg bg-secondary/75 px-3.5 text-[12.5px] font-medium text-foreground transition-colors hover:bg-secondary"
            >
              Configure custom endpoint
            </Pressable>
          </div>
        ) : (
          <div className="flex flex-col gap-6">
            {filteredGroups.map((group) => (
              <div key={group.id} className="flex flex-col gap-2.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[12px] font-medium text-muted-foreground-2">
                    {group.label}
                  </span>
                  {group.id === "subscriptions" && !isDesktop && (
                    <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground-3">
                      <Laptop className="size-3" />
                      <span>Local discovery via Desktop</span>
                    </span>
                  )}
                </div>
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  {group.items.map((preset) => {
                    const sub = preset.subscriptionKey
                      ? subscriptionByKey.get(preset.subscriptionKey)
                      : undefined;
                    const isSubDisconnected = Boolean(
                      sub?.disconnected ||
                        (preset.subscriptionKey &&
                          disconnectedProviders?.has(preset.subscriptionKey)),
                    );
                    const isSubFound = !isSubDisconnected && Boolean(sub?.found);
                    const isSubConnected =
                      !isSubDisconnected &&
                      !isSubFound &&
                      (sub?.authState === "subscription" ||
                        sub?.authState === "api_key");

                    let pill: {
                      label: string;
                      tone: ConnectionStatusTone;
                    } | null = null;
                    if (preset.mode === "subscription") {
                      if (isSubConnected) {
                        pill = { label: "Connected", tone: "connected" };
                      } else if (isSubFound) {
                        pill = { label: "Found", tone: "found" };
                      } else if (isSubDisconnected) {
                        pill = { label: "Off", tone: "disconnected" };
                      } else if (sub?.authState === "signed_out") {
                        pill = { label: "Signed out", tone: "muted" };
                      }
                    } else if (preset.id === "magpie") {
                      if (magpieDisconnected) {
                        pill = { label: "Off", tone: "disconnected" };
                      } else if (magpieConnected) {
                        pill = { label: "Connected", tone: "connected" };
                      }
                    }

                    return (
                      <Pressable
                        key={preset.id}
                        type="button"
                        onClick={() => onSelectPreset(preset)}
                        className="group flex cursor-pointer items-center gap-3 rounded-xl bg-secondary/40 px-3.5 py-3 text-left transition-colors hover:bg-secondary/75 focus-visible:ring-2 focus-visible:ring-ring/25 focus-visible:outline-none"
                      >
                        <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-card text-muted-foreground-1 shadow-plate transition-colors group-hover:text-foreground">
                          <ProviderLogo provider={preset.logo} size={16} mono />
                        </span>
                        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                          <div className="flex items-center gap-1.5">
                            <span className="truncate text-[13px] font-medium text-foreground">
                              {preset.name}
                            </span>
                            {pill && (
                              <ConnectionStatusPill
                                tone={pill.tone}
                                label={pill.label}
                                className="px-2 py-px text-[10.5px]"
                              />
                            )}
                          </div>
                          <span className="truncate text-[12px] text-muted-foreground-2">
                            {preset.subtitle}
                          </span>
                        </div>
                      </Pressable>
                    );
                  })}
                </div>
                {!canShare && (
                  <span className="text-[11.5px] text-muted-foreground-3">
                    {ADMIN_ONLY_HINT}
                  </span>
                )}
              </div>
            ))}
          </div>
        )}
      </div>
    </>
  );
}
