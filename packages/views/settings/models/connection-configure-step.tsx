import * as React from "react";
import {
  ArrowLeft,
  Check,
  Eye,
  EyeOff,
  Lock,
  Plus,
  Users,
  X,
} from "lucide-react";
import {
  ADMIN_ONLY_HINT,
  SECRET_MASK_PREFIX,
  type ProbeProviderResult,
  type ProviderConfig,
  type ProviderWireApi,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  Input,
  Label,
  Pressable,
  ProviderLogo,
  SheetTitle,
  cn,
} from "@ton618/ui";
import {
  WIRE_API_OPTIONS,
  type HeaderRow,
  type ProviderPreset,
} from "./provider-presets";
import { Disclosure } from "./disclosure";
import { ConnectionStatusPill } from "./connection-status-pill";
import {
  ConnectionModelsPicker,
  SavedSecretValue,
} from "./connection-models-picker";

export interface ConnectionConfigureStepProps {
  isEdit: boolean;
  editingProvider: ProviderConfig | null;
  selectedPreset: ProviderPreset | null;
  headerLogo: string;
  configureTitle: string;
  primaryConfigureLabel: string;
  checkButtonLabel: string;
  showUrlUpFront: boolean;
  canShare: boolean;
  canStart: boolean;
  isSubmitting: boolean;
  isChecking: boolean;
  isCheckValidForCurrent: boolean;
  isCheckFailedForCurrent: boolean;
  isCheckStale: boolean;
  probeResult: ProbeProviderResult | null;
  name: string;
  onNameChange: (value: string) => void;
  scope: "personal" | "workspace";
  onScopeChange: (scope: "personal" | "workspace") => void;
  baseUrl: string;
  onBaseUrlChange: (value: string) => void;
  wireApi: ProviderWireApi;
  onWireApiChange: (value: ProviderWireApi) => void;
  apiKey: string;
  onApiKeyChange: (value: string) => void;
  showKey: boolean;
  onToggleShowKey: () => void;
  clearApiKey: boolean;
  onToggleClearApiKey: () => void;
  moreOpen: boolean;
  onMoreOpenChange: (open: boolean) => void;
  headers: readonly HeaderRow[];
  onAddHeader: () => void;
  onUpdateHeader: (id: string, field: "key" | "value", val: string) => void;
  onReplaceHeader: (id: string) => void;
  onRemoveHeader: (id: string) => void;
  availableModels: readonly string[];
  visibleModels: readonly string[];
  selectedModels: readonly string[];
  modelFilter: string;
  onModelFilterChange: (value: string) => void;
  newModelInput: string;
  onNewModelInputChange: (value: string) => void;
  onSelectAllModels: () => void;
  onSelectNoModels: () => void;
  onToggleModel: (modelId: string) => void;
  onAddCustomModel: () => void;
  onBack: () => void;
  onClose: () => void;
  onCheckConnection: () => void;
  onSubmit: (e: React.FormEvent) => void;
}

