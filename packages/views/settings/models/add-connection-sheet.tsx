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
  Terminal,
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
  Sheet,
  SheetContent,
  SheetTitle,
  cn,
  copyText,
  toast,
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
import { useProviderActions } from "./use-provider-actions";
import { ClaudeWebSignIn, CodexWebSignIn } from "./web-sign-in";

/** Subscriptions with a web sign-in (stored server-side, user-level). */
function hasWebSignIn(presetId: string): boolean {
  return presetId === "codex" || presetId === "claude";
}

export type ConnectionStatusTone =
  | "connected"
  | "disconnected"
  | "muted"
  | "busy"
  | "error";

/**
 * Restrained ElevenLabs-style soft tinted status pill (borderless).
 */
export function ConnectionStatusPill({
  tone,
  label,
  className,
}: {
  tone: ConnectionStatusTone;
  label: string;
  className?: string;
}): React.JSX.Element {
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center gap-1.5 rounded-full px-2.5 py-0.5 text-[11.5px] font-medium whitespace-nowrap",
        tone === "connected" &&
          "bg-emerald-500/10 text-emerald-700 dark:text-emerald-400",
        tone === "disconnected" && "bg-secondary text-muted-foreground-2",
        tone === "muted" && "bg-secondary/80 text-muted-foreground-2",
        tone === "busy" && "bg-secondary/80 text-muted-foreground-1",
        tone === "error" && "bg-destructive-soft/75 text-destructive",
        className,
      )}
    >
      {tone === "busy" ? (
        <DotGridLoader size={9} />
      ) : (
        <span
          aria-hidden="true"
          className={cn(
            "size-1.5 shrink-0 rounded-full",
            tone === "connected" && "bg-emerald-500",
            tone === "disconnected" && "bg-muted-foreground-3",
            tone === "muted" && "bg-muted-foreground-3",
            tone === "error" && "bg-destructive",
          )}
        />
      )}
      <span>{label}</span>
    </span>
  );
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

  // Verification states
  const [probeState, setProbeState] = React.useState<ProbeState | null>(null);
  const [subChecked, setSubChecked] = React.useState(false);
  const [copiedCmd, setCopiedCmd] = React.useState(false);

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
  const canSubmit = Boolean(baseUrl.trim()) && isVerified && !isSubmitting;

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
  const activeSubConnected =
    !activeSubDisconnected &&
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

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        showCloseButton={false}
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
                          const isSubConnected =
                            !isSubDisconnected &&
                            (sub?.authState === "subscription" ||
                              sub?.authState === "api_key");

                          let pill: {
                            label: string;
                            tone: ConnectionStatusTone;
                          } | null = null;
                          if (preset.mode === "subscription") {
                            if (isSubConnected) {
                              pill = { label: "Connected", tone: "connected" };
                            } else if (isSubDisconnected) {
                              pill = {
                                label: "Disconnected",
                                tone: "disconnected",
                              };
                            }
                          } else if (preset.id === "magpie") {
                            if (magpieDisconnected) {
                              pill = {
                                label: "Disconnected",
                                tone: "disconnected",
                              };
                            } else if (magpieConnected) {
                              pill = { label: "Active", tone: "connected" };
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
                  {activeSubConnected
                    ? selectedPreset.name
                    : `Connect ${selectedPreset.name}`}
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
              {/* Web sign-in first (no local CLI needed); the CLI and API key stay as alternatives. */}
              {hasWebSignIn(selectedPreset.id) && (
                <div className="flex flex-col gap-3 border-b border-border-1 pb-6 mb-6">
                  {selectedPreset.id === "codex" ? <CodexWebSignIn /> : <ClaudeWebSignIn />}
                </div>
              )}
              {hasWebSignIn(selectedPreset.id) && (
                <p className="-mt-2 pb-3 text-[11.5px] font-medium tracking-wide text-muted-foreground-3 uppercase">
                  Or use a CLI login on a paired device
                </p>
              )}
              {/* Local discovery status section (flat on canvas) */}
              <div className="flex flex-col gap-3.5 pb-6">
                <div className="flex items-start justify-between gap-3">
                  <div className="flex min-w-0 flex-col gap-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <h3 className="text-[14px] font-semibold text-foreground">
                        {selectedPreset.name} subscription
                      </h3>
                      <ConnectionStatusPill
                        tone={
                          activeSubConnected
                            ? "connected"
                            : activeSubDisconnected
                              ? "disconnected"
                              : "muted"
                        }
                        label={
                          activeSubConnected
                            ? "Connected"
                            : activeSubDisconnected
                              ? "Disconnected"
                              : "Not signed in"
                        }
                      />
                    </div>
                    <p className="text-[13px] leading-relaxed text-muted-foreground-2">
                      {activeSubDisconnected
                        ? `Disconnected from this workspace. Models and quotas from ${selectedPreset.name} stay hidden until you reconnect.`
                        : activeSubConnected && activeSubView
                          ? describeSubscription(activeSubView)
                          : "Discover local credentials signed in on your machine or devbox."}
                    </p>
                  </div>
                </div>

                {activeSubConnected &&
                  activeSubView &&
                  activeSubView.windows.length > 0 && (
                    <div className="rounded-xl bg-secondary/45 px-4 py-3">
                      <QuotaWindows
                        windows={activeSubView.windows}
                        className="justify-start"
                      />
                    </div>
                  )}

                <div className="flex flex-wrap items-center gap-2 pt-0.5">
                  {activeSubDisconnected ? (
                    <button
                      type="button"
                      disabled={subReconnecting}
                      onClick={() =>
                        void handleReconnectSubscription(
                          activeSubKey,
                          selectedPreset.name,
                        )
                      }
                      className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-foreground px-3.5 text-[13px] font-medium text-background transition-colors hover:bg-foreground/90 disabled:pointer-events-none disabled:opacity-50"
                    >
                      {subReconnecting ? (
                        <DotGridLoader size={11} />
                      ) : (
                        <RefreshCw className="size-3.5" />
                      )}
                      <span>{subReconnecting ? "Reconnecting…" : "Reconnect"}</span>
                    </button>
                  ) : activeSubConnected ? (
                    <>
                      <button
                        type="button"
                        disabled={subChecking}
                        onClick={() => void handleSubscriptionCheck()}
                        className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/75 px-3.5 text-[13px] font-medium text-foreground transition-colors hover:bg-secondary disabled:pointer-events-none disabled:opacity-50"
                      >
                        <RefreshCw
                          className={cn(
                            "size-3.5 text-muted-foreground-1",
                            subChecking && "animate-spin",
                          )}
                        />
                        <span>{subChecking ? "Checking…" : "Refresh status"}</span>
                      </button>
                      <button
                        type="button"
                        disabled={subDisconnecting}
                        onClick={() =>
                          void handleDisconnectSubscription(
                            activeSubKey,
                            selectedPreset.name,
                          )
                        }
                        className="ml-auto inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg px-3 text-[13px] font-medium text-muted-foreground-2 transition-colors hover:bg-destructive-soft/50 hover:text-destructive disabled:pointer-events-none disabled:opacity-50"
                      >
                        {subDisconnecting ? (
                          <DotGridLoader size={11} />
                        ) : (
                          <Unplug className="size-3.5" />
                        )}
                        <span>
                          {subDisconnecting ? "Disconnecting…" : "Disconnect"}
                        </span>
                      </button>
                    </>
                  ) : (
                    <button
                      type="button"
                      disabled={subChecking}
                      onClick={() => void handleSubscriptionCheck()}
                      className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-foreground px-3.5 text-[13px] font-medium text-background transition-colors hover:bg-foreground/90 disabled:pointer-events-none disabled:opacity-50"
                    >
                      {subChecking && <DotGridLoader size={11} />}
                      <span>
                        {subChecking ? "Checking…" : "Check connection"}
                      </span>
                    </button>
                  )}
                </div>

                {subChecked && !activeSubDisconnected && (
                  <p
                    className={cn(
                      "text-[12.5px]",
                      activeSubConnected
                        ? "text-emerald-700 dark:text-emerald-400"
                        : "text-muted-foreground-2",
                    )}
                  >
                    {activeSubConnected
                      ? "Confirmed active local session."
                      : "No active session detected yet. Sign in below, then check again."}
                  </p>
                )}

                {/* Only show Desktop relay note when not connected on web */}
                {!isDesktop && !activeSubConnected && !activeSubDisconnected && (
                  <div className="mt-1 flex items-start gap-2.5 rounded-xl bg-secondary/45 px-4 py-3 text-[12.5px]">
                    <Laptop className="mt-0.5 size-4 shrink-0 text-muted-foreground-2" />
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="font-medium text-foreground">
                        Local CLI discovery uses TON 618 Desktop
                      </span>
                      <span className="leading-relaxed text-muted-foreground-2">
                        Open the Desktop app to detect your local{" "}
                        {selectedPreset.name} CLI session, or connect with an API
                        key below.
                      </span>
                    </div>
                  </div>
                )}
              </div>

              {/* CLI sign-in section (clean hairline separation, zero outer card) */}
              {selectedPreset.cliLoginCommand && (
                <div className="flex flex-col gap-2.5 border-t border-border-1 py-6">
                  <div className="flex items-center gap-2 text-[13.5px] font-medium text-foreground">
                    <Terminal className="size-3.5 text-muted-foreground-2" />
                    <span>Sign in from terminal</span>
                  </div>
                  <p className="text-[13px] leading-relaxed text-muted-foreground-2">
                    Run this command on your machine or devbox. TON 618 picks up
                    your subscription automatically without storing raw tokens.
                  </p>
                  <div className="mt-1 flex items-center justify-between gap-2 rounded-xl bg-secondary/55 px-3.5 py-2.5">
                    <div className="flex min-w-0 items-center gap-2 font-mono text-[12.5px]">
                      <span
                        aria-hidden="true"
                        className="select-none text-muted-foreground-3"
                      >
                        $
                      </span>
                      <code className="truncate text-foreground">
                        {selectedPreset.cliLoginCommand}
                      </code>
                    </div>
                    <button
                      type="button"
                      aria-label="Copy login command"
                      onClick={() =>
                        void handleCopyCli(selectedPreset.cliLoginCommand!)
                      }
                      className="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-lg text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                    >
                      {copiedCmd ? (
                        <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                      ) : (
                        <Copy className="size-3.5" />
                      )}
                    </button>
                  </div>
                </div>
              )}

              {/* API key fallback row (directly on canvas, zero nested box) */}
              <div className="flex items-center justify-between gap-4 border-t border-border-1 pt-6">
                <div className="flex min-w-0 flex-col gap-0.5">
                  <span className="text-[13.5px] font-medium text-foreground">
                    Prefer an API key?
                  </span>
                  <span className="text-[12.5px] text-muted-foreground-2">
                    Configure a direct endpoint and API key instead.
                  </span>
                </div>
                <button
                  type="button"
                  onClick={switchSubscriptionToApiKey}
                  className="inline-flex h-8 shrink-0 cursor-pointer items-center rounded-lg bg-secondary/75 px-3.5 text-[12.5px] font-medium text-foreground transition-colors hover:bg-secondary"
                >
                  Use API key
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
                          ? "Disconnected"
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
                        <span className="truncate text-[13px] text-foreground">
                          {model.name}
                        </span>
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
            onSubmit={handleSubmit}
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

            {/* Scrollable Body */}
            <div className="flex min-h-0 flex-1 flex-col overflow-y-auto px-6 py-6">
              {/* Endpoint Section */}
              <div className="flex flex-col gap-4 pb-6">
                <div className="text-[12px] font-medium text-muted-foreground-2">
                  Endpoint &amp; credentials
                </div>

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
                      return (
                        <button
                          key={opt.value}
                          type="button"
                          role="radio"
                          aria-checked={active}
                          onClick={() => setScope(opt.value)}
                          className={cn(
                            "flex cursor-pointer items-start gap-2.5 rounded-xl px-3.5 py-2.5 text-left transition-all outline-none focus-visible:ring-2 focus-visible:ring-ring/25",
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

                {/* Base URL */}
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
                  {isEdit && editingProvider?.hasApiKey && !clearApiKey && (
                    <span className="text-[11.5px] text-muted-foreground-3">
                      Stored key {editingProvider.apiKeyHint || "configured"} ·
                      reused during verification unless replaced.
                    </span>
                  )}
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
                            className="h-8 rounded-lg font-mono text-[12px]"
                            autoComplete="off"
                            spellCheck={false}
                          />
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

                {/* Verification Row */}
                <div className="flex flex-col gap-2.5 pt-1">
                  <div className="flex flex-wrap items-center gap-2.5">
                    <button
                      type="button"
                      disabled={probeProvider.isPending || !baseUrl.trim()}
                      onClick={() => void handleCheckConnection()}
                      className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-secondary/75 px-3.5 text-[13px] font-medium text-foreground transition-colors hover:bg-secondary disabled:pointer-events-none disabled:opacity-50"
                    >
                      {probeProvider.isPending && <DotGridLoader size={11} />}
                      <span>
                        {probeProvider.isPending
                          ? "Checking…"
                          : checkButtonLabel}
                      </span>
                    </button>
                    <span className="text-[12.5px] text-muted-foreground-2">
                      Verifies reachability and fetches available models
                    </span>
                  </div>

                  {isCheckValidForCurrent && probeState && (
                    <div className="flex items-center gap-2 rounded-xl bg-emerald-500/10 px-3.5 py-2.5 text-[12.5px] text-emerald-700 dark:text-emerald-400">
                      <Check className="size-3.5 shrink-0" />
                      <span className="min-w-0 flex-1 tabular-nums">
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
                      className="flex items-start gap-2 rounded-xl bg-destructive-soft/65 px-3.5 py-2.5 text-[12.5px] text-destructive"
                    >
                      <span className="min-w-0 flex-1 leading-relaxed">
                        {probeState.result.error ||
                          "Unable to connect to endpoint"}
                      </span>
                    </div>
                  )}

                  {isCheckStale && (
                    <div className="rounded-xl bg-secondary/45 px-3.5 py-2 text-[12.5px] text-muted-foreground-2">
                      Connection details changed — run {checkButtonLabel} again
                      to verify.
                    </div>
                  )}
                </div>
              </div>

              {/* Models Section (flat borderless inset panel, hairline separated) */}
              <div className="flex flex-col gap-2.5 border-t border-border-1 pt-6">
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
                      Run {checkButtonLabel} to discover models, or add a model
                      ID manually below.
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
                            <span
                              className={cn(
                                "min-w-0 flex-1 truncate font-mono text-[12.5px]",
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

            {/* Sticky Footer with Mandatory Verification Gate */}
            <div className="flex shrink-0 items-center justify-between gap-3 border-t border-border-1 bg-card px-6 py-3.5">
              <div className="min-w-0 text-[12px] text-muted-foreground-2">
                {!isVerified ? (
                  <span>
                    {isEdit
                      ? `Run ${checkButtonLabel} to verify updated credentials`
                      : `Run ${checkButtonLabel} to verify before connecting`}
                  </span>
                ) : isCheckValidForCurrent ? (
                  <ConnectionStatusPill
                    tone="connected"
                    label="Verified"
                    className="px-2 py-0.5 text-[11px]"
                  />
                ) : null}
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
                  disabled={!canSubmit}
                  className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg bg-foreground px-4 text-[13px] font-medium text-background transition-colors hover:bg-foreground/90 disabled:pointer-events-none disabled:opacity-40"
                >
                  {isSubmitting && <DotGridLoader size={11} />}
                  <span>
                    {isEdit
                      ? isSubmitting
                        ? "Saving…"
                        : "Save changes"
                      : isSubmitting
                        ? "Connecting…"
                        : "Connect"}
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
