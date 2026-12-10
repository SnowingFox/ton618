import * as React from "react";
import { Plus, Trash2 } from "lucide-react";
import {
  useCreateProvider,
  useDeleteProvider,
  useProviders,
  type ProviderKind,
  type ProviderWireApi,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  ProviderLogo,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsSection,
  Textarea,
  toast,
} from "@ton618/ui";

const KIND_OPTIONS: { id: ProviderKind; label: string; wire: ProviderWireApi; baseUrl: string }[] = [
  { id: "anthropic", label: "Anthropic", wire: "anthropic_messages", baseUrl: "https://api.anthropic.com" },
  { id: "openai", label: "OpenAI", wire: "responses", baseUrl: "https://api.openai.com/v1" },
  { id: "openrouter", label: "OpenRouter", wire: "chat_completions", baseUrl: "https://openrouter.ai/api/v1" },
  { id: "deepseek", label: "DeepSeek", wire: "chat_completions", baseUrl: "https://api.deepseek.com" },
  { id: "google", label: "Google", wire: "chat_completions", baseUrl: "https://generativelanguage.googleapis.com/v1beta/openai" },
  { id: "openai_compatible", label: "OpenAI-compatible", wire: "chat_completions", baseUrl: "" },
  { id: "custom", label: "Custom endpoint", wire: "chat_completions", baseUrl: "" },
];

const WIRE_LABEL: Record<ProviderWireApi, string> = {
  anthropic_messages: "Anthropic Messages",
  responses: "OpenAI Responses",
  chat_completions: "Chat Completions",
};

export function ByokSection(): React.JSX.Element {
  const providersQuery = useProviders();
  const deleteProvider = useDeleteProvider();
  const [addOpen, setAddOpen] = React.useState(false);

  const custom = (providersQuery.data ?? []).filter(
    (p) => p.routeKind === "byok" || (!p.discovered && p.routeKind !== "magpie"),
  );

  return (
    <SettingsSection
      title="Bring your own key"
      description="Add an API key or an OpenAI / Anthropic-compatible endpoint. Keys are stored on this server and never shown again."
    >
      <SettingsCard>
        <div className="flex items-center justify-between gap-3 px-4 py-2.5">
          <span className="text-caption text-muted-foreground-1">
            {custom.length === 0
              ? "No keys yet"
              : `${custom.length} ${custom.length === 1 ? "connection" : "connections"}`}
          </span>
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Add key"
            onClick={() => setAddOpen(true)}
          >
            <Plus className="size-3.5" />
          </Button>
        </div>
        {custom.map((prov) => (
          <div key={prov.id} className="flex items-center gap-3 px-4 py-3">
            <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-border-1 bg-section">
              <ProviderLogo provider={prov.kind} size={16} mono />
            </span>
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="truncate text-label font-medium text-foreground">
                {prov.name}
              </span>
              <span className="truncate font-mono text-micro text-muted-foreground-2">
                {prov.baseUrl || prov.kind}
                {prov.apiKeyHint ? ` · key ${prov.apiKeyHint}` : ""}
                {prov.models?.length ? ` · ${prov.models.length} models` : ""}
              </span>
            </div>
            {prov.wireApi && (
              <span className="hidden shrink-0 text-caption text-muted-foreground-2 sm:inline">
                {WIRE_LABEL[prov.wireApi as ProviderWireApi] ?? prov.wireApi}
              </span>
            )}
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={`Remove ${prov.name}`}
              disabled={deleteProvider.isPending}
              onClick={() =>
                deleteProvider.mutate(prov.id, {
                  onSuccess: () => toast.success(`Removed ${prov.name}`),
                  onError: (err) => toast.error(err.message),
                })
              }
            >
              <Trash2 className="size-3.5 text-muted-foreground-2" />
            </Button>
          </div>
        ))}
      </SettingsCard>
      <AddKeyDialog open={addOpen} onOpenChange={setAddOpen} />
    </SettingsSection>
  );
}

function AddKeyDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const createProvider = useCreateProvider();
  const [kind, setKind] = React.useState<ProviderKind>("anthropic");
  const preset = KIND_OPTIONS.find((k) => k.id === kind) ?? KIND_OPTIONS[0]!;
  const [name, setName] = React.useState("");
  const [baseUrl, setBaseUrl] = React.useState(preset.baseUrl);
  const [wireApi, setWireApi] = React.useState<ProviderWireApi>(preset.wire);
  const [apiKey, setApiKey] = React.useState("");
  const [modelsText, setModelsText] = React.useState("");

  React.useEffect(() => {
    setBaseUrl(preset.baseUrl);
    setWireApi(preset.wire);
  }, [preset]);

  const reset = () => {
    setName("");
    setApiKey("");
    setModelsText("");
  };

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!baseUrl.trim()) {
      toast.error("Base URL is required");
      return;
    }
    const models = modelsText
      .split(/[\n,]/)
      .map((s) => s.trim())
      .filter(Boolean);
    createProvider.mutate(
      {
        name: name.trim() || preset.label,
        kind,
        routeKind: "byok",
        wireApi,
        baseUrl: baseUrl.trim(),
        apiKey: apiKey.trim() || undefined,
        models: models.length > 0 ? models : undefined,
        enabled: true,
      },
      {
        onSuccess: (created) => {
          toast.success(`Added ${created.name}`);
          reset();
          onOpenChange(false);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={handleSubmit} className="flex min-w-0 flex-col gap-4">
          <DialogHeader>
            <DialogTitle>Add a key</DialogTitle>
            <DialogDescription className="text-caption">
              Models served by this key show up in the model picker under their own route.
            </DialogDescription>
          </DialogHeader>

          <div className="flex flex-col gap-3">
            <div className="grid grid-cols-2 gap-2.5">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="byok-kind" className="text-caption text-muted-foreground-1">Provider</Label>
                <Select value={kind} onValueChange={(v) => v && setKind(v as ProviderKind)}>
                  <SelectTrigger id="byok-kind" className="w-full">
                    <SelectValue>
                      <span className="flex items-center gap-2">
                        <ProviderLogo provider={kind} size={13} mono />
                        {preset.label}
                      </span>
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {KIND_OPTIONS.map((opt) => (
                      <SelectItem key={opt.id} value={opt.id}>
                        <ProviderLogo provider={opt.id} size={13} mono />
                        {opt.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="byok-name" className="text-caption text-muted-foreground-1">Name</Label>
                <Input
                  id="byok-name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={`My ${preset.label} key`}
                />
              </div>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="byok-key" className="text-caption text-muted-foreground-1">API key</Label>
              <Input
                id="byok-key"
                type="password"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder="sk-…"
                className="font-mono text-caption"
                autoComplete="off"
              />
            </div>
            <div className="grid grid-cols-[1fr_auto] gap-2.5">
              <div className="flex min-w-0 flex-col gap-1.5">
                <Label htmlFor="byok-url" className="text-caption text-muted-foreground-1">Base URL</Label>
                <Input
                  id="byok-url"
                  value={baseUrl}
                  onChange={(e) => setBaseUrl(e.target.value)}
                  placeholder="https://gateway.example.com/v1"
                  className="font-mono text-caption"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="byok-wire" className="text-caption text-muted-foreground-1">Protocol</Label>
                <Select value={wireApi} onValueChange={(v) => v && setWireApi(v as ProviderWireApi)}>
                  <SelectTrigger id="byok-wire" className="w-44">
                    <SelectValue>{WIRE_LABEL[wireApi]}</SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {(Object.keys(WIRE_LABEL) as ProviderWireApi[]).map((w) => (
                      <SelectItem key={w} value={w}>
                        {WIRE_LABEL[w]}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="byok-models" className="text-caption text-muted-foreground-1">
                Models <span className="text-muted-foreground-3">(optional, comma separated)</span>
              </Label>
              <Textarea
                id="byok-models"
                rows={2}
                value={modelsText}
                onChange={(e) => setModelsText(e.target.value)}
                placeholder="provider/model-a, provider/model-b"
                className="font-mono text-caption"
              />
            </div>
          </div>

          <DialogFooter>
            <Button type="button" variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" size="sm" disabled={createProvider.isPending}>
              {createProvider.isPending ? "Saving…" : "Add key"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