export function ConnectionConfigureStep({
  isEdit,
  editingProvider,
  selectedPreset,
  headerLogo,
  configureTitle,
  primaryConfigureLabel,
  checkButtonLabel,
  showUrlUpFront,
  canShare,
  canStart,
  isSubmitting,
  isChecking,
  isCheckValidForCurrent,
  isCheckFailedForCurrent,
  isCheckStale,
  probeResult,
  name,
  onNameChange,
  scope,
  onScopeChange,
  baseUrl,
  onBaseUrlChange,
  wireApi,
  onWireApiChange,
  apiKey,
  onApiKeyChange,
  showKey,
  onToggleShowKey,
  clearApiKey,
  onToggleClearApiKey,
  moreOpen,
  onMoreOpenChange,
  headers,
  onAddHeader,
  onUpdateHeader,
  onReplaceHeader,
  onRemoveHeader,
  availableModels,
  visibleModels,
  selectedModels,
  modelFilter,
  onModelFilterChange,
  newModelInput,
  onNewModelInputChange,
  onSelectAllModels,
  onSelectNoModels,
  onToggleModel,
  onAddCustomModel,
  onBack,
  onClose,
  onCheckConnection,
  onSubmit,
}: ConnectionConfigureStepProps): React.JSX.Element {
  return (
    <form onSubmit={onSubmit} className="flex min-h-0 flex-1 flex-col">
      {/* Sticky Header */}
      <div className="flex shrink-0 items-center justify-between gap-3 border-b border-border-1 px-6 py-4">
        <div className="flex min-w-0 items-center gap-2.5">
          {!isEdit && (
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
            <ProviderLogo provider={headerLogo} size={16} mono />
          </span>
          <SheetTitle className="truncate text-[15px] font-semibold tracking-[-0.015em] text-foreground">
            {configureTitle}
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

      {/* Scrollable Body: the key up front, everything else under "More options". */}
      <div className="flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto px-6 py-6">
        <div className="flex flex-col gap-4">
          {showUrlUpFront && (
            <div className="flex flex-col gap-1.5">
              <Label
                htmlFor="conn-url"
                className="text-[12.5px] text-muted-foreground-1"
              >
                Base URL
              </Label>
              <Input
                id="conn-url"
                value={baseUrl}
                onChange={(e) => onBaseUrlChange(e.target.value)}
                placeholder="https://api.example.com/v1"
                className="h-9 rounded-lg font-mono text-[12.5px]"
                autoComplete="off"
                spellCheck={false}
              />
            </div>
          )}

          {/* API key */}
          <div className="flex flex-col gap-1.5">
            <div className="flex items-center justify-between gap-2">
              <Label
                htmlFor="conn-key"
                className="text-[12.5px] text-muted-foreground-1"
              >
                API key
                {selectedPreset?.apiKeyOptional && !isEdit && (
                  <span className="ml-1 font-normal text-muted-foreground-3">
                    (optional)
                  </span>
                )}
              </Label>
              {isEdit && editingProvider?.hasApiKey && (
                <Pressable
                  type="button"
                  onClick={onToggleClearApiKey}
                  className="cursor-pointer text-[11.5px] text-muted-foreground-2 transition-colors hover:text-foreground"
                >
                  {clearApiKey ? "Keep existing key" : "Clear saved key"}
                </Pressable>
              )}
            </div>
            <div className="relative flex items-center">
              <Input
                id="conn-key"
                type={showKey ? "text" : "password"}
                value={apiKey}
                disabled={clearApiKey}
                onChange={(e) => onApiKeyChange(e.target.value)}
                placeholder={
                  clearApiKey
                    ? "Saved key will be removed"
                    : isEdit
                      ? "Leave blank to keep existing key"
                      : (selectedPreset?.apiKeyPlaceholder ?? "sk-…")
                }
                className="h-9 rounded-lg pr-9 font-mono text-[12.5px]"
                autoComplete="off"
                spellCheck={false}
              />
              <Pressable
                type="button"
                aria-label={showKey ? "Hide API key" : "Show API key"}
                onClick={onToggleShowKey}
                disabled={clearApiKey}
                className="absolute right-2 flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:text-foreground disabled:pointer-events-none disabled:opacity-40"
              >
                {showKey ? (
                  <EyeOff className="size-3.5" />
                ) : (
                  <Eye className="size-3.5" />
                )}
              </Pressable>
            </div>
            {isEdit && editingProvider?.hasApiKey && !clearApiKey && !apiKey && (
              <span className="inline-flex items-center gap-1.5 text-[11.5px] text-muted-foreground-2">
                <Lock className="size-3" aria-hidden="true" />
                <span>
                  Saved
                  <span className="ml-1 font-mono tabular-nums text-muted-foreground-3">
                    {editingProvider.apiKeyHint || SECRET_MASK_PREFIX}
                  </span>
                </span>
                <span className="text-muted-foreground-3">
                  · type a new key to replace it
                </span>
              </span>
            )}
          </div>

          {isCheckValidForCurrent && probeResult && (
            <div className="flex items-center gap-2 rounded-xl bg-emerald-500/10 px-3.5 py-2.5 text-[12.5px] text-emerald-700 dark:text-emerald-400">
              <Check className="size-3.5 shrink-0" />
              <span className="min-w-0 flex-1 tabular-nums">
                Connected · {probeResult.latencyMs}ms ·{" "}
                {probeResult.models.length}{" "}
                {probeResult.models.length === 1 ? "model" : "models"}
              </span>
            </div>
          )}

          {isCheckFailedForCurrent && probeResult && (
            <div
              role="alert"
              className="flex items-start gap-2 rounded-xl bg-destructive-soft/65 px-3.5 py-2.5 text-[12.5px] text-destructive"
            >
              <span className="min-w-0 flex-1 leading-relaxed">
                {probeResult.error || "Unable to connect to endpoint"}
              </span>
            </div>
          )}

          {isCheckStale && (
            <div className="rounded-xl bg-secondary/45 px-3.5 py-2 text-[12.5px] text-muted-foreground-2">
              Details changed since the last check.
            </div>
          )}
        </div>

        <Disclosure
          label={isEdit ? "Details" : "More options"}
          open={moreOpen}
          onOpenChange={onMoreOpenChange}
        >
          <div className="flex flex-col gap-4">
            {/* Scope 2-option selector */}
            <div className="flex flex-col gap-1.5">
              <span className="text-[12.5px] font-medium text-muted-foreground-1">
                Scope
              </span>
              <div
                role="radiogroup"
                aria-label="Connection scope"
                className="grid grid-cols-2 gap-2"
              >
                {(
                  [
                    {
                      value: "personal" as const,
                      title: "Personal",
                      subtitle: "Private to your account",
                      Icon: Lock,
                    },
                    {
                      value: "workspace" as const,
                      title: "Workspace",
                      subtitle: "Shared with teammates",
                      Icon: Users,
                    },
                  ] as const
                ).map((opt) => {
                  const active = scope === opt.value;
                  // Members can't share; a saved shared connection stays shared (no owner).
                  const locked =
                    !active &&
                    ((opt.value === "workspace" && !canShare) ||
                      (opt.value === "personal" &&
                        editingProvider?.scope === "workspace"));
                  return (
                    <Pressable
                      key={opt.value}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      disabled={locked}
                      title={locked ? ADMIN_ONLY_HINT : undefined}
                      onClick={() => onScopeChange(opt.value)}
                      className={cn(
                        "flex cursor-pointer items-start gap-2.5 rounded-xl px-3.5 py-2.5 text-left transition-all outline-none focus-visible:ring-2 focus-visible:ring-ring/25 disabled:cursor-not-allowed disabled:opacity-50",
                        active
                          ? "bg-secondary/85 text-foreground ring-1 ring-foreground/20"
                          : "bg-secondary/35 text-muted-foreground-1 hover:bg-secondary/60 hover:text-foreground",
                      )}
                    >
                      <opt.Icon className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-1" />
                      <span className="flex min-w-0 flex-col gap-0.5">
                        <span className="truncate text-[13px] font-medium text-foreground">
                          {opt.title}
                        </span>
                        <span className="truncate text-[11.5px] text-muted-foreground-2">
                          {opt.subtitle}
                        </span>
                      </span>
                    </Pressable>
                  );
                })}
              </div>
            </div>

            {/* Name */}
            <div className="flex flex-col gap-1.5">
              <Label
                htmlFor="conn-name"
                className="text-[12.5px] text-muted-foreground-1"
              >
                Name
              </Label>
              <Input
                id="conn-name"
                value={name}
                onChange={(e) => onNameChange(e.target.value)}
                placeholder={selectedPreset?.defaultName || "My custom endpoint"}
                className="h-9 rounded-lg"
              />
            </div>

            {!showUrlUpFront && (
              <div className="flex flex-col gap-1.5">
                <Label
                  htmlFor="conn-url"
                  className="text-[12.5px] text-muted-foreground-1"
                >
                  Base URL
                </Label>
                <Input
                  id="conn-url"
                  value={baseUrl}
                  onChange={(e) => onBaseUrlChange(e.target.value)}
                  placeholder="https://api.example.com/v1"
                  className="h-9 rounded-lg font-mono text-[12.5px]"
                  autoComplete="off"
                  spellCheck={false}
                />
              </div>
            )}

            {/* API format 3-segment toggle */}
            <div className="flex flex-col gap-1.5">
              <span className="text-[12.5px] font-medium text-muted-foreground-1">
                API format
              </span>
              <div
                role="radiogroup"
                aria-label="API format"
                className="grid grid-cols-3 gap-1 rounded-xl bg-secondary/55 p-1"
              >
                {WIRE_API_OPTIONS.map((opt) => {
                  const active = wireApi === opt.value;
                  return (
                    <Pressable
                      key={opt.value}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      onClick={() => onWireApiChange(opt.value)}
                      className={cn(
                        "cursor-pointer whitespace-nowrap rounded-lg px-2 py-1.5 text-center text-[12px] transition-all outline-none focus-visible:ring-2 focus-visible:ring-ring/25",
                        active
                          ? "bg-card font-medium text-foreground shadow-plate"
                          : "text-muted-foreground-2 hover:text-foreground",
                      )}
                    >
                      {opt.label}
                    </Pressable>
                  );
                })}
              </div>
            </div>

            {/* Custom Headers */}
            <div className="flex flex-col gap-2">
              <div className="flex items-center justify-between gap-2">
                <span className="text-[12.5px] font-medium text-muted-foreground-1">
                  Headers
                </span>
                <Pressable
                  type="button"
                  onClick={onAddHeader}
                  className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-2 text-[11.5px] font-medium text-muted-foreground-1 transition-colors hover:bg-secondary/75 hover:text-foreground"
                >
                  <Plus className="size-3" />
                  <span>Add header</span>
                </Pressable>
              </div>
              {headers.length > 0 && (
                <div className="flex flex-col gap-1.5">
                  {headers.map((row) => (
                    <div
                      key={row.id}
                      className="grid grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)_auto] items-center gap-1.5"
                    >
                      <Input
                        value={row.key}
                        onChange={(e) =>
                          onUpdateHeader(row.id, "key", e.target.value)
                        }
                        placeholder="Header name"
                        aria-label="Header name"
                        className="h-8 rounded-lg font-mono text-[12px]"
                        autoComplete="off"
                        spellCheck={false}
                        readOnly={row.saved}
                      />
                      {row.saved ? (
                        <SavedSecretValue
                          masked={row.value}
                          label={row.key}
                          onReplace={() => onReplaceHeader(row.id)}
                        />
                      ) : (
                        <Input
                          value={row.value}
                          onChange={(e) =>
                            onUpdateHeader(row.id, "value", e.target.value)
                          }
                          placeholder="Value"
                          aria-label="Header value"
                          className="h-8 rounded-lg font-mono text-[12px]"
                          autoComplete="off"
                          spellCheck={false}
                        />
                      )}
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label="Remove header"
                        onClick={() => onRemoveHeader(row.id)}
                        className="rounded-lg text-muted-foreground-2 hover:text-foreground"
                      >
                        <X className="size-3.5" />
                      </Button>
                    </div>
                  ))}
                </div>
              )}
            </div>

            <div className="flex items-center gap-2.5">
              <Pressable
                type="button"
                disabled={isChecking || !baseUrl.trim()}
                onClick={onCheckConnection}
                className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/75 px-3.5 text-[13px] font-medium text-foreground transition-colors hover:bg-secondary disabled:pointer-events-none disabled:opacity-50"
              >
                {isChecking && <DotGridLoader size={11} />}
                <span>{isChecking ? "Checking…" : checkButtonLabel}</span>
              </Pressable>
              <span className="text-[12.5px] text-muted-foreground-2">
                Also lists the models.
              </span>
            </div>

            {/* Models Section (flat borderless inset panel, hairline separated) */}
            <ConnectionModelsPicker
              availableModels={availableModels}
              visibleModels={visibleModels}
              selectedModels={selectedModels}
              modelFilter={modelFilter}
              newModelInput={newModelInput}
              checkButtonLabel={checkButtonLabel}
              onModelFilterChange={onModelFilterChange}
              onNewModelInputChange={onNewModelInputChange}
              onSelectAll={onSelectAllModels}
              onSelectNone={onSelectNoModels}
              onToggleModel={onToggleModel}
              onAddCustomModel={onAddCustomModel}
            />
          </div>
        </Disclosure>
      </div>

      {/* Sticky footer: one primary action that verifies, then saves. */}
      <div className="flex shrink-0 items-center justify-between gap-3 border-t border-border-1 bg-card px-6 py-3.5">
        <div className="min-w-0 text-[12px] text-muted-foreground-2">
          {isCheckValidForCurrent && (
            <ConnectionStatusPill
              tone="connected"
              label="Verified"
              className="px-2 py-0.5 text-[11px]"
            />
          )}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Pressable
            type="button"
            onClick={onClose}
            className="inline-flex h-8 cursor-pointer items-center rounded-lg px-3 text-[13px] font-medium text-muted-foreground-1 transition-colors hover:bg-secondary/75 hover:text-foreground"
          >
            Cancel
          </Pressable>
          <Button type="submit" disabled={!canStart} variant="plate">
            {(isSubmitting || isChecking) && <DotGridLoader size={11} />}
            <span>
              {isChecking
                ? "Checking…"
                : isSubmitting
                  ? isEdit
                    ? "Saving…"
                    : "Adding…"
                  : isEdit
                    ? "Save changes"
                    : primaryConfigureLabel}
            </span>
          </Button>
        </div>
      </div>
    </form>
  );
}
