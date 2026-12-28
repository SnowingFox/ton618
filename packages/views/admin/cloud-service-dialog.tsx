import * as React from "react";
import { Plus, X } from "lucide-react";
import {
  useCreateCloudService,
  useUpdateCloudService,
  type CloudService,
  type CloudServiceInput,
  type CloudSize,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  toast,
} from "@ton618/ui";

interface SizeDraft {
  id: string;
  label: string;
  vcpu: string;
  memoryMb: string;
  diskMb: string;
  template: string;
}

function toSizeDraft(sz: CloudSize): SizeDraft {
  return {
    id: sz.id,
    label: sz.label,
    vcpu: String(sz.vcpu),
    memoryMb: String(sz.memoryMb),
    diskMb: String(sz.diskMb),
    template: sz.template ?? "",
  };
}

type TriStateMode = "auto" | "true" | "false";

function normalizeTriState(value: string | undefined): TriStateMode {
  const v = value?.trim().toLowerCase();
  if (v === "true" || v === "false") return v;
  return "auto";
}

const DESKTOP_MODE_LABELS: Record<TriStateMode, string> = {
  auto: "Detect from template",
  true: "Enabled",
  false: "Disabled",
};

const MEMORY_MODE_LABELS: Record<TriStateMode, string> = {
  auto: "Detect",
  true: "Yes",
  false: "Filesystem only",
};

type ServiceProvider = "e2b" | "open";

const PROVIDER_LABELS: Record<ServiceProvider, string> = {
  e2b: "E2B",
  open: "Custom provider",
};

