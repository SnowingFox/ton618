import * as React from "react";
import {
  ArrowLeft,
  Check,
  Copy,
  Eye,
  EyeOff,
  Laptop,
  Loader2,
  Lock,
  Plus,
  Search,
  Terminal,
  Users,
  X,
} from "lucide-react";
import {
  useCreateProvider,
  useDiscoverProviders,
  usePlatform,
  useProbeProvider,
  useProbeQuotas,
  useUpdateProvider,
  type ProbeProviderResult,
  type ProviderConfig,
  type ProviderWireApi,
} from "@ton618/core";
import {
  Button,
  Input,
  Label,
  ProviderLogo,
  Sheet,
  SheetContent,
  SheetTitle,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { QuotaWindows } from "../quota-windows";
import { StatusDot } from "../settings-page-header";
import { describeSubscription, type SubscriptionView } from "./model-catalog";
import {
  PROVIDER_PRESETS,
  WIRE_API_OPTIONS,
  connectionCheckFingerprint,
  filterProviderPresets,
  findPresetForProvider,
  formatHostFromUrl,
  groupProviderPresets,
  headersListToRecord,
  mergeModels,
  recordToHeadersList,
  type HeaderRow,
  type ProviderPreset,
} from "./provider-presets";

export interface AddConnectionSheetProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editingProvider?: ProviderConfig | null;
  subscriptions: readonly SubscriptionView[];
  magpieReachable?: boolean;
}

type SheetStep = "picker" | "subscription" | "configure";

interface ProbeState {
  fingerprint: string;
  result: ProbeProviderResult;
}

