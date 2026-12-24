import * as React from "react";
import {
  canChangeWorkspaceConfig,
  queryKeys,
  sameScope,
  useCore,
  useCanChangeWorkspaceConfig,
  useCreateProvider,
  usePlatform,
  useProbeProvider,
  useUpdateProvider,
  type AuthMe,
  type ProbeProviderResult,
  type ProviderConfig,
  type ProviderWireApi,
} from "@ton618/core";
import { connectionNotices } from "./connection-notices";
import type { SubscriptionView } from "./model-catalog";
import {
  PROVIDER_PRESETS,
  WORKSPACE_PRESETS,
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
import { useSubscriptionMagpieActions } from "./use-subscription-magpie-actions";

export type ConnectionSheetStep =
  | "picker"
  | "subscription"
  | "magpie"
  | "configure";

interface ProbeState {
  fingerprint: string;
  result: ProbeProviderResult;
}

export interface UseConnectionSheetParams {
  scope: "personal" | "workspace";
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editingProvider: ProviderConfig | null;
  initialPresetId: string | null;
  subscriptions: readonly SubscriptionView[];
  magpieReachable: boolean;
  disconnectedProviders?: ReadonlySet<string>;
}

export function useConnectionSheet({
  open,
  scope,
  onOpenChange,
  editingProvider,
  initialPresetId,
  subscriptions,
  magpieReachable,
  disconnectedProviders,
}: UseConnectionSheetParams) {
  const sameReader = sameScope();
  const notices = connectionNotices(sameReader);
  const platform = usePlatform();
  const isDesktop = platform.isDesktop;
  const createProvider = useCreateProvider();
  const updateProvider = useUpdateProvider();
  const probeProvider = useProbeProvider();

  const isEdit = Boolean(editingProvider);

  const [step, setStep] = React.useState<ConnectionSheetStep>("picker");
  const [search, setSearch] = React.useState("");
  const [selectedPreset, setSelectedPreset] =
    React.useState<ProviderPreset | null>(null);

  const { canChange } = useCanChangeWorkspaceConfig();
  const { queryClient } = useCore();
  const allowed = open && (scope === "personal" || canChange);
  // A check can outlive this particular form even without a change of reader
  // (close and reopen, Back, a different preset, or loss of admin access).
  const generation = React.useRef(0);
  React.useLayoutEffect(() => () => {
    generation.current++;
  }, [allowed, editingProvider?.id, scope, selectedPreset, step]);
  const captureForm = () => {
    const started = generation.current;
    return () => {
      if (!allowed || !sameReader() || generation.current !== started) return false;
      // A role update may have reached the cache before React closes the sheet.
      return scope === "personal" || canChangeWorkspaceConfig(queryClient.getQueryData<AuthMe>(queryKeys.auth.me()));
    };
  };

  // Endpoint configuration fields
  const [name, setName] = React.useState("");
  const [kind, setKind] = React.useState<string>("custom");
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
  // "More options" of the API-key form (name, URL, format, headers, models).
  const [moreOpen, setMoreOpen] = React.useState(false);

  // Verification state
  const [probeState, setProbeState] = React.useState<ProbeState | null>(null);
  const nextHeaderIdRef = React.useRef(0);

  const subMagpie = useSubscriptionMagpieActions({
    open,
    selectedPreset,
    subscriptions,
    magpieReachable,
    disconnectedProviders,
  });
  const { setSubChecked, resetTransient } = subMagpie;

  const presets = scope === "workspace" ? WORKSPACE_PRESETS : PROVIDER_PRESETS;
  const applyPreset = React.useCallback(
    (preset: ProviderPreset, forceConfigure = false) => {
      setSelectedPreset(preset);
      setName(preset.defaultName);
      setKind(preset.kind);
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
    [setSubChecked],
  );

  // Hydrate or reset form when sheet opens or target changes.
  React.useEffect(() => {
    if (!open) return;

    setSearch("");
    setShowKey(false);
    setModelFilter("");
    setNewModelInput("");
    setProbeState(null);
    resetTransient();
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
        presets.find(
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
    setBaseUrl("");
    setWireApi("chat_completions");
    setApiKey("");
    setClearApiKey(false);
    setHeaders([]);
    setAvailableModels([]);
    setSelectedModels([]);
  }, [open, editingProvider, initialPresetId, applyPreset, resetTransient, presets]);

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
  const canStart = allowed && Boolean(baseUrl.trim()) && !isSubmitting && !isChecking;
  // Key-only presets keep the URL under "More options"; custom endpoints and Magpie show it.
  const showUrlUpFront =
    selectedPreset?.id === "custom" ||
    selectedPreset?.id === "magpie" ||
    !selectedPreset;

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
    const current = captureForm();
    if (!current()) return null;
    const trimmedUrl = baseUrl.trim();
    if (!trimmedUrl) {
      notices.error("Enter a Base URL first");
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

      if (!current()) return null;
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
      if (!current()) return null;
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
    const current = captureForm();
    if (!canStart || !current()) return;
    // One primary action: check the connection first when it hasn't passed for these details.
    let models = selectedModels;
    if (!isVerified) {
      const checked = await handleCheckConnection();
      if (!checked || !current()) return;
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
            if (!current()) return;
            notices.success(`Updated ${saved.name}`);
            onOpenChange(false);
          },
          onError: (err) => { if (current()) notices.error(err.message); },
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
          if (!current()) return;
          notices.success(`Connected ${created.name}`);
          onOpenChange(false);
        },
        onError: (err) => { if (current()) notices.error(err.message); },
      },
    );
  };

  const filteredGroups = React.useMemo(
    () => {
      const items = filterProviderPresets(search, presets);
      if (scope === "personal") return groupProviderPresets(items);
      return items.length ? [{ id: "api_keys" as const, label: "API endpoints", items }] : [];
    },
    [search, presets, scope],
  );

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
    !selectedPreset ||
    selectedPreset.id === "custom" ||
    selectedPreset.apiKeyOptional
      ? "Connect"
      : "Add API key";

  const checkButtonLabel =
    selectedPreset?.group === "api_keys" && selectedPreset.id !== "custom"
      ? "Check key"
      : "Check connection";

  return {
    ...subMagpie,
    isDesktop,
    isEdit,
    step,
    setStep,
    search,
    setSearch,
    selectedPreset,
    applyPreset,
    filteredGroups,
    switchSubscriptionToApiKey,
    headerLogo,
    configureTitle,
    primaryConfigureLabel,
    checkButtonLabel,
    showUrlUpFront,
    canStart,
    isSubmitting,
    isChecking,
    isCheckValidForCurrent,
    isCheckFailedForCurrent,
    isCheckStale,
    probeResult: probeState?.result ?? null,
    name,
    setName,
    baseUrl,
    setBaseUrl,
    wireApi,
    setWireApi,
    apiKey,
    setApiKey,
    showKey,
    setShowKey,
    clearApiKey,
    setClearApiKey,
    moreOpen,
    setMoreOpen,
    headers,
    handleAddHeader,
    handleUpdateHeader,
    handleReplaceHeader,
    handleRemoveHeader,
    availableModels,
    visibleModels,
    selectedModels,
    setSelectedModels,
    modelFilter,
    setModelFilter,
    newModelInput,
    setNewModelInput,
    handleToggleModel,
    handleAddCustomModel,
    handleCheckConnection,
    handleSubmit,
  };
}