/** Add or edit a service. The API key is write-only: leave it empty to keep the stored key. */
export function ServiceDialog({
  service,
  defaultTemplate,
  open,
  onOpenChange,
}: {
  service: CloudService | null;
  defaultTemplate?: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const create = useCreateCloudService();
  const update = useUpdateCloudService();
  const envBacked = service?.source === "env";
  const [provider, setProvider] = React.useState<ServiceProvider>(service?.provider === "open" ? "open" : "e2b");
  const isOpen = provider === "open";
  const [openUrl, setOpenUrl] = React.useState(service?.open?.url ?? "");
  const [openImage, setOpenImage] = React.useState(service?.open?.image ?? "");
  const [name, setName] = React.useState(service?.name ?? "");
  const [apiUrl, setApiUrl] = React.useState(service?.e2b?.apiUrl ?? "");
  const [sandboxUrl, setSandboxUrl] = React.useState(service?.e2b?.sandboxUrl ?? "");
  const [domain, setDomain] = React.useState(service?.e2b?.domain ?? "");
  const [template, setTemplate] = React.useState(service?.e2b?.template ?? "");
  const [memory, setMemory] = React.useState<TriStateMode>(() => normalizeTriState(service?.e2b?.memorySnapshots));
  const [desktop, setDesktop] = React.useState<TriStateMode>(() => normalizeTriState(service?.e2b?.desktop));
  const [desktopPort, setDesktopPort] = React.useState(
    service?.e2b?.desktopPort ? String(service.e2b.desktopPort) : "",
  );
  const [apiKey, setApiKey] = React.useState("");
  const [maxRunning, setMaxRunning] = React.useState(String(service?.maxRunning ?? 0));
  const [sizes, setSizes] = React.useState<SizeDraft[]>(() => (service?.sizes ?? []).map(toSizeDraft));
  const pending = create.isPending || update.isPending;

  const updateSize = (idx: number, patch: Partial<SizeDraft>) =>
    setSizes((prev) => prev.map((row, i) => (i === idx ? { ...row, ...patch } : row)));

  const addSize = () =>
    setSizes((prev) => [
      ...prev,
      { id: prev.length === 0 ? "large" : "", label: prev.length === 0 ? "Large" : "", vcpu: "4", memoryMb: "8192", diskMb: "40960", template: "" },
    ]);

  const removeSize = (idx: number) => setSizes((prev) => prev.filter((_, i) => i !== idx));

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!envBacked && !name.trim()) {
      toast.error("Give the service a name");
      return;
    }
    if (!envBacked && isOpen && !openUrl.trim()) {
      toast.error("Enter the provider's address");
      return;
    }
    const parsedPort = !envBacked && desktop !== "false" && desktopPort.trim() ? Number(desktopPort.trim()) : 0;
    if (!envBacked && desktop !== "false" && desktopPort.trim() && (!Number.isInteger(parsedPort) || parsedPort < 1 || parsedPort > 65535)) {
      toast.error("Desktop port must be between 1 and 65535");
      return;
    }
    const parsedSizes: CloudSize[] = [];
    const seenIds = new Set<string>();
    for (const row of sizes) {
      const id = row.id.trim();
      if (!id) {
        toast.error("Every custom size needs an ID");
        return;
      }
      if (seenIds.has(id)) {
        toast.error(`Duplicate size ID "${id}"`);
        return;
      }
      seenIds.add(id);
      const vcpu = Number(row.vcpu);
      const memoryMb = Number(row.memoryMb);
      const diskMb = Number(row.diskMb || 0);
      if (!Number.isInteger(vcpu) || vcpu < 1 || !Number.isInteger(memoryMb) || memoryMb < 128 || !Number.isInteger(diskMb) || diskMb < 0) {
        toast.error(`Size "${id}" needs vCPU >= 1, RAM >= 128 MiB, and non-negative disk`);
        return;
      }
      parsedSizes.push({
        id,
        label: row.label.trim() || id,
        vcpu,
        memoryMb,
        diskMb,
        template: row.template.trim() || undefined,
      });
    }
    const input: CloudServiceInput = {
      maxRunning: Math.max(0, Number(maxRunning) || 0),
      sizes: parsedSizes,
    };
    if (!envBacked) {
      input.name = name.trim();
      input.provider = provider;
      if (apiKey.trim()) input.apiKey = apiKey.trim();
    }
    if (!envBacked && isOpen) {
      input.open = { url: openUrl.trim(), image: openImage.trim() || undefined };
    } else if (!envBacked) {
      input.e2b = {
        apiUrl: apiUrl.trim() || undefined,
        sandboxUrl: sandboxUrl.trim() || undefined,
        domain: domain.trim() || undefined,
        template: template.trim() || undefined,
        memorySnapshots: memory,
        desktop,
        desktopPort: desktop === "false" ? undefined : parsedPort || undefined,
        caPem: service?.e2b?.caPem || undefined,
      };
    }
    const done = {
      onSuccess: () => {
        toast.success(service ? "Service saved" : "Service added");
        onOpenChange(false);
      },
      onError: (err: Error) => toast.error(err.message),
    };
    if (service) update.mutate({ id: service.id, patch: input }, done);
    else create.mutate({ input }, done);
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flat-overlay max-h-[85vh] overflow-y-auto sm:max-w-[540px]">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{service ? `Edit ${service.name}` : "Add a service"}</DialogTitle>
            <DialogDescription>
              {envBacked
                ? "Endpoint, template and key come from the server's E2B_* environment."
                : isOpen
                  ? "Any service that speaks the ton618 provider protocol over HTTP."
                  : "Any E2B-compatible endpoint. Same settings as the official E2B SDKs."}
            </DialogDescription>
          </DialogHeader>
          {!service && (
            <Field label="Provider" htmlFor="svc-provider">
              <Select value={provider} onValueChange={(v) => v && setProvider(v as ServiceProvider)}>
                <SelectTrigger id="svc-provider" size="sm" className="w-full">
                  <SelectValue>{(v) => PROVIDER_LABELS[v === "open" ? "open" : "e2b"]}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="e2b">{PROVIDER_LABELS.e2b}</SelectItem>
                  <SelectItem value="open">{PROVIDER_LABELS.open}</SelectItem>
                </SelectContent>
              </Select>
            </Field>
          )}
          <Field label="Name" htmlFor="svc-name">
            <Input id="svc-name" value={name} disabled={envBacked} onChange={(e) => setName(e.target.value)} placeholder="us-east" />
          </Field>
          {isOpen ? (
            <OpenProviderFields url={openUrl} onUrl={setOpenUrl} image={openImage} onImage={setOpenImage} />
          ) : (
            <>
              <Field label="API URL" htmlFor="svc-api" hint="Default https://api.<domain>">
                <Input id="svc-api" value={apiUrl} disabled={envBacked} onChange={(e) => setApiUrl(e.target.value)} placeholder="https://api.e2b.app" className="font-mono text-caption" />
              </Field>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field label="Sandbox URL" htmlFor="svc-sbx" hint="Optional single endpoint">
                  <Input id="svc-sbx" value={sandboxUrl} disabled={envBacked} onChange={(e) => setSandboxUrl(e.target.value)} className="font-mono text-caption" />
                </Field>
                <Field label="Domain" htmlFor="svc-domain" hint="Default e2b.app">
                  <Input id="svc-domain" value={domain} disabled={envBacked} onChange={(e) => setDomain(e.target.value)} className="font-mono text-caption" />
                </Field>
              </div>
              <Field label="Template" htmlFor="svc-template" hint="Leave empty to use the server default">
                <Input
                  id="svc-template"
                  value={template}
                  disabled={envBacked}
                  onChange={(e) => setTemplate(e.target.value)}
                  placeholder={defaultTemplate || "ton618-agent"}
                  className="font-mono text-caption"
                />
              </Field>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field label="Desktop" htmlFor="svc-desktop" hint="On-demand XFCE + VNC stack">
                  <Select value={desktop} onValueChange={(v) => v && setDesktop(v as typeof desktop)} disabled={envBacked}>
                    <SelectTrigger id="svc-desktop" size="sm" className="w-full">
                      <SelectValue>{(v) => DESKTOP_MODE_LABELS[normalizeTriState(v as string | undefined)]}</SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="auto">Detect from template</SelectItem>
                      <SelectItem value="true">Enabled</SelectItem>
                      <SelectItem value="false">Disabled</SelectItem>
                    </SelectContent>
                  </Select>
                </Field>
                <Field label="Desktop port" htmlFor="svc-desktop-port" hint="WebSocket VNC port (default 6080)">
                  <Input
                    id="svc-desktop-port"
                    inputMode="numeric"
                    disabled={envBacked || desktop === "false"}
                    value={desktopPort}
                    onChange={(e) => setDesktopPort(e.target.value.replace(/[^0-9]/g, ""))}
                    placeholder="6080"
                    className="font-mono text-caption"
                  />
                </Field>
              </div>
            </>
          )}
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            {!isOpen && (
              <Field label="Memory snapshots" htmlFor="svc-mem">
                <Select value={memory} onValueChange={(v) => v && setMemory(v as typeof memory)} disabled={envBacked}>
                  <SelectTrigger id="svc-mem" size="sm" className="w-full">
                    <SelectValue>{(v) => MEMORY_MODE_LABELS[normalizeTriState(v as string | undefined)]}</SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="auto">Detect</SelectItem>
                    <SelectItem value="true">Yes</SelectItem>
                    <SelectItem value="false">Filesystem only</SelectItem>
                  </SelectContent>
                </Select>
              </Field>
            )}
            <Field label="Max running" htmlFor="svc-max" hint="0 = no cap">
              <Input id="svc-max" inputMode="numeric" value={maxRunning} onChange={(e) => setMaxRunning(e.target.value.replace(/[^0-9]/g, ""))} />
            </Field>
          </div>
          {!envBacked && (
            <Field
              label="API key"
              htmlFor="svc-key"
              hint={service?.apiKeySet ? `Stored ${service.apiKeyHint ?? ""}. Leave empty to keep it.` : "Sent only to this service. Never shown again."}
            >
              <Input id="svc-key" type="password" autoComplete="off" value={apiKey} onChange={(e) => setApiKey(e.target.value)} placeholder={service?.apiKeySet ? "••••••••" : ""} />
            </Field>
          )}
          <div className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3">
            <div className="flex items-center justify-between gap-2">
              <div className="flex flex-col gap-0.5">
                <span className="text-caption font-medium text-foreground">Size ladder override</span>
                <span className="text-micro text-muted-foreground-3">
                  {sizes.length === 0 ? "Inherits deployment sizes." : "Overrides deployment sizes on this service."}
                </span>
              </div>
              <Button type="button" variant="outline" size="sm" onClick={addSize}>
                <Plus />
                Add size
              </Button>
            </div>
            {sizes.length > 0 && (
              <div className="flex flex-col gap-2">
                {sizes.map((row, idx) => (
                  <div
                    key={idx}
                    data-slot="cloud-service-size-editor"
                    className="grid grid-cols-2 gap-2 rounded-[6px] border-[0.5px] border-border-1 bg-section/40 p-2.5 sm:grid-cols-[1fr_1fr_64px_84px_84px_auto]"
                  >
                    <label className="flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">ID</span>
                      <Input
                        aria-label={`Size ${idx + 1} ID`}
                        value={row.id}
                        onChange={(e) => updateSize(idx, { id: e.target.value })}
                        placeholder="large"
                        className="font-mono text-caption"
                      />
                    </label>
                    <label className="flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">Label</span>
                      <Input
                        aria-label={`Size ${idx + 1} label`}
                        value={row.label}
                        onChange={(e) => updateSize(idx, { label: e.target.value })}
                        placeholder="Large"
                        className="text-caption"
                      />
                    </label>
                    <label className="flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">vCPU</span>
                      <Input
                        aria-label={`Size ${idx + 1} vCPU`}
                        inputMode="numeric"
                        value={row.vcpu}
                        onChange={(e) => updateSize(idx, { vcpu: e.target.value.replace(/[^0-9]/g, "") })}
                        placeholder="4"
                        className="font-mono text-caption"
                      />
                    </label>
                    <label className="flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">RAM MiB</span>
                      <Input
                        aria-label={`Size ${idx + 1} RAM MiB`}
                        inputMode="numeric"
                        value={row.memoryMb}
                        onChange={(e) => updateSize(idx, { memoryMb: e.target.value.replace(/[^0-9]/g, "") })}
                        placeholder="8192"
                        className="font-mono text-caption"
                      />
                    </label>
                    <label className="flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">Disk MiB</span>
                      <Input
                        aria-label={`Size ${idx + 1} Disk MiB`}
                        inputMode="numeric"
                        value={row.diskMb}
                        onChange={(e) => updateSize(idx, { diskMb: e.target.value.replace(/[^0-9]/g, "") })}
                        placeholder="40960"
                        className="font-mono text-caption"
                      />
                    </label>
                    <div className="flex items-end pb-0.5">
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label={`Remove size ${idx + 1}`}
                        onClick={() => removeSize(idx)}
                      >
                        <X className="size-3.5" />
                      </Button>
                    </div>
                    <label className="col-span-full flex flex-col gap-1">
                      <span className="text-[10px] text-muted-foreground-3">Template override (optional)</span>
                      <Input
                        aria-label={`Size ${idx + 1} template`}
                        value={row.template}
                        onChange={(e) => updateSize(idx, { template: e.target.value })}
                        placeholder="Leave empty to use service template"
                        className="font-mono text-caption"
                      />
                    </label>
                  </div>
                ))}
              </div>
            )}
          </div>
          <DialogFooter>
            <Button type="button" variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" variant="plate" size="sm" disabled={pending}>
              {pending && <DotGridLoader size={9} label="Saving" />}
              {service ? "Save" : "Add service"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function OpenProviderFields({
  url,
  onUrl,
  image,
  onImage,
}: {
  url: string;
  onUrl: (v: string) => void;
  image: string;
  onImage: (v: string) => void;
}): React.JSX.Element {
  return (
    <>
      <Field label="Address" htmlFor="svc-open-url" hint="Without /v1">
        <Input id="svc-open-url" value={url} onChange={(e) => onUrl(e.target.value)} placeholder="https://sandboxes.example.com" className="font-mono text-caption" />
      </Field>
      <Field label="Base image" htmlFor="svc-open-image" hint="Leave empty to use the provider's own. A project can have its own image.">
        <Input id="svc-open-image" value={image} onChange={(e) => onImage(e.target.value)} placeholder="registry.example.com/team/base:1" className="font-mono text-caption" />
      </Field>
    </>
  );
}

function Field({
  label,
  htmlFor,
  hint,
  children,
}: {
  label: string;
  htmlFor: string;
  hint?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={htmlFor} className="text-caption text-foreground">
        {label}
      </Label>
      {children}
      {hint && <span className="text-micro text-muted-foreground-3">{hint}</span>}
    </div>
  );
}