export function AddConnectionSheet({
  open,
  onOpenChange,
  editingProvider = null,
  subscriptions,
  magpieReachable = false,
}: AddConnectionSheetProps): React.JSX.Element {
  const platform = usePlatform();
  const isDesktop = platform.isDesktop;
  const createProvider = useCreateProvider();
  const updateProvider = useUpdateProvider();
  const probeProvider = useProbeProvider();
  const discoverProviders = useDiscoverProviders();
  const probeQuotas = useProbeQuotas();

  const isEdit = Boolean(editingProvider);

  const [step, setStep] = React.useState<SheetStep>("picker");
  const [search, setSearch] = React.useState("");
  const [selectedPreset, setSelectedPreset] =
    React.useState<ProviderPreset | null>(null);

  // Endpoint configuration fields
  const [name, setName] = React.useState("");
  const [kind, setKind] = React.useState<string>("custom");
  const [scope, setScope] = React.useState<"personal" | "workspace">("personal");
  const [baseUrl, setBaseUrl] = React.useState("");
  const [wireApi, setWireApi] =
    React.useState<ProviderWireApi>("chat_completions");
  const [apiKey, setApiKey] = React.useState("");
  const [showKey, setShowKey] = React.useState(false);
  const [clearApiKey, setClearApiKey] = React.useState(false);
  const [headers, setHeaders] = React.useState<HeaderRow[]>([]);
  const [availableModels, setAvailableModels] = React.useState<string[]>([]);
  const [selectedModels, setSelectedModels] = React.useState<string[]>([]);
  const [modelFilter, setModelFilter] = React.useState("");
  const [newModelInput, setNewModelInput] = React.useState("");

  // Verification states
  const [probeState, setProbeState] = React.useState<ProbeState | null>(null);
  const [subChecked, setSubChecked] = React.useState(false);
  const [copiedCmd, setCopiedCmd] = React.useState(false);

  const nextHeaderIdRef = React.useRef(0);

  // Hydrate or reset form when sheet opens or target changes.
  React.useEffect(() => {
    if (!open) return;

    setSearch("");
    setShowKey(false);
    setModelFilter("");
    setNewModelInput("");
    setProbeState(null);
    setSubChecked(false);
    setCopiedCmd(false);

    if (editingProvider) {
      const matched = findPresetForProvider(editingProvider) ?? null;
      const initialModels = mergeModels(editingProvider.models ?? [], []);
      setSelectedPreset(matched);
      setStep("configure");
      setName(editingProvider.name);
      setKind(editingProvider.kind || "custom");
      setScope(editingProvider.scope === "workspace" ? "workspace" : "personal");
      setBaseUrl(editingProvider.baseUrl ?? "");
      setWireApi(
        (editingProvider.wireApi as ProviderWireApi) || "chat_completions",
      );
      setApiKey("");
      setClearApiKey(false);
      setHeaders(recordToHeadersList(editingProvider.headers));
      setAvailableModels(initialModels);
      setSelectedModels(initialModels);
    } else {
      setSelectedPreset(null);
      setStep("picker");
      setName("");
      setKind("custom");
      setScope("personal");
      setBaseUrl("");
      setWireApi("chat_completions");
      setApiKey("");
      setClearApiKey(false);
      setHeaders([]);
      setAvailableModels([]);
      setSelectedModels([]);
    }
  }, [open, editingProvider]);

  const selectPreset = React.useCallback((preset: ProviderPreset) => {
    setSelectedPreset(preset);
    setName(preset.defaultName);
    setKind(preset.kind);
    setScope("personal");
    setBaseUrl(preset.defaultBaseUrl);
    setWireApi(preset.defaultWireApi);
    setApiKey("");
    setShowKey(false);
    setClearApiKey(false);
    setHeaders([]);
    setAvailableModels([]);
    setSelectedModels([]);
    setModelFilter("");
    setNewModelInput("");
    setProbeState(null);
    setSubChecked(false);
    setStep(preset.mode === "subscription" ? "subscription" : "configure");
  }, []);

  const switchSubscriptionToApiKey = React.useCallback(() => {
    if (!selectedPreset) return;
    const apiPreset =
      PROVIDER_PRESETS.find(
        (p) => p.mode === "endpoint" && p.kind === selectedPreset.kind,
      ) ?? selectedPreset;
    setSelectedPreset(apiPreset);
    setName(apiPreset.defaultName);
    setKind(apiPreset.kind);
    setBaseUrl(apiPreset.defaultBaseUrl);
    setWireApi(apiPreset.defaultWireApi);
    setApiKey("");
    setShowKey(false);
    setClearApiKey(false);
    setHeaders([]);
    setAvailableModels([]);
    setSelectedModels([]);
    setProbeState(null);
    setStep("configure");
  }, [selectedPreset]);

  const initialFingerprint = React.useMemo(() => {
    if (!editingProvider) return null;
    return connectionCheckFingerprint({
      kind: editingProvider.kind || "custom",
      baseUrl: editingProvider.baseUrl ?? "",
      wireApi:
        (editingProvider.wireApi as ProviderWireApi) || "chat_completions",
      apiKey: "",
      clearApiKey: false,
      headers: recordToHeadersList(editingProvider.headers),
    });
  }, [editingProvider]);

  const currentFingerprint = React.useMemo(
    () =>
      connectionCheckFingerprint({
        kind,
        baseUrl,
        wireApi,
        apiKey,
        clearApiKey,
        headers,
      }),
    [kind, baseUrl, wireApi, apiKey, clearApiKey, headers],
  );

  const credentialsModified =
    !isEdit || currentFingerprint !== initialFingerprint;
  const isCheckValidForCurrent = Boolean(
    probeState?.result.ok && probeState.fingerprint === currentFingerprint,
  );
  const isCheckFailedForCurrent = Boolean(
    probeState &&
      !probeState.result.ok &&
      probeState.fingerprint === currentFingerprint,
  );
  const isCheckStale = Boolean(
    probeState?.result.ok && probeState.fingerprint !== currentFingerprint,
  );

  const isVerified = !credentialsModified || isCheckValidForCurrent;
  const isSubmitting = createProvider.isPending || updateProvider.isPending;
  const canSubmit =
    Boolean(baseUrl.trim()) && isVerified && !isSubmitting;

  const handleAddHeader = () => {
    nextHeaderIdRef.current += 1;
    setHeaders((prev) => [
      ...prev,
      { id: `new-hdr-${nextHeaderIdRef.current}`, key: "", value: "" },
    ]);
  };

  const handleUpdateHeader = (
    id: string,
    field: "key" | "value",
    val: string,
  ) => {
    setHeaders((prev) =>
      prev.map((row) => (row.id === id ? { ...row, [field]: val } : row)),
    );
  };

  const handleRemoveHeader = (id: string) => {
    setHeaders((prev) => prev.filter((row) => row.id !== id));
  };

  const handleCheckConnection = async () => {
    const trimmedUrl = baseUrl.trim();
    if (!trimmedUrl) {
      toast.error("Enter a Base URL first");
      return;
    }

    const fp = currentFingerprint;
    try {
      const result = await probeProvider.mutateAsync({
        providerId:
          editingProvider && !clearApiKey ? editingProvider.id : undefined,
        kind,
        baseUrl: trimmedUrl,
        wireApi,
        apiKey: apiKey.trim() || undefined,
        headers: headersListToRecord(headers),
      });

      setProbeState({ fingerprint: fp, result });

      if (result.ok && result.models.length > 0) {
        const previousSet = new Set(availableModels);
        const newlyDiscovered = result.models.filter((m) => !previousSet.has(m));
        setAvailableModels((prev) => mergeModels(prev, result.models));
        setSelectedModels((prev) =>
          prev.length === 0
            ? mergeModels([], result.models)
            : mergeModels(prev, newlyDiscovered),
        );
      }
    } catch (err) {
      setProbeState({
        fingerprint: fp,
        result: {
          ok: false,
          latencyMs: 0,
          models: [],
          error: err instanceof Error ? err.message : "Verification failed",
        },
      });
    }
  };

  const handleToggleModel = (modelId: string) => {
    setSelectedModels((prev) =>
      prev.includes(modelId)
        ? prev.filter((id) => id !== modelId)
        : [...prev, modelId],
    );
  };

  const handleAddCustomModel = () => {
    const trimmed = newModelInput.trim();
    if (!trimmed) return;
    setAvailableModels((prev) => mergeModels(prev, [trimmed]));
    setSelectedModels((prev) => mergeModels(prev, [trimmed]));
    setNewModelInput("");
  };

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!canSubmit) return;

    const trimmedUrl = baseUrl.trim();
    const resolvedName =
      name.trim() ||
      selectedPreset?.defaultName ||
      formatHostFromUrl(trimmedUrl) ||
      "Custom endpoint";
    const headersRecord = headersListToRecord(headers);

    if (editingProvider) {
      updateProvider.mutate(
        {
          id: editingProvider.id,
          input: {
            name: resolvedName,
            kind,
            scope,
            baseUrl: trimmedUrl,
            wireApi,
            apiKey: apiKey.trim() ? apiKey.trim() : undefined,
            clearApiKey: clearApiKey || undefined,
            headers: headersRecord,
            models: selectedModels,
          },
        },
        {
          onSuccess: (saved) => {
            toast.success(`Updated ${saved.name}`);
            onOpenChange(false);
          },
          onError: (err) => toast.error(err.message),
        },
      );
      return;
    }

    createProvider.mutate(
      {
        name: resolvedName,
        kind,
        routeKind: "byok",
        scope,
        baseUrl: trimmedUrl,
        wireApi,
        apiKey: apiKey.trim() || undefined,
        headers:
          Object.keys(headersRecord).length > 0 ? headersRecord : undefined,
        models: selectedModels,
        enabled: true,
      },
      {
        onSuccess: (created) => {
          toast.success(`Connected ${created.name}`);
          onOpenChange(false);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleSubscriptionCheck = async () => {
    try {
      await Promise.all([
        discoverProviders.mutateAsync(undefined),
        probeQuotas.mutateAsync(undefined),
      ]);
      setSubChecked(true);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed to check status");
    }
  };

  const handleCopyCli = async (cmd: string) => {
    if (await copyText(cmd)) {
      setCopiedCmd(true);
      window.setTimeout(() => setCopiedCmd(false), 1500);
    }
  };

  const filteredGroups = React.useMemo(
    () => groupProviderPresets(filterProviderPresets(search)),
    [search],
  );

  const subscriptionByKey = React.useMemo(() => {
    const map = new Map<string, SubscriptionView>();
    for (const sub of subscriptions) {
      map.set(sub.key, sub);
    }
    return map;
  }, [subscriptions]);

  const activeSubView = selectedPreset?.subscriptionKey
    ? subscriptionByKey.get(selectedPreset.subscriptionKey)
    : undefined;
  const activeSubConnected =
    activeSubView?.authState === "subscription" ||
    activeSubView?.authState === "api_key";

  const visibleModels = React.useMemo(() => {
    const q = modelFilter.trim().toLowerCase();
    if (!q) return availableModels;
    return availableModels.filter((m) => m.toLowerCase().includes(q));
  }, [availableModels, modelFilter]);

  const headerLogo = selectedPreset?.logo ?? kind;
  const configureTitle = editingProvider
    ? `Edit ${editingProvider.name}`
    : selectedPreset?.id === "custom"
      ? "Connect a custom endpoint"
      : selectedPreset
        ? `Connect ${selectedPreset.name}`
        : "Connect endpoint";

  const checkButtonLabel =
    selectedPreset?.group === "api_keys" && selectedPreset.id !== "custom"
      ? "Check key"
      : "Check connection";

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        showCloseButton={false}
        className="flex h-full w-full flex-col gap-0 bg-panel p-0 sm:max-w-[540px]"
      >
        {step === "picker" && (
          <>
            <div className="flex shrink-0 items-center justify-between gap-3 border-b border-border-1 px-5 py-3.5">
              <SheetTitle className="text-body font-medium text-foreground">
                Add a connection
              </SheetTitle>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label="Close"
                onClick={() => onOpenChange(false)}
              >
                <X className="size-4 text-muted-foreground-2" />
              </Button>
            </div>

            <div className="shrink-0 border-b border-border-1 px-5 py-3">
              <div className="flex h-9 items-center gap-2 rounded-md border border-border-2 bg-field-bg px-3 focus-within:border-ring">
                <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
                <input
                  type="text"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder="Search providers"
                  autoFocus
                  className="h-full min-w-0 flex-1 bg-transparent text-caption text-foreground outline-none placeholder:text-muted-foreground-2"
                />
                {search && (
                  <button
                    type="button"
                    aria-label="Clear search"
                    onClick={() => setSearch("")}
                    className="flex size-5 cursor-pointer items-center justify-center rounded text-muted-foreground-2 hover:text-foreground"
                  >
                    <X className="size-3" />
                  </button>
                )}
              </div>
            </div>

            <div className="min-h-0 flex-1 overflow-y-auto px-5 py-4">
              {filteredGroups.length === 0 ? (
                <div className="flex flex-col items-center gap-3 py-10 text-center">
                  <p className="text-caption text-muted-foreground-2">
                    No providers match “{search.trim()}”.
                  </p>
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    onClick={() => {
                      const customPreset = PROVIDER_PRESETS.find(
                        (p) => p.id === "custom",
                      );
                      if (customPreset) selectPreset(customPreset);
                    }}
                  >
                    Configure custom endpoint
                  </Button>
                </div>
              ) : (
                <div className="flex flex-col gap-5">
                  {filteredGroups.map((group) => (
                    <div key={group.id} className="flex flex-col gap-2">
                      <div className="flex items-center justify-between gap-2">
                        <div className="text-micro font-medium text-muted-foreground-2">
                          {group.label}
                        </div>
                        {group.id === "subscriptions" && !isDesktop && (
                          <span className="inline-flex items-center gap-1 text-[10px] text-muted-foreground-2">
                            <Laptop className="size-2.5" />
                            <span>Local CLI &amp; Magpie import requires Desktop relay</span>
                          </span>
                        )}
                      </div>
                      <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                        {group.items.map((preset) => {
                          const sub = preset.subscriptionKey
                            ? subscriptionByKey.get(preset.subscriptionKey)
                            : undefined;
                          const isConnected =
                            sub?.authState === "subscription" ||
                            sub?.authState === "api_key";
                          const isDesktopLocalPreset =
                            group.id === "subscriptions";
                          const badgeText =
                            preset.mode === "subscription" && isConnected
                              ? "Connected"
                              : preset.id === "magpie" && magpieReachable
                                ? "Active"
                                : !isDesktop && isDesktopLocalPreset
                                  ? "Desktop only"
                                  : null;

                          return (
                            <button
                              key={preset.id}
                              type="button"
                              onClick={() => selectPreset(preset)}
                              className="group flex cursor-pointer items-center gap-3 rounded-lg border border-border-1 bg-card px-3 py-2.5 text-left transition-colors hover:border-border-3 hover:bg-card-hover focus-visible:ring-2 focus-visible:ring-ring/40 focus-visible:outline-none"
                            >
                              <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-border-1 bg-section text-muted-foreground-1 transition-colors group-hover:text-foreground">
                                <ProviderLogo
                                  provider={preset.logo}
                                  size={16}
                                  mono
                                />
                              </span>
                              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                                <div className="flex items-center gap-1.5">
                                  <span className="truncate text-label font-medium text-foreground">
                                    {preset.name}
                                  </span>
                                  {badgeText && (
                                    <span className="shrink-0 rounded border border-border-1 bg-section px-1.5 py-px text-[10px] font-medium text-muted-foreground-2">
                                      {badgeText}
                                    </span>
                                  )}
                                </div>
                                <span className="truncate text-micro text-muted-foreground-2">
                                  {preset.subtitle}
                                </span>
                              </div>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </>
        )}

        {step === "subscription" && selectedPreset && (
          <>
            <div className="flex shrink-0 items-center justify-between gap-2.5 border-b border-border-1 px-5 py-3.5">
              <div className="flex min-w-0 items-center gap-2.5">
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label="Back to providers"
                  onClick={() => setStep("picker")}
                >
                  <ArrowLeft className="size-4 text-muted-foreground-1" />
                </Button>
                <span className="flex size-7 shrink-0 items-center justify-center rounded-md border border-border-1 bg-section">
                  <ProviderLogo provider={selectedPreset.logo} size={15} mono />
                </span>
                <SheetTitle className="truncate text-body font-medium text-foreground">
                  Connect {selectedPreset.name}
                </SheetTitle>
              </div>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label="Close"
                onClick={() => onOpenChange(false)}
              >
                <X className="size-4 text-muted-foreground-2" />
              </Button>
            </div>

            <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-5 py-5">
              {!isDesktop && (
                <div className="flex items-start gap-2.5 rounded-lg border-[0.5px] border-border-2 bg-secondary/60 px-3.5 py-2.5 text-caption">
                  <Laptop className="mt-0.5 size-4 shrink-0 text-muted-foreground-1" />
                  <div className="flex min-w-0 flex-col gap-0.5">
                    <span className="font-medium text-foreground">
                      Desktop only for local CLI discovery
                    </span>
                    <span className="text-micro text-muted-foreground-2">
                      Importing local {selectedPreset.name} CLI credentials requires the TON 618 Desktop app relay. On the web, open Desktop or switch to an API key below.
                    </span>
                  </div>
                </div>
              )}

              {/* Local discovery status */}
              <div className="flex flex-col gap-3 rounded-lg border border-border-1 bg-card p-4">
                <div className="flex items-start justify-between gap-3">
                  <div className="flex min-w-0 flex-col gap-0.5">
                    <div className="flex items-center gap-2">
                      <StatusDot tone={activeSubConnected ? "ok" : "off"} />
                      <span className="text-label font-medium text-foreground">
                        {activeSubConnected
                          ? `${selectedPreset.name} subscription connected`
                          : `${selectedPreset.name} CLI not signed in`}
                      </span>
                    </div>
                    <p className="text-caption text-muted-foreground-2">
                      {activeSubView
                        ? describeSubscription(activeSubView)
                        : "Discover local credentials signed in on your machine or devbox."}
                    </p>
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    disabled={
                      discoverProviders.isPending || probeQuotas.isPending
                    }
                    onClick={() => void handleSubscriptionCheck()}
                  >
                    {(discoverProviders.isPending || probeQuotas.isPending) && (
                      <Loader2 className="size-3 animate-spin" />
                    )}
                    <span>Check connection</span>
                  </Button>
                </div>

                {activeSubView && activeSubView.windows.length > 0 && (
                  <div className="border-t border-border-1 pt-3">
                    <QuotaWindows
                      windows={activeSubView.windows}
                      className="justify-start"
                    />
                  </div>
                )}

                {subChecked && (
                  <div className="flex items-center gap-2 rounded-md border border-border-1 bg-section/60 px-3 py-2 text-caption text-muted-foreground-1">
                    <StatusDot tone={activeSubConnected ? "ok" : "off"} />
                    <span>
                      {activeSubConnected
                        ? "Local discovery confirmed active credentials."
                        : "No active session detected yet. Sign in below, then check again."}
                    </span>
                  </div>
                )}
              </div>

              {/* CLI sign-in hint */}
              {selectedPreset.cliLoginCommand && (
                <div className="flex flex-col gap-2.5 rounded-lg border border-border-1 bg-card p-4">
                  <div className="flex items-center gap-2 text-label font-medium text-foreground">
                    <Terminal className="size-3.5 text-muted-foreground-2" />
                    <span>Sign in on your devbox</span>
                  </div>
                  <p className="text-caption text-muted-foreground-2">
                    Run the CLI login command in your terminal. ton618 picks up
                    your subscription automatically without storing raw tokens.
                  </p>
                  <div className="flex items-center justify-between gap-2 rounded-md border border-border-1 bg-section px-3 py-2">
                    <code className="font-mono text-caption text-foreground">
                      {selectedPreset.cliLoginCommand}
                    </code>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label="Copy login command"
                      onClick={() =>
                        void handleCopyCli(selectedPreset.cliLoginCommand!)
                      }
                    >
                      {copiedCmd ? (
                        <Check className="size-3.5 text-foreground" />
                      ) : (
                        <Copy className="size-3.5 text-muted-foreground-2" />
                      )}
                    </Button>
                  </div>
                </div>
              )}

              {/* Fallback to API key */}
              <div className="flex items-center justify-between gap-3 rounded-lg border border-border-1 bg-section/40 px-4 py-3">
                <div className="flex flex-col gap-0.5">
                  <span className="text-label font-medium text-foreground">
                    Prefer an API key?
                  </span>
                  <span className="text-caption text-muted-foreground-2">
                    Configure a direct endpoint and API key instead.
                  </span>
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={switchSubscriptionToApiKey}
                >
                  Use API key
                </Button>
              </div>
            </div>

            <div className="flex shrink-0 items-center justify-end gap-2 border-t border-border-1 bg-panel px-5 py-3">
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => onOpenChange(false)}
              >
                Done
              </Button>
            </div>
          </>
        )}

        {step === "configure" && (
          <form
            onSubmit={handleSubmit}
            className="flex min-h-0 flex-1 flex-col"
          >
            {/* Sticky Header */}
            <div className="flex shrink-0 items-center justify-between gap-2.5 border-b border-border-1 px-5 py-3.5">
              <div className="flex min-w-0 items-center gap-2.5">
                {!isEdit && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Back to providers"
                    onClick={() => setStep("picker")}
                  >
                    <ArrowLeft className="size-4 text-muted-foreground-1" />
                  </Button>
                )}
                <span className="flex size-7 shrink-0 items-center justify-center rounded-md border border-border-1 bg-section">
                  <ProviderLogo provider={headerLogo} size={15} mono />
                </span>
                <SheetTitle className="truncate text-body font-medium text-foreground">
                  {configureTitle}
                </SheetTitle>
              </div>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label="Close"
                onClick={() => onOpenChange(false)}
              >
                <X className="size-4 text-muted-foreground-2" />
              </Button>
            </div>

            {/* Scrollable Body */}
            <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-5 py-5">
              {!isDesktop && kind === "magpie" && (
                <div className="flex items-start gap-2.5 rounded-lg border-[0.5px] border-border-2 bg-secondary/60 px-3.5 py-2.5 text-caption">
                  <Laptop className="mt-0.5 size-4 shrink-0 text-muted-foreground-1" />
                  <div className="flex min-w-0 flex-col gap-0.5">
                    <span className="font-medium text-foreground">
                      Desktop only for local Magpie
                    </span>
                    <span className="text-micro text-muted-foreground-2">
                      Local Magpie on 127.0.0.1 requires the TON 618 Desktop app relay and stays strictly private to your account.
                    </span>
                  </div>
                </div>
              )}

              {/* Endpoint Section */}
              <div className="flex flex-col gap-3.5">
                <div className="text-micro font-medium tracking-[0.02em] text-muted-foreground-2 uppercase">
                  Endpoint
                </div>

                {/* Scope 2-option toggle */}
                <div className="flex flex-col gap-1.5">
                  <span className="text-caption font-medium text-muted-foreground-1">
                    Scope
                  </span>
                  <div
                    role="radiogroup"
                    aria-label="Connection scope"
                    className="grid grid-cols-2 gap-1.5"
                  >
                    {(
                      [
                        {
                          value: "personal" as const,
                          title: "Personal — only you",
                          subtitle: "Private to your account",
                          Icon: Lock,
                        },
                        {
                          value: "workspace" as const,
                          title: "Workspace — shared with team",
                          subtitle: "Available to workspace members",
                          Icon: Users,
                        },
                      ] as const
                    ).map((opt) => {
                      const active = scope === opt.value;
                      return (
                        <button
                          key={opt.value}
                          type="button"
                          role="radio"
                          aria-checked={active}
                          onClick={() => setScope(opt.value)}
                          className={cn(
                            "flex cursor-pointer items-start gap-2 rounded-lg border-[0.5px] px-2.5 py-2 text-left transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/40",
                            active
                              ? "border-ring bg-secondary text-foreground"
                              : "border-border-2 bg-card text-muted-foreground-1 hover:bg-secondary/50 hover:text-foreground",
                          )}
                        >
                          <opt.Icon className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-1" />
                          <span className="flex min-w-0 flex-col gap-0.5">
                            <span className="truncate text-caption font-medium text-foreground">
                              {opt.title}
                            </span>
                            <span className="truncate text-micro text-muted-foreground-2">
                              {opt.subtitle}
                            </span>
                          </span>
                        </button>
                      );
                    })}
                  </div>
                </div>

                {/* Name */}
                <div className="flex flex-col gap-1.5">
                  <Label
                    htmlFor="conn-name"
                    className="text-caption text-muted-foreground-1"
                  >
                    Name
                  </Label>
                  <Input
                    id="conn-name"
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    placeholder={
                      selectedPreset?.defaultName || "My custom endpoint"
                    }
                  />
                </div>

                {/* Base URL */}
                <div className="flex flex-col gap-1.5">
                  <Label
                    htmlFor="conn-url"
                    className="text-caption text-muted-foreground-1"
                  >
                    Base URL
                  </Label>
                  <Input
                    id="conn-url"
                    value={baseUrl}
                    onChange={(e) => setBaseUrl(e.target.value)}
                    placeholder="https://api.example.com/v1"
                    className="font-mono text-caption"
                    autoComplete="off"
                    spellCheck={false}
                  />
                </div>

                {/* API format 3-segment toggle */}
                <div className="flex flex-col gap-1.5">
                  <span className="text-caption font-medium text-muted-foreground-1">
                    API format
                  </span>
                  <div
                    role="radiogroup"
                    aria-label="API format"
                    className="grid grid-cols-3 gap-1 rounded-lg border border-border-1 bg-section p-1"
                  >
                    {WIRE_API_OPTIONS.map((opt) => {
                      const active = wireApi === opt.value;
                      return (
                        <button
                          key={opt.value}
                          type="button"
                          role="radio"
                          aria-checked={active}
                          onClick={() => setWireApi(opt.value)}
                          className={cn(
                            "cursor-pointer whitespace-nowrap rounded-md px-2 py-1.5 text-center text-[11.5px] transition-all outline-none focus-visible:ring-2 focus-visible:ring-ring/40",
                            active
                              ? "bg-card font-medium text-foreground shadow-plate ring-1 ring-border-2"
                              : "text-muted-foreground-2 hover:text-foreground",
                          )}
                        >
                          {opt.label}
                        </button>
                      );
                    })}
                  </div>
                </div>

                {/* API key */}
                <div className="flex flex-col gap-1.5">
                  <div className="flex items-center justify-between gap-2">
                    <Label
                      htmlFor="conn-key"
                      className="text-caption text-muted-foreground-1"
                    >
                      API key
                      {selectedPreset?.apiKeyOptional && !isEdit && (
                        <span className="ml-1 font-normal text-muted-foreground-3">
                          (optional)
                        </span>
                      )}
                    </Label>
                    {isEdit && editingProvider?.hasApiKey && (
                      <button
                        type="button"
                        onClick={() => {
                          const next = !clearApiKey;
                          setClearApiKey(next);
                          if (next) setApiKey("");
                        }}
                        className="cursor-pointer text-micro text-muted-foreground-2 transition-colors hover:text-foreground"
                      >
                        {clearApiKey ? "Keep existing key" : "Clear saved key"}
                      </button>
                    )}
                  </div>
                  <div className="relative flex items-center">
                    <Input
                      id="conn-key"
                      type={showKey ? "text" : "password"}
                      value={apiKey}
                      disabled={clearApiKey}
                      onChange={(e) => {
                        setApiKey(e.target.value);
                        if (clearApiKey) setClearApiKey(false);
                      }}
                      placeholder={
                        clearApiKey
                          ? "Saved key will be removed"
                          : isEdit
                            ? "Leave blank to keep existing key"
                            : (selectedPreset?.apiKeyPlaceholder ?? "sk-…")
                      }
                      className="pr-9 font-mono text-caption"
                      autoComplete="off"
                      spellCheck={false}
                    />
                    <button
                      type="button"
                      aria-label={showKey ? "Hide API key" : "Show API key"}
                      onClick={() => setShowKey((prev) => !prev)}
                      disabled={clearApiKey}
                      className="absolute right-2 flex size-6 cursor-pointer items-center justify-center rounded text-muted-foreground-2 transition-colors hover:text-foreground disabled:pointer-events-none disabled:opacity-40"
                    >
                      {showKey ? (
                        <EyeOff className="size-3.5" />
                      ) : (
                        <Eye className="size-3.5" />
                      )}
                    </button>
                  </div>
                  {isEdit && editingProvider?.hasApiKey && !clearApiKey && (
                    <span className="text-micro text-muted-foreground-3">
                      Stored key {editingProvider.apiKeyHint || "configured"} ·
                      reused during verification unless replaced.
                    </span>
                  )}
                </div>

                {/* Custom Headers */}
                <div className="flex flex-col gap-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-caption font-medium text-muted-foreground-1">
                      Headers
                    </span>
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      onClick={handleAddHeader}
                      className="h-6 px-2 text-micro text-muted-foreground-1"
                    >
                      <Plus className="size-3" />
                      <span>Add header</span>
                    </Button>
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
                              handleUpdateHeader(row.id, "key", e.target.value)
                            }
                            placeholder="Header name"
                            aria-label="Header name"
                            className="h-8 font-mono text-caption"
                            autoComplete="off"
                            spellCheck={false}
                          />
                          <Input
                            value={row.value}
                            onChange={(e) =>
                              handleUpdateHeader(
                                row.id,
                                "value",
                                e.target.value,
                              )
                            }
                            placeholder="Value"
                            aria-label="Header value"
                            className="h-8 font-mono text-caption"
                            autoComplete="off"
                            spellCheck={false}
                          />
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-xs"
                            aria-label="Remove header"
                            onClick={() => handleRemoveHeader(row.id)}
                          >
                            <X className="size-3.5 text-muted-foreground-2" />
                          </Button>
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                {/* Pre-connect Verification Row */}
                <div className="flex flex-col gap-2.5 pt-1">
                  <div className="flex flex-wrap items-center gap-2.5">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={probeProvider.isPending || !baseUrl.trim()}
                      onClick={() => void handleCheckConnection()}
                    >
                      {probeProvider.isPending && (
                        <Loader2 className="size-3.5 animate-spin" />
                      )}
                      <span>
                        {probeProvider.isPending
                          ? "Checking…"
                          : checkButtonLabel}
                      </span>
                    </Button>
                    <span className="text-caption text-muted-foreground-2">
                      Checks connectivity and lists the models it serves
                    </span>
                  </div>

                  {isCheckValidForCurrent && probeState && (
                    <div className="flex items-center gap-2.5 rounded-lg border border-border-1 bg-section/60 px-3 py-2.5 text-caption">
                      <StatusDot tone="ok" />
                      <span className="min-w-0 flex-1 text-foreground tabular-nums">
                        Connected · {probeState.result.latencyMs}ms ·{" "}
                        {probeState.result.models.length}{" "}
                        {probeState.result.models.length === 1
                          ? "model"
                          : "models"}{" "}
                        available
                      </span>
                    </div>
                  )}

                  {isCheckFailedForCurrent && probeState && (
                    <div
                      role="alert"
                      className="flex items-start gap-2.5 rounded-lg border border-destructive/25 bg-destructive-soft px-3 py-2.5 text-caption text-destructive"
                    >
                      <StatusDot tone="error" className="mt-1.5" />
                      <span className="min-w-0 flex-1 leading-relaxed">
                        {probeState.result.error ||
                          "Unable to connect to endpoint"}
                      </span>
                    </div>
                  )}

                  {isCheckStale && (
                    <div className="flex items-center gap-2 rounded-lg border border-border-1 bg-section/40 px-3 py-2 text-caption text-muted-foreground-2">
                      <StatusDot tone="off" />
                      <span>
                        Connection details changed — run {checkButtonLabel}{" "}
                        again to verify.
                      </span>
                    </div>
                  )}
                </div>
              </div>

              {/* Models Card */}
              <div className="flex flex-col overflow-hidden rounded-lg border border-border-1 bg-card">
                <div className="flex items-center justify-between gap-2 border-b border-border-1 bg-section/45 px-3.5 py-2">
                  <span className="text-caption font-medium text-foreground tabular-nums">
                    Serves {selectedModels.length}{" "}
                    {selectedModels.length === 1 ? "model" : "models"}
                  </span>
                  {availableModels.length > 0 && (
                    <div className="flex items-center gap-2.5 text-micro">
                      <button
                        type="button"
                        onClick={() =>
                          setSelectedModels([...availableModels])
                        }
                        className="cursor-pointer text-muted-foreground-2 transition-colors hover:text-foreground"
                      >
                        Select all
                      </button>
                      <button
                        type="button"
                        onClick={() => setSelectedModels([])}
                        className="cursor-pointer text-muted-foreground-2 transition-colors hover:text-foreground"
                      >
                        None
                      </button>
                    </div>
                  )}
                </div>

                {availableModels.length > 6 && (
                  <div className="border-b border-border-1 px-2.5 py-1.5">
                    <div className="flex h-7 items-center gap-1.5 rounded-md bg-section px-2">
                      <Search className="size-3 shrink-0 text-muted-foreground-2" />
                      <input
                        type="text"
                        value={modelFilter}
                        onChange={(e) => setModelFilter(e.target.value)}
                        placeholder={`Filter ${availableModels.length} models`}
                        className="h-full min-w-0 flex-1 bg-transparent text-micro text-foreground outline-none placeholder:text-muted-foreground-3"
                      />
                      {modelFilter && (
                        <button
                          type="button"
                          aria-label="Clear model filter"
                          onClick={() => setModelFilter("")}
                          className="cursor-pointer text-muted-foreground-2 hover:text-foreground"
                        >
                          <X className="size-3" />
                        </button>
                      )}
                    </div>
                  </div>
                )}

                {availableModels.length === 0 ? (
                  <div className="px-3.5 py-5 text-center text-caption text-muted-foreground-2">
                    Run {checkButtonLabel} to discover models, or add a model ID
                    manually below.
                  </div>
                ) : visibleModels.length === 0 ? (
                  <div className="px-3.5 py-5 text-center text-caption text-muted-foreground-2">
                    No models match “{modelFilter.trim()}”.
                  </div>
                ) : (
                  <div className="max-h-52 divide-y divide-border-1/60 overflow-y-auto">
                    {visibleModels.map((modelId) => {
                      const checked = selectedModels.includes(modelId);
                      return (
                        <button
                          key={modelId}
                          type="button"
                          role="checkbox"
                          aria-checked={checked}
                          onClick={() => handleToggleModel(modelId)}
                          className="flex w-full cursor-pointer items-center gap-2.5 px-3.5 py-2 text-left transition-colors hover:bg-section/50"
                        >
                          <span
                            className={cn(
                              "flex size-3.5 shrink-0 items-center justify-center rounded-[3px] border transition-colors",
                              checked
                                ? "border-primary bg-primary text-primary-foreground"
                                : "border-border-2 bg-field-bg",
                            )}
                          >
                            {checked && <Check className="size-2.5" />}
                          </span>
                          <span
                            className={cn(
                              "min-w-0 flex-1 truncate font-mono text-caption",
                              checked
                                ? "text-foreground"
                                : "text-muted-foreground-2",
                            )}
                          >
                            {modelId}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                )}

                {/* Inline + Add model row */}
                <div className="flex items-center gap-2 border-t border-border-1 bg-section/25 p-2">
                  <Input
                    value={newModelInput}
                    onChange={(e) => setNewModelInput(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault();
                        handleAddCustomModel();
                      }
                    }}
                    placeholder="Add model ID manually"
                    aria-label="Add model ID"
                    className="h-7 min-w-0 flex-1 font-mono text-caption"
                    autoComplete="off"
                    spellCheck={false}
                  />
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    disabled={!newModelInput.trim()}
                    onClick={handleAddCustomModel}
                  >
                    <Plus className="size-3" />
                    <span>Add model</span>
                  </Button>
                </div>
              </div>
            </div>

            {/* Sticky Footer with Mandatory Verification Gate */}
            <div className="flex shrink-0 items-center justify-between gap-3 border-t border-border-1 bg-panel px-5 py-3">
              <div className="min-w-0 text-micro text-muted-foreground-2">
                {!isVerified ? (
                  <span>
                    {isEdit
                      ? `Run ${checkButtonLabel} to verify updated credentials`
                      : `Run ${checkButtonLabel} to verify before connecting`}
                  </span>
                ) : isCheckValidForCurrent ? (
                  <span className="inline-flex items-center gap-1.5 text-muted-foreground-1">
                    <StatusDot tone="ok" />
                    <span>Verified</span>
                  </span>
                ) : null}
              </div>
              <div className="flex shrink-0 items-center gap-2">
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() => onOpenChange(false)}
                >
                  Cancel
                </Button>
                <Button type="submit" size="sm" disabled={!canSubmit}>
                  {isEdit
                    ? isSubmitting
                      ? "Saving…"
                      : "Save changes"
                    : isSubmitting
                      ? "Connecting…"
                      : "Connect"}
                </Button>
              </div>
            </div>
          </form>
        )}
      </SheetContent>
    </Sheet>
  );
}
