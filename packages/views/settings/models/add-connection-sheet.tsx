import * as React from "react";
import {
  ArrowLeft,
  Check,
  Copy,
  Eye,
  EyeOff,
  Laptop,
  Lock,
  Plus,
  RefreshCw,
  Search,
  Unplug,
  Users,
  X,
} from "lucide-react";
import {
  useCreateProvider,
  useDiscoverProviders,
  useModels,
  usePlatform,
  useProbeProvider,
  useProbeQuotas,
  useUpdateProvider,
  SECRET_MASK_PREFIX,
  useCanChangeWorkspaceConfig,
  ADMIN_ONLY_HINT,
  type ProbeProviderResult,
  type ProviderConfig,
  type ProviderWireApi,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  Input,
  Label,
  ProviderLogo,
  SetupState,
  Sheet,
  SheetContent,
  SheetTitle,
  cn,
  copyText,
  toast,
  ModelName,
  type SetupStateKind,
} from "@ton618/ui";
import { QuotaWindows } from "../quota-windows";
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
import { Disclosure, OtherWayRow } from "./disclosure";
import { useProviderActions } from "./use-provider-actions";
import { ClaudeWebSignIn, CodexWebSignIn, PRIMARY_BUTTON } from "./web-sign-in";

/** Subscriptions with a web sign-in (stored server-side, user-level). */
function hasWebSignIn(presetId: string): boolean {
  return presetId === "codex" || presetId === "claude";
}

export type ConnectionStatusTone =
  | "connected"
  | "found"
  | "disconnected"
  | "muted"
  | "busy"
  | "error";

const TONE_TO_STATE: Record<ConnectionStatusTone, SetupStateKind> = {
  connected: "connected",
  found: "found",
  disconnected: "off",
  muted: "signed_out",
  busy: "detecting",
  error: "error",
};

/**
 * A connection's state, in the shared setup-state language (TON-146 R2): dot + short label,
 * no tinted pill. Kept as a wrapper so every caller moved at once.
 */
export function ConnectionStatusPill({
  tone,
  label,
  className,
}: {
  tone: ConnectionStatusTone;
  label: string;
  /** Kept for callers; sizing comes from SetupState. */
  className?: string;
}): React.JSX.Element {
  void className;
  return <SetupState state={TONE_TO_STATE[tone]} label={label} size="micro" className="shrink-0" />;
}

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

type SheetStep = "picker" | "subscription" | "magpie" | "configure";

interface ProbeState {
  fingerprint: string;
  result: ProbeProviderResult;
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
  const platform = usePlatform();
  const isDesktop = platform.isDesktop;
  const createProvider = useCreateProvider();
  const updateProvider = useUpdateProvider();
  // TON-126: a workspace connection is in every member's model routes; members keep personal ones.
  const { canChange: canShare } = useCanChangeWorkspaceConfig();
  const probeProvider = useProbeProvider();
  const discoverProviders = useDiscoverProviders();
  const probeQuotas = useProbeQuotas();
  const modelsQuery = useModels({ enabled: open });
  const {
    refreshProvider,
    disconnectProvider,
    reconnectProvider,
    refreshingId,
    disconnectingId,
    reconnectingId,
  } = useProviderActions();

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
  // "More options" of the API-key form (scope, name, URL, format, headers, models).
  const [moreOpen, setMoreOpen] = React.useState(false);

  // Verification states
  const [probeState, setProbeState] = React.useState<ProbeState | null>(null);
  const [subChecked, setSubChecked] = React.useState(false);
  const [copiedCmd, setCopiedCmd] = React.useState(false);
  // A Codex device code is on screen: the sheet shows only the code and its actions.
  const [signInPending, setSignInPending] = React.useState(false);

  const nextHeaderIdRef = React.useRef(0);

  const applyPreset = React.useCallback(
    (preset: ProviderPreset, forceConfigure = false) => {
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
      setMoreOpen(false);
      if (forceConfigure) {
        setStep("configure");
      } else if (preset.id === "magpie") {
        setStep("magpie");
      } else if (preset.mode === "subscription") {
        setStep("subscription");
      } else {
        setStep("configure");
      }
    },
    [],
  );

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
    setSignInPending(false);
    setMoreOpen(false);

    if (editingProvider) {
      const matched = findPresetForProvider(editingProvider) ?? null;
      const initialModels = mergeModels(editingProvider.models ?? [], []);
      setSelectedPreset(matched);
      setStep("configure");
      // Editing shows every field: the details are what the user came to change.
      setMoreOpen(true);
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
      return;
    }

