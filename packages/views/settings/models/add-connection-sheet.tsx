import * as React from "react";
import type { ProviderConfig } from "@ton618/core";
import { Sheet, SheetContent } from "@ton618/ui";
import type { SubscriptionView } from "./model-catalog";
import {
  ConnectionStatusPill,
  type ConnectionStatusTone,
} from "./connection-status-pill";
import { ConnectionPickerStep } from "./connection-picker-step";
import { ConnectionSubscriptionStep } from "./connection-subscription-step";
import { ConnectionMagpieStep } from "./connection-magpie-step";
import { ConnectionConfigureStep } from "./connection-configure-step";
import { useConnectionSheet } from "./use-connection-sheet";

export { ConnectionStatusPill, type ConnectionStatusTone };

export interface AddConnectionSheetProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editingProvider?: ProviderConfig | null;
  initialPresetId?: string | null;
  subscriptions: readonly SubscriptionView[];
  magpieReachable?: boolean;
  magpieUrl?: string;
  disconnectedProviders?: ReadonlySet<string>;
}

export function AddConnectionSheet({
  open,
  onOpenChange,
  editingProvider = null,
  initialPresetId = null,
  subscriptions,
  magpieReachable = false,
  magpieUrl,
  disconnectedProviders,
}: AddConnectionSheetProps): React.JSX.Element {
  const s = useConnectionSheet({
    open,
    onOpenChange,
    editingProvider,
    initialPresetId,
    subscriptions,
    magpieReachable,
    disconnectedProviders,
  });

  const handleClose = () => onOpenChange(false);

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        showCloseButton={false}
        // Opening on a deep link must not paint a focus ring on the back arrow.
        initialFocus={s.step === "picker"}
        className="flex h-full w-full flex-col gap-0 bg-card p-0 sm:max-w-[520px]"
      >
        {/* ── Step 1: Provider Picker ────────────────────────────────────── */}
        {s.step === "picker" && (
          <ConnectionPickerStep
            search={s.search}
            onSearchChange={s.setSearch}
            filteredGroups={s.filteredGroups}
            isDesktop={s.isDesktop}
            canShare={s.canShare}
            subscriptionByKey={s.subscriptionByKey}
            disconnectedProviders={disconnectedProviders}
            magpieDisconnected={s.magpieDisconnected}
            magpieConnected={s.magpieConnected}
            onSelectPreset={(preset) => s.applyPreset(preset)}
            onClose={handleClose}
          />
        )}

        {/* ── Step 2: Subscription (Claude / Codex / OpenCode) ───────────── */}
        {s.step === "subscription" && s.selectedPreset && (
          <ConnectionSubscriptionStep
            selectedPreset={s.selectedPreset}
            isDesktop={s.isDesktop}
            signInPending={s.signInPending}
            onSignInPendingChange={s.setSignInPending}
            activeSubKey={s.activeSubKey}
            activeSubView={s.activeSubView}
            activeSubConnected={s.activeSubConnected}
            activeSubFound={s.activeSubFound}
            activeSubDisconnected={s.activeSubDisconnected}
            subChecked={s.subChecked}
            subChecking={s.subChecking}
            subDisconnecting={s.subDisconnecting}
            subReconnecting={s.subReconnecting}
            copiedCmd={s.copiedCmd}
            onBack={() => s.setStep("picker")}
            onClose={handleClose}
            onCheckSubscription={() => void s.handleSubscriptionCheck()}
            onDisconnectSubscription={(key, label) =>
              void s.handleDisconnectSubscription(key, label)
            }
            onReconnectSubscription={(key, label) =>
              void s.handleReconnectSubscription(key, label)
            }
            onSwitchToApiKey={s.switchSubscriptionToApiKey}
            onCopyCli={(cmd) => void s.handleCopyCli(cmd)}
          />
        )}

        {/* ── Step 3: Magpie Gateway ─────────────────────────────────────── */}
        {s.step === "magpie" && s.selectedPreset && (
          <ConnectionMagpieStep
            selectedPreset={s.selectedPreset}
            showBackButton={!initialPresetId}
            isDesktop={s.isDesktop}
            magpieUrl={magpieUrl}
            magpieDisconnected={s.magpieDisconnected}
            magpieConnected={s.magpieConnected}
            magpieModels={s.magpieModels}
            magpieRefreshing={s.magpieRefreshing}
            magpieDisconnecting={s.magpieDisconnecting}
            magpieReconnecting={s.magpieReconnecting}
            onBack={() => s.setStep("picker")}
            onClose={handleClose}
            onRefresh={() => void s.handleRefreshMagpie()}
            onDisconnect={() => void s.handleDisconnectMagpie()}
            onReconnect={() => void s.handleReconnectMagpie()}
            onConfigureUrl={() => s.applyPreset(s.selectedPreset!, true)}
          />
        )}

        {/* ── Step 4: Configure BYOK / Custom Endpoint ───────────────────── */}
        {s.step === "configure" && (
          <ConnectionConfigureStep
            isEdit={s.isEdit}
            editingProvider={editingProvider}
            selectedPreset={s.selectedPreset}
            headerLogo={s.headerLogo}
            configureTitle={s.configureTitle}
            primaryConfigureLabel={s.primaryConfigureLabel}
            checkButtonLabel={s.checkButtonLabel}
            showUrlUpFront={s.showUrlUpFront}
            canShare={s.canShare}
            canStart={s.canStart}
            isSubmitting={s.isSubmitting}
            isChecking={s.isChecking}
            isCheckValidForCurrent={s.isCheckValidForCurrent}
            isCheckFailedForCurrent={s.isCheckFailedForCurrent}
            isCheckStale={s.isCheckStale}
            probeResult={s.probeResult}
            name={s.name}
            onNameChange={s.setName}
            scope={s.scope}
            onScopeChange={s.setScope}
            baseUrl={s.baseUrl}
            onBaseUrlChange={s.setBaseUrl}
            wireApi={s.wireApi}
            onWireApiChange={s.setWireApi}
            apiKey={s.apiKey}
            onApiKeyChange={(val) => {
              s.setApiKey(val);
              if (s.clearApiKey) s.setClearApiKey(false);
            }}
            showKey={s.showKey}
            onToggleShowKey={() => s.setShowKey((prev) => !prev)}
            clearApiKey={s.clearApiKey}
            onToggleClearApiKey={() => {
              const next = !s.clearApiKey;
              s.setClearApiKey(next);
              if (next) s.setApiKey("");
            }}
            moreOpen={s.moreOpen}
            onMoreOpenChange={s.setMoreOpen}
            headers={s.headers}
            onAddHeader={s.handleAddHeader}
            onUpdateHeader={s.handleUpdateHeader}
            onReplaceHeader={s.handleReplaceHeader}
            onRemoveHeader={s.handleRemoveHeader}
            availableModels={s.availableModels}
            visibleModels={s.visibleModels}
            selectedModels={s.selectedModels}
            modelFilter={s.modelFilter}
            onModelFilterChange={s.setModelFilter}
            newModelInput={s.newModelInput}
            onNewModelInputChange={s.setNewModelInput}
            onSelectAllModels={() => s.setSelectedModels([...s.availableModels])}
            onSelectNoModels={() => s.setSelectedModels([])}
            onToggleModel={s.handleToggleModel}
            onAddCustomModel={s.handleAddCustomModel}
            onBack={() =>
              s.setStep(s.selectedPreset?.id === "magpie" ? "magpie" : "picker")
            }
            onClose={handleClose}
            onCheckConnection={() => void s.handleCheckConnection()}
            onSubmit={(e) => void s.handleSubmit(e)}
          />
        )}
      </SheetContent>
    </Sheet>
  );
}