    if (initialPresetId) {
      const matched =
        PROVIDER_PRESETS.find(
          (p) =>
            p.id === initialPresetId ||
            p.subscriptionKey === initialPresetId ||
            p.kind === initialPresetId,
        ) ?? null;
      if (matched) {
        applyPreset(matched);
        return;
      }
    }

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
  }, [open, editingProvider, initialPresetId, applyPreset]);

  const switchSubscriptionToApiKey = React.useCallback(() => {
    if (!selectedPreset) return;
    const apiPreset =
      (selectedPreset.id === "opencode"
        ? PROVIDER_PRESETS.find((p) => p.id === "opencode-go")
        : undefined) ??
      PROVIDER_PRESETS.find(
        (p) => p.mode === "endpoint" && p.kind === selectedPreset.kind,
      ) ??
      PROVIDER_PRESETS.find((p) => p.id === "custom") ??
      selectedPreset;
    applyPreset(apiPreset, true);
  }, [selectedPreset, applyPreset]);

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
  const isChecking = probeProvider.isPending;
  // The primary button checks unverified details itself, then saves.
  const canStart = Boolean(baseUrl.trim()) && !isSubmitting && !isChecking;
  // Key-only presets keep the URL under "More options"; custom endpoints and Magpie show it.
  const showUrlUpFront =
    selectedPreset?.id === "custom" || selectedPreset?.id === "magpie" || !selectedPreset;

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

  /** A saved value is write-only: replacing it starts from an empty input. */
  const handleReplaceHeader = (id: string) => {
    setHeaders((prev) =>
      prev.map((row) =>
        row.id === id ? { ...row, value: "", saved: false } : row,
      ),
    );
  };

  const handleRemoveHeader = (id: string) => {
    setHeaders((prev) => prev.filter((row) => row.id !== id));
  };

  /** Runs the connection check; resolves to the models to save when it passes, else null. */
  const handleCheckConnection = async (): Promise<string[] | null> => {
    const trimmedUrl = baseUrl.trim();
    if (!trimmedUrl) {
      toast.error("Enter a Base URL first");
      setMoreOpen(true);
      return null;
    }

    const fp = currentFingerprint;
    try {
      const result = await probeProvider.mutateAsync({
        // Saved header values and the saved key stay on the server; the check uses them
        // only for the URL they were saved for.
        providerId: editingProvider ? editingProvider.id : undefined,
        kind,
        baseUrl: trimmedUrl,
        wireApi,
        apiKey: apiKey.trim() || undefined,
        clearApiKey: (editingProvider && clearApiKey) || undefined,
        headers: headersListToRecord(headers),
      });

      setProbeState({ fingerprint: fp, result });

      if (!result.ok) return null;
      if (result.models.length === 0) return selectedModels;
      const previousSet = new Set(availableModels);
      const newlyDiscovered = result.models.filter((m) => !previousSet.has(m));
      const nextSelected =
        selectedModels.length === 0
          ? mergeModels([], result.models)
          : mergeModels(selectedModels, newlyDiscovered);
      setAvailableModels((prev) => mergeModels(prev, result.models));
      setSelectedModels(nextSelected);
      return nextSelected;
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
      return null;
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

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!canStart) return;
    // One primary action: check the connection first when it hasn't passed for these details.
    let models = selectedModels;
    if (!isVerified) {
      const checked = await handleCheckConnection();
      if (!checked) return;
      models = checked;
    }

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
            models,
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
        models,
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

  const handleDisconnectSubscription = async (key: string, label: string) => {
    try {
      await disconnectProvider(key);
      setSubChecked(false);
      toast.success(`Disconnected ${label}`);
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : `Failed to disconnect ${label}`,
      );
    }
  };

  const handleReconnectSubscription = async (key: string, label: string) => {
    try {
      await reconnectProvider(key);
      await probeQuotas.mutateAsync(undefined).catch(() => {});
      setSubChecked(true);
      toast.success(`Reconnected ${label}`);
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : `Failed to reconnect ${label}`,
      );
    }
  };

  const handleRefreshMagpie = async () => {
    try {
      const res = await refreshProvider("magpie");
      if (res.ok) {
        toast.success(
          `Refreshed Magpie · ${res.modelCount} ${res.modelCount === 1 ? "model" : "models"}`,
        );
      } else {
        toast.error(res.error || "Unable to reach local Magpie gateway");
      }
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to refresh Magpie models",
      );
    }
  };

  const handleDisconnectMagpie = async () => {
    try {
      await disconnectProvider("magpie");
      toast.success("Disconnected Magpie");
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to disconnect Magpie",
      );
    }
  };

  const handleReconnectMagpie = async () => {
    try {
      const res = await reconnectProvider("magpie");
      const count = res.modelCount ?? 0;
      toast.success(
        count > 0
          ? `Reconnected Magpie · ${count} ${count === 1 ? "model" : "models"}`
          : "Reconnected Magpie",
      );
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : "Failed to reconnect Magpie",
      );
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

  const activeSubKey = selectedPreset?.subscriptionKey ?? "";
  const activeSubView = activeSubKey
    ? subscriptionByKey.get(activeSubKey)
    : undefined;
  const activeSubDisconnected = Boolean(
    activeSubView?.disconnected ||
      (activeSubKey && disconnectedProviders?.has(activeSubKey)),
  );
  const activeSubFound = !activeSubDisconnected && Boolean(activeSubView?.found);
  const activeSubConnected =
    !activeSubDisconnected &&
    !activeSubFound &&
    (activeSubView?.authState === "subscription" ||
      activeSubView?.authState === "api_key");

  const magpieDisconnected = Boolean(disconnectedProviders?.has("magpie"));
  const magpieModels = React.useMemo(
    () =>
      (modelsQuery.data ?? []).filter(
        (m) => m.routeKind === "magpie" || m.routeId === "magpie",
      ),
    [modelsQuery.data],
  );
  const magpieConnected =
    !magpieDisconnected && (magpieReachable || magpieModels.length > 0);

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

  const primaryConfigureLabel =
    !selectedPreset || selectedPreset.id === "custom" || selectedPreset.apiKeyOptional
      ? "Connect"
      : "Add API key";

  const checkButtonLabel =
    selectedPreset?.group === "api_keys" && selectedPreset.id !== "custom"
      ? "Check key"
      : "Check connection";

  const subChecking = discoverProviders.isPending || probeQuotas.isPending;
  const subDisconnecting = Boolean(
    activeSubKey && disconnectingId === activeSubKey,
  );
  const subReconnecting = Boolean(
    activeSubKey && reconnectingId === activeSubKey,
  );
  const magpieRefreshing = refreshingId === "magpie";
  const magpieDisconnecting = disconnectingId === "magpie";
  const magpieReconnecting = reconnectingId === "magpie";

  /** Paired-device CLI check: "Check connection", or "Refresh status" once a session is found. */
  const renderCliCheckButton = (primary: boolean) => (
    <button
      type="button"
      disabled={subChecking}
      onClick={() => void handleSubscriptionCheck()}
      className={cn(
        "inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-lg font-medium transition-colors disabled:pointer-events-none disabled:opacity-50",
        primary
          ? "h-9 w-fit px-4 text-[13px] bg-foreground text-background hover:bg-foreground/90"
          : "h-7 px-3 text-[12.5px] bg-secondary/75 text-foreground hover:bg-secondary",
      )}
    >
      {subChecking && <DotGridLoader size={11} />}
      <span>
        {subChecking ? "Checking…" : activeSubConnected ? "Refresh status" : "Check connection"}
      </span>
    </button>
  );

  const renderCliCheckResult = () =>
    subChecked && !activeSubDisconnected ? (
      <p
        className={cn(
          "text-[12.5px]",
          activeSubConnected
            ? "text-emerald-700 dark:text-emerald-400"
            : "text-muted-foreground-2",
        )}
      >
        {activeSubConnected ? "CLI session found." : "No CLI session found."}
      </p>
    ) : null;

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        showCloseButton={false}
        // Opening on a deep link must not paint a focus ring on the back arrow.
        initialFocus={step === "picker"}
        className="flex h-full w-full flex-col gap-0 bg-card p-0 sm:max-w-[520px]"
      >
        {/* ── Step 1: Provider Picker ────────────────────────────────────── */}
        {step === "picker" && (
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
                onClick={() => onOpenChange(false)}
                className="rounded-lg text-muted-foreground-2 hover:text-foreground"
              >
                <X className="size-4" />
              </Button>
            </div>

            <div className="shrink-0 px-6 pt-4 pb-2">
              <div className="flex h-10 items-center gap-2.5 rounded-xl bg-secondary/55 px-3.5 transition-all focus-within:bg-secondary/75 focus-within:ring-2 focus-within:ring-ring/15">
                <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
                <input
                  type="text"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder="Search providers…"
                  autoFocus
                  className="h-full min-w-0 flex-1 bg-transparent text-[13px] text-foreground outline-none placeholder:text-muted-foreground-2"
                />
                {search && (
                  <button
                    type="button"
                    aria-label="Clear search"
                    onClick={() => setSearch("")}
                    className="flex size-5 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:text-foreground"
                  >
                    <X className="size-3" />
                  </button>
                )}
              </div>
            </div>

            <div className="min-h-0 flex-1 overflow-y-auto px-6 py-4">
              {filteredGroups.length === 0 ? (
                <div className="flex flex-col items-center gap-3 py-12 text-center">
                  <p className="text-[13px] text-muted-foreground-2">
                    No providers match “{search.trim()}”.
                  </p>
                  <button
                    type="button"
                    onClick={() => {
                      const customPreset = PROVIDER_PRESETS.find(
                        (p) => p.id === "custom",
                      );
                      if (customPreset) applyPreset(customPreset);
                    }}
                    className="inline-flex h-8 cursor-pointer items-center rounded-lg bg-secondary/75 px-3.5 text-[12.5px] font-medium text-foreground transition-colors hover:bg-secondary"
                  >
                    Configure custom endpoint
                  </button>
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
                                disconnectedProviders?.has(
                                  preset.subscriptionKey,
                                )),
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
                              pill = {
                                label: "Off",
                                tone: "disconnected",
                              };
                            } else if (sub?.authState === "signed_out") {
                              pill = { label: "Signed out", tone: "muted" };
                            }
                          } else if (preset.id === "magpie") {
                            if (magpieDisconnected) {
                              pill = {
                                label: "Off",
                                tone: "disconnected",
                              };
                            } else if (magpieConnected) {
                              pill = { label: "Connected", tone: "connected" };
                            }
                          }

                          return (
                            <button
                              key={preset.id}
                              type="button"
                              onClick={() => applyPreset(preset)}
                              className="group flex cursor-pointer items-center gap-3 rounded-xl bg-secondary/40 px-3.5 py-3 text-left transition-colors hover:bg-secondary/75 focus-visible:ring-2 focus-visible:ring-ring/25 focus-visible:outline-none"
                            >
                              <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-card text-muted-foreground-1 shadow-plate transition-colors group-hover:text-foreground">
                                <ProviderLogo
                                  provider={preset.logo}
                                  size={16}
                                  mono
                                />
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
                            </button>
                          );
                        })}
                      </div>
                      {!canShare && (
                        <span className="text-[11.5px] text-muted-foreground-3">{ADMIN_ONLY_HINT}</span>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>
          </>
        )}

        {/* ── Step 2: Subscription (Claude / Codex / OpenCode) ───────────── */}
        {step === "subscription" && selectedPreset && (
          <>
            <div className="flex shrink-0 items-center justify-between gap-3 border-b border-border-1 px-6 py-4">
              <div className="flex min-w-0 items-center gap-2.5">
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label="Back to providers"
                  onClick={() => setStep("picker")}
                  className="rounded-lg text-muted-foreground-2 hover:text-foreground"
                >
                  <ArrowLeft className="size-4" />
                </Button>
                <span className="flex size-8 shrink-0 items-center justify-center rounded-xl bg-secondary/65 text-foreground">
                  <ProviderLogo provider={selectedPreset.logo} size={16} mono />
                </span>
                <SheetTitle className="truncate text-[15px] font-semibold tracking-[-0.015em] text-foreground">
                  {selectedPreset.name}
                </SheetTitle>
              </div>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label="Close"
                onClick={() => onOpenChange(false)}
                className="rounded-lg text-muted-foreground-2 hover:text-foreground"
              >
                <X className="size-4" />
              </Button>
            </div>

            <div className="flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto px-6 py-6">
              <div className="flex flex-col gap-3">
                {/* A CLI session found on a paired device: compact row, like a web connection. */}
                {!signInPending && (activeSubConnected || activeSubDisconnected || activeSubFound) && (
                  <div className="flex flex-col gap-2">
                    <div className="flex items-center gap-3 py-2.5">
                      <span className="flex size-8 shrink-0 items-center justify-center rounded-xl bg-secondary/65 text-foreground">
                        <ProviderLogo provider={selectedPreset.logo} size={16} mono />
                      </span>
                      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                        <span className="flex min-w-0 items-center gap-2">
                          <span className="truncate text-[13.5px] font-medium text-foreground">
                            {selectedPreset.name} CLI
                          </span>
                          <ConnectionStatusPill
                            tone={
                              activeSubConnected
                                ? "connected"
                                : activeSubFound
                                  ? "found"
                                  : "disconnected"
                            }
                            label={
                              activeSubConnected
                                ? "Connected"
                                : activeSubFound
                                  ? "Found"
                                  : "Off"
                            }
                          />
                        </span>
                        <span className="truncate text-[12.5px] text-muted-foreground-2">
                          {(activeSubConnected || activeSubFound) && activeSubView
                            ? activeSubFound
                              ? `Signed in on a device${activeSubView.accountLabel ? ` as ${activeSubView.accountLabel}` : ""}. Connect to use it for your threads.`
                              : describeSubscription(activeSubView)
                            : "Not used until you connect it"}
                        </span>
                      </div>
                      {activeSubDisconnected || activeSubFound ? (
                        <button
                          type="button"
                          disabled={subReconnecting}
                          onClick={() =>
                            void handleReconnectSubscription(activeSubKey, selectedPreset.name)
                          }
                          className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/75 px-2.5 text-[12.5px] font-medium text-foreground transition-colors hover:bg-secondary disabled:pointer-events-none disabled:opacity-50"
                        >
                          {subReconnecting ? <DotGridLoader size={11} /> : null}
                          <span>Connect</span>
                        </button>
                      ) : (
                        <button
                          type="button"
                          disabled={subDisconnecting}
                          onClick={() =>
                            void handleDisconnectSubscription(activeSubKey, selectedPreset.name)
                          }
                          className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 text-[12.5px] font-medium text-muted-foreground-2 transition-colors hover:bg-destructive-soft/50 hover:text-destructive disabled:pointer-events-none disabled:opacity-50"
                        >
                          {subDisconnecting ? (
                            <DotGridLoader size={11} />
                          ) : (
                            <Unplug className="size-3.5" />
                          )}
                          <span>Disconnect</span>
                        </button>
                      )}
                    </div>
                    {activeSubConnected && activeSubView && activeSubView.windows.length > 0 && (
                      <div className="rounded-xl bg-secondary/45 px-4 py-3">
                        <QuotaWindows windows={activeSubView.windows} className="justify-start" />
                      </div>
                    )}
                  </div>
                )}

                {selectedPreset.id === "codex" ? (
                  <CodexWebSignIn
                    hasOtherConnection={activeSubConnected}
                    onPendingChange={setSignInPending}
                  />
                ) : selectedPreset.id === "claude" ? (
                  <ClaudeWebSignIn hasOtherConnection={activeSubConnected} />
                ) : (
                  /* CLI-only subscriptions (OpenCode): on desktop the local CLI check is the
                     primary; on the web an API key works everywhere, the paired-device check
                     moves under "Other ways". */
                  <>
                    {!activeSubConnected && !activeSubDisconnected && (
                      <p className="text-[13px] text-muted-foreground-2">
                        {isDesktop
                          ? `Sign in with the ${selectedPreset.name} CLI on this computer or a devbox.`
                          : `${selectedPreset.name} signs in through its CLI on a paired device. Without one, use an API key.`}
                      </p>
                    )}
                    {!activeSubDisconnected &&
                      (isDesktop || activeSubConnected ? (
                        renderCliCheckButton(!activeSubConnected)
                      ) : (
                        <button
                          type="button"
                          onClick={switchSubscriptionToApiKey}
                          className={cn(PRIMARY_BUTTON, "w-fit")}
                        >
                          Use API key
                        </button>
                      ))}
                    {(isDesktop || activeSubConnected) && renderCliCheckResult()}
                  </>
                )}
              </div>

              {!signInPending && (
                <Disclosure label="Other ways to connect">
                  <div className="flex flex-col divide-y divide-border-1">
                    {(hasWebSignIn(selectedPreset.id) || (!isDesktop && !activeSubConnected)) && (
                      <OtherWayRow
                        title="CLI on a paired device"
                        detail={
                          isDesktop
                            ? "Use a CLI login on this machine or a devbox."
                            : "Needs TON 618 Desktop or a paired devbox."
                        }
                        action={activeSubDisconnected ? undefined : renderCliCheckButton(false)}
                      >
                        {renderCliCheckResult()}
                      </OtherWayRow>
                    )}
                    {selectedPreset.cliLoginCommand && (
                      <OtherWayRow title="Sign in from a terminal">
                        <div className="flex items-center justify-between gap-2 rounded-xl bg-secondary/55 py-1.5 pr-1.5 pl-3.5">
                          <div className="flex min-w-0 items-center gap-2 font-mono text-[12.5px]">
                            <span aria-hidden="true" className="select-none text-muted-foreground-3">
                              $
                            </span>
                            <code className="truncate text-foreground">
                              {selectedPreset.cliLoginCommand}
                            </code>
                          </div>
                          <button
                            type="button"
                            aria-label="Copy login command"
                            onClick={() => void handleCopyCli(selectedPreset.cliLoginCommand!)}
                            className="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-lg text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                          >
                            {copiedCmd ? (
                              <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                            ) : (
                              <Copy className="size-3.5" />
                            )}
                          </button>
                        </div>
                      </OtherWayRow>
                    )}
                    <OtherWayRow
                      title="API key"
                      detail="Connect a direct endpoint instead."
                      action={
                        <button
                          type="button"
                          onClick={switchSubscriptionToApiKey}
                          className="inline-flex h-7 shrink-0 cursor-pointer items-center rounded-lg bg-secondary/75 px-3 text-[12.5px] font-medium text-foreground transition-colors hover:bg-secondary"
                        >
                          Use API key
                        </button>
                      }
                    />
                  </div>
                </Disclosure>
              )}
            </div>
          </>
        )}

        {/* ── Step 3: Magpie Gateway ─────────────────────────────────────── */}
        {step === "magpie" && selectedPreset && (
          <>
            <div className="flex shrink-0 items-center justify-between gap-3 border-b border-border-1 px-6 py-4">
              <div className="flex min-w-0 items-center gap-2.5">
                {!initialPresetId && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Back to providers"
                    onClick={() => setStep("picker")}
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
                onClick={() => onOpenChange(false)}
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
                    <button
                      type="button"
                      disabled={magpieReconnecting}
                      onClick={() => void handleReconnectMagpie()}
                      className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-foreground px-3.5 text-[13px] font-medium text-background transition-colors hover:bg-foreground/90 disabled:pointer-events-none disabled:opacity-50"
                    >
                      {magpieReconnecting ? (
                        <DotGridLoader size={11} />
                      ) : (
                        <RefreshCw className="size-3.5" />
                      )}
                      <span>
                        {magpieReconnecting ? "Reconnecting…" : "Reconnect"}
                      </span>
                    </button>
                  ) : (
                    <>
                      <button
                        type="button"
                        disabled={magpieRefreshing}
                        onClick={() => void handleRefreshMagpie()}
                        className={cn(
                          "inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg px-3.5 text-[13px] font-medium transition-colors disabled:pointer-events-none disabled:opacity-50",
                          magpieConnected
                            ? "bg-secondary/75 text-foreground hover:bg-secondary"
                            : "bg-foreground text-background hover:bg-foreground/90",
                        )}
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
                      </button>
                      <button
                        type="button"
                        disabled={magpieDisconnecting}
                        onClick={() => void handleDisconnectMagpie()}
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
                      </button>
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
                        Open TON 618 Desktop to relay local Magpie on 127.0.0.1
                        to this browser session, or configure a custom URL below.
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
                <button
                  type="button"
                  onClick={() => applyPreset(selectedPreset, true)}
                  className="inline-flex h-8 shrink-0 cursor-pointer items-center rounded-lg bg-secondary/75 px-3.5 text-[12.5px] font-medium text-foreground transition-colors hover:bg-secondary"
                >
                  Configure URL
                </button>
              </div>
            </div>

            <div className="flex shrink-0 items-center justify-end gap-2 border-t border-border-1 bg-card px-6 py-3.5">
              <button
                type="button"
                onClick={() => onOpenChange(false)}
                className="inline-flex h-8 cursor-pointer items-center rounded-lg bg-secondary/75 px-4 text-[13px] font-medium text-foreground transition-colors hover:bg-secondary"
              >
                Done
              </button>
            </div>
          </>
        )}

        {/* ── Step 4: Configure BYOK / Custom Endpoint ───────────────────── */}
        {step === "configure" && (
          <form
            onSubmit={(e) => void handleSubmit(e)}
            className="flex min-h-0 flex-1 flex-col"
          >
            {/* Sticky Header */}
            <div className="flex shrink-0 items-center justify-between gap-3 border-b border-border-1 px-6 py-4">
              <div className="flex min-w-0 items-center gap-2.5">
                {!isEdit && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Back to providers"
                    onClick={() =>
                      setStep(
                        selectedPreset?.id === "magpie" ? "magpie" : "picker",
                      )
                    }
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
                onClick={() => onOpenChange(false)}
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
                      onChange={(e) => setBaseUrl(e.target.value)}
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
                      <button
                        type="button"
                        onClick={() => {
                          const next = !clearApiKey;
                          setClearApiKey(next);
                          if (next) setApiKey("");
                        }}
                        className="cursor-pointer text-[11.5px] text-muted-foreground-2 transition-colors hover:text-foreground"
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
                      className="h-9 rounded-lg pr-9 font-mono text-[12.5px]"
                      autoComplete="off"
                      spellCheck={false}
                    />
                    <button
                      type="button"
                      aria-label={showKey ? "Hide API key" : "Show API key"}
                      onClick={() => setShowKey((prev) => !prev)}
                      disabled={clearApiKey}
                      className="absolute right-2 flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:text-foreground disabled:pointer-events-none disabled:opacity-40"
                    >
                      {showKey ? (
                        <EyeOff className="size-3.5" />
                      ) : (
                        <Eye className="size-3.5" />
                      )}
                    </button>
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
                      <span className="text-muted-foreground-3">· type a new key to replace it</span>
                    </span>
                  )}
                </div>

                {isCheckValidForCurrent && probeState && (
                  <div className="flex items-center gap-2 rounded-xl bg-emerald-500/10 px-3.5 py-2.5 text-[12.5px] text-emerald-700 dark:text-emerald-400">
                    <Check className="size-3.5 shrink-0" />
                    <span className="min-w-0 flex-1 tabular-nums">
                      Connected · {probeState.result.latencyMs}ms ·{" "}
                      {probeState.result.models.length}{" "}
                      {probeState.result.models.length === 1 ? "model" : "models"}
                    </span>
                  </div>
                )}

                {isCheckFailedForCurrent && probeState && (
                  <div
                    role="alert"
                    className="flex items-start gap-2 rounded-xl bg-destructive-soft/65 px-3.5 py-2.5 text-[12.5px] text-destructive"
                  >
                    <span className="min-w-0 flex-1 leading-relaxed">
                      {probeState.result.error || "Unable to connect to endpoint"}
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
                onOpenChange={setMoreOpen}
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
                              (opt.value === "personal" && editingProvider?.scope === "workspace"));
                          return (
                            <button
                              key={opt.value}
                              type="button"
                              role="radio"
                              aria-checked={active}
                              disabled={locked}
                              title={locked ? ADMIN_ONLY_HINT : undefined}
                              onClick={() => setScope(opt.value)}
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
                            </button>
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
                        onChange={(e) => setName(e.target.value)}
                        placeholder={
                          selectedPreset?.defaultName || "My custom endpoint"
                        }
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
                          onChange={(e) => setBaseUrl(e.target.value)}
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
                            <button
                              key={opt.value}
                              type="button"
                              role="radio"
                              aria-checked={active}
                              onClick={() => setWireApi(opt.value)}
                              className={cn(
                                "cursor-pointer whitespace-nowrap rounded-lg px-2 py-1.5 text-center text-[12px] transition-all outline-none focus-visible:ring-2 focus-visible:ring-ring/25",
                                active
                                  ? "bg-card font-medium text-foreground shadow-plate"
                                  : "text-muted-foreground-2 hover:text-foreground",
                              )}
                            >
                              {opt.label}
                            </button>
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
                        <button
                          type="button"
                          onClick={handleAddHeader}
                          className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-2 text-[11.5px] font-medium text-muted-foreground-1 transition-colors hover:bg-secondary/75 hover:text-foreground"
                        >
                          <Plus className="size-3" />
                          <span>Add header</span>
                        </button>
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
                                className="h-8 rounded-lg font-mono text-[12px]"
                                autoComplete="off"
                                spellCheck={false}
                                readOnly={row.saved}
                              />
                              {row.saved ? (
                                <SavedSecretValue
                                  masked={row.value}
                                  label={row.key}
                                  onReplace={() => handleReplaceHeader(row.id)}
                                />
                              ) : (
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
                                onClick={() => handleRemoveHeader(row.id)}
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
                      <button
                        type="button"
                        disabled={probeProvider.isPending || !baseUrl.trim()}
                        onClick={() => void handleCheckConnection()}
                        className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/75 px-3.5 text-[13px] font-medium text-foreground transition-colors hover:bg-secondary disabled:pointer-events-none disabled:opacity-50"
                      >
                        {probeProvider.isPending && <DotGridLoader size={11} />}
                        <span>{probeProvider.isPending ? "Checking…" : checkButtonLabel}</span>
                      </button>
                      <span className="text-[12.5px] text-muted-foreground-2">
                        Also lists the models.
                      </span>
                    </div>

                  {/* Models Section (flat borderless inset panel, hairline separated) */}
                  <div className="flex flex-col gap-2.5 border-t border-border-1 pt-4">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-[13px] font-medium text-foreground tabular-nums">
                        Serves {selectedModels.length}{" "}
                        {selectedModels.length === 1 ? "model" : "models"}
                      </span>
                      {availableModels.length > 0 && (
                        <div className="flex items-center gap-3 text-[12px]">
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

                    <div className="flex flex-col overflow-hidden rounded-xl bg-secondary/40">
                      {availableModels.length > 6 && (
                        <div className="border-b border-border-1/70 px-3 py-2">
                          <div className="flex h-7 items-center gap-1.5 rounded-lg bg-card/75 px-2.5">
                            <Search className="size-3 shrink-0 text-muted-foreground-2" />
                            <input
                              type="text"
                              value={modelFilter}
                              onChange={(e) => setModelFilter(e.target.value)}
                              placeholder={`Filter ${availableModels.length} models`}
                              className="h-full min-w-0 flex-1 bg-transparent text-[12px] text-foreground outline-none placeholder:text-muted-foreground-3"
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
                        <div className="px-4 py-5 text-center text-[12.5px] text-muted-foreground-2">
                          {checkButtonLabel} to list models, or add one below.
                        </div>
                      ) : visibleModels.length === 0 ? (
                        <div className="px-4 py-5 text-center text-[12.5px] text-muted-foreground-2">
                          No models match “{modelFilter.trim()}”.
                        </div>
                      ) : (
                        <div className="max-h-52 divide-y divide-border-1/50 overflow-y-auto">
                          {visibleModels.map((modelId) => {
                            const checked = selectedModels.includes(modelId);
                            return (
                              <button
                                key={modelId}
                                type="button"
                                role="checkbox"
                                aria-checked={checked}
                                onClick={() => handleToggleModel(modelId)}
                                className="flex w-full cursor-pointer items-center gap-2.5 px-3.5 py-2 text-left transition-colors hover:bg-secondary/50"
                              >
                                <span
                                  className={cn(
                                    "flex size-4 shrink-0 items-center justify-center rounded-[5px] transition-colors",
                                    checked
                                      ? "bg-foreground text-background"
                                      : "bg-card ring-1 ring-border-2",
                                  )}
                                >
                                  {checked && <Check className="size-2.5" />}
                                </span>
                                <ModelName
                                  name={modelId}
                                  size={12}
                                  className={cn(
                                    "flex-1 font-mono text-[12.5px]",
                                    checked
                                      ? "text-foreground"
                                      : "text-muted-foreground-2",
                                  )}
                                />
                              </button>
                            );
                          })}
                        </div>
                      )}

                      {/* Inline + Add model row */}
                      <div className="flex items-center gap-2 border-t border-border-1/70 p-2.5">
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
                          className="h-8 min-w-0 flex-1 rounded-lg bg-card font-mono text-[12px]"
                          autoComplete="off"
                          spellCheck={false}
                        />
                        <button
                          type="button"
                          disabled={!newModelInput.trim()}
                          onClick={handleAddCustomModel}
                          className="inline-flex h-8 shrink-0 cursor-pointer items-center gap-1 rounded-lg bg-secondary/85 px-3 text-[12px] font-medium text-foreground transition-colors hover:bg-secondary disabled:pointer-events-none disabled:opacity-45"
                        >
                          <Plus className="size-3" />
                          <span>Add</span>
                        </button>
                      </div>
                    </div>
                  </div>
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
                <button
                  type="button"
                  onClick={() => onOpenChange(false)}
                  className="inline-flex h-8 cursor-pointer items-center rounded-lg px-3 text-[13px] font-medium text-muted-foreground-1 transition-colors hover:bg-secondary/75 hover:text-foreground"
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  disabled={!canStart}
                  className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-foreground px-4 text-[13px] font-medium text-background transition-colors hover:bg-foreground/90 disabled:pointer-events-none disabled:opacity-40"
                >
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
                </button>
              </div>
            </div>
          </form>
        )}
      </SheetContent>
    </Sheet>
  );
}

/**
 * A saved write-only value (header, env var): the server only returns it masked. Shows a calm
 * Saved state with the last characters and a Replace action that starts a fresh input.
 */
function SavedSecretValue({
  masked,
  label,
  onReplace,
}: {
  masked: string;
  label: string;
  onReplace: () => void;
}): React.JSX.Element {
  return (
    <div className="flex h-8 min-w-0 items-center justify-between gap-1.5 rounded-lg bg-secondary/45 pl-2.5 pr-1">
      <span className="flex min-w-0 items-center gap-1 text-[12px] text-muted-foreground-1">
        <Lock className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
        <span className="min-w-0 truncate">Saved</span>
        {/* The last characters are the point of the mask: never truncated. */}
        <span className="shrink-0 font-mono text-[11.5px] tabular-nums text-muted-foreground-3">{masked}</span>
      </span>
      <button
        type="button"
        onClick={onReplace}
        aria-label={`Replace the saved value of ${label || "this header"}`}
        className="inline-flex h-6 shrink-0 cursor-pointer items-center rounded-md px-1.5 text-[11.5px] font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
      >
        Replace
      </button>
    </div>
  );
}
