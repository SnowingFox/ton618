import * as React from "react";
import { AlertTriangle, Check, Copy, KeyRound, Plus, Trash2 } from "lucide-react";
import {
  useApiKeys,
  useCreateApiKey,
  useGatewayStatus,
  usePlatform,
  useRevokeApiKey,
  type ApiKey,
  type ApiKeyScope,
  type CreatedApiKey,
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
  SettingsCard,
  SettingsSection,
  Skeleton,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { resolveServerUrl } from "../devboxes/devbox-utils";
import { LineStrut } from "../machines/machine-status";
import { useSkeletonCount } from "../machines/use-live-ui";
import {
  API_KEY_EXPIRY_OPTIONS,
  API_KEY_SCOPE_OPTIONS,
  formatScopes,
  gatewayBaseUrls,
  gatewayCurlSnippet,
  normalizeScopes,
} from "./api-keys-model";
import { SettingsPageHeader } from "./settings-page-header";

export function ApiKeysSettings(): React.JSX.Element {
  const platform = usePlatform();
  const keysQuery = useApiKeys();
  // No Official provider on this server (TON618_OFFICIAL_ROUTES=off): no Official API section.
  const officialOff = Boolean(useGatewayStatus().data?.officialOff);
  const [createOpen, setCreateOpen] = React.useState(false);
  const [created, setCreated] = React.useState<CreatedApiKey | null>(null);

  const keys = (keysQuery.data ?? []).filter((k) => !k.revokedAt);
  const skeletons = useSkeletonCount("api-keys", keysQuery.data ? keys.length : undefined);
  const serverUrl = resolveServerUrl(platform.apiBaseUrl);

  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader
        title="API keys"
        description={
          officialOff
            ? "Keys for scripts, CI and other tools: the Ton618 API. A key is shown once, when you create it."
            : "Keys for scripts, CI and other tools: the Ton618 API and the official model gateway. A key is shown once, when you create it."
        }
        actions={
          <Button variant="outline" size="sm" onClick={() => setCreateOpen(true)}>
            <Plus />
            <span>Create key</span>
          </Button>
        }
      />

      <SettingsSection title="Your API keys">
        <SettingsCard>
          {keysQuery.isLoading ? (
            Array.from({ length: skeletons }, (_, i) => <ApiKeyRowSkeleton key={i} />)
          ) : keysQuery.isError ? (
            <div className="px-4 py-8 text-center text-caption text-muted-foreground-2">
              {keysQuery.error?.message ?? "Couldn't load API keys."}
            </div>
          ) : keys.length === 0 ? (
            <div className="flex flex-col items-center gap-2 px-4 py-8 text-center">
              <KeyRound className="size-6 text-muted-foreground-3" />
              <p className="text-caption text-muted-foreground-2">No API keys yet.</p>
              <Button size="xs" variant="outline" onClick={() => setCreateOpen(true)}>
                Create key
              </Button>
            </div>
          ) : (
            keys.map((key) => <ApiKeyRow key={key.id} apiKey={key} />)
          )}
        </SettingsCard>
      </SettingsSection>

      {!officialOff && (
        <SettingsSection
          title="Official API"
          description="Call models through Ton618 with a key that has the gateway scope. Usage is metered to this workspace."
        >
          <SettingsCard>
            <div className="flex flex-col gap-3 px-4 py-3">
              <CodeSnippet code={gatewayCurlSnippet(serverUrl)} />
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                {gatewayBaseUrls(serverUrl).map((entry) => (
                  <CopyField key={entry.label} label={entry.label} value={entry.url} />
                ))}
              </div>
              <p className="text-micro text-muted-foreground-2">
                Point an Anthropic or OpenAI SDK at these base URLs and pass the key
                as the API key.
              </p>
            </div>
          </SettingsCard>
        </SettingsSection>
      )}

      <CreateApiKeyDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={(result) => {
          setCreateOpen(false);
          setCreated(result);
        }}
      />
      <SecretOnceDialog created={created} onClose={() => setCreated(null)} />
    </div>
  );
}

function ApiKeyRow({ apiKey }: { apiKey: ApiKey }): React.JSX.Element {
  const revoke = useRevokeApiKey();
  const [confirmOpen, setConfirmOpen] = React.useState(false);
  const expired = apiKey.expiresAt ? Date.parse(apiKey.expiresAt) <= Date.now() : false;

  return (
    <div className="flex items-center gap-3 px-4 py-3">
      <KeyRound className="size-4 shrink-0 text-muted-foreground-2" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate text-label font-medium text-foreground">{apiKey.name}</span>
          <code className="shrink-0 rounded bg-secondary px-1.5 py-px font-mono text-[11px] text-muted-foreground-1">
            {apiKey.prefix}…
          </code>
          {expired && (
            <span className="shrink-0 text-micro text-destructive">Expired</span>
          )}
        </div>
        <div className="truncate text-micro text-muted-foreground-2">
          {formatScopes(apiKey.scopes)}
          {" · "}
          {apiKey.lastUsedAt ? `Used ${formatRelativeTimeAgo(apiKey.lastUsedAt)}` : "Never used"}
          {" · "}
          Created {formatRelativeTimeAgo(apiKey.createdAt)}
          {apiKey.expiresAt && !expired
            ? ` · Expires ${new Date(apiKey.expiresAt).toLocaleDateString()}`
            : ""}
        </div>
      </div>
      <Button
        type="button"
        size="xs"
        variant="destructiveGhost"
        onClick={() => setConfirmOpen(true)}
      >
        <Trash2 className="size-3" />
        <span>Revoke</span>
      </Button>

      <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Revoke {apiKey.name}?</DialogTitle>
            <DialogDescription>
              Anything using a key that starts with{" "}
              <code className="font-mono">{apiKey.prefix}</code> stops working
              immediately. This can't be undone.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" size="sm" onClick={() => setConfirmOpen(false)}>
              Cancel
            </Button>
            <Button
              variant="destructive"
              size="sm"
              disabled={revoke.isPending}
              onClick={() =>
                revoke.mutate(apiKey.id, {
                  onSuccess: () => {
                    setConfirmOpen(false);
                    toast.success(`Revoked ${apiKey.name}`);
                  },
                  onError: (err) => toast.error(err.message),
                })
              }
            >
              {revoke.isPending ? "Revoking…" : "Revoke key"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function ApiKeyRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-center gap-3 px-4 py-3" aria-hidden="true">
      <Skeleton className="size-4 shrink-0 rounded-[3px]" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 items-center gap-2">
          <LineStrut className="text-label" />
          <Skeleton className="h-3.5 w-28 rounded-[3px]" />
          <Skeleton className="h-[18.5px] w-24 rounded" />
        </div>
        <div className="flex items-center">
          <LineStrut className="text-micro" />
          <Skeleton className="h-3 w-64 rounded-[3px]" />
        </div>
      </div>
      <Skeleton className="h-[var(--button-height-xs)] w-[72px] rounded-md" />
    </div>
  );
}

function CreateApiKeyDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (created: CreatedApiKey) => void;
}): React.JSX.Element {
  const createKey = useCreateApiKey();
  const [name, setName] = React.useState("");
  const [scopes, setScopes] = React.useState<ApiKeyScope[]>(["gateway"]);
  const [expiry, setExpiry] = React.useState<number | null>(90);

  React.useEffect(() => {
    if (open) {
      setName("");
      setScopes(["gateway"]);
      setExpiry(90);
    }
  }, [open]);

  const toggleScope = (scope: ApiKeyScope) =>
    setScopes((prev) =>
      normalizeScopes(prev.includes(scope) ? prev.filter((s) => s !== scope) : [...prev, scope]),
    );

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim() || scopes.length === 0) return;
    createKey.mutate(
      {
        name: name.trim(),
        scopes,
        expiresInDays: expiry ?? undefined,
      },
      {
        onSuccess: onCreated,
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const fullAccess = scopes.includes("*");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={handleSubmit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>Create API key</DialogTitle>
            <DialogDescription>
              Give the key only the scopes it needs.
            </DialogDescription>
          </DialogHeader>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="api-key-name" className="text-caption text-muted-foreground-1">
              Name
            </Label>
            <Input
              id="api-key-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="CI pipeline"
              autoFocus
            />
          </div>

          <fieldset className="flex flex-col gap-1.5">
            <legend className="mb-1.5 text-caption text-muted-foreground-1">Scopes</legend>
            <div className="divide-y-[0.5px] divide-border-1 overflow-hidden rounded-lg border-[0.5px] border-border-2">
              {API_KEY_SCOPE_OPTIONS.map((opt) => {
                const checked = scopes.includes(opt.id);
                const implied = fullAccess && opt.id !== "*";
                return (
                  <label
                    key={opt.id}
                    className={cn(
                      "flex cursor-pointer items-start gap-2.5 px-3 py-2 transition-colors hover:bg-row-hover",
                      implied && "cursor-default opacity-55 hover:bg-transparent",
                    )}
                  >
                    <Input
                      type="checkbox"
                      checked={checked || implied}
                      disabled={implied}
                      onChange={() => toggleScope(opt.id)}
                      className="mt-0.5 accent-[var(--color-primary)]"
                    />
                    <span className="flex min-w-0 flex-col">
                      <span className="text-caption font-medium text-foreground">{opt.label}</span>
                      <span className="text-micro text-muted-foreground-2">{opt.description}</span>
                    </span>
                  </label>
                );
              })}
            </div>
          </fieldset>

          <div className="flex flex-col gap-1.5">
            <span className="text-caption text-muted-foreground-1">Expires</span>
            <div className="inline-flex w-fit rounded-md bg-secondary p-0.5" role="radiogroup">
              {API_KEY_EXPIRY_OPTIONS.map((opt) => (
                <Button variant="ghost"
                  key={opt.label}
                  type="button"
                  role="radio"
                  aria-checked={expiry === opt.days}
                  onClick={() => setExpiry(opt.days)}
                  className={cn(
                    "h-7 cursor-pointer rounded-[calc(var(--radius-button)-2px)] px-2.5 text-caption font-medium transition-colors",
                    expiry === opt.days
                      ? "bg-card text-foreground shadow-plate"
                      : "text-muted-foreground-1 hover:text-foreground",
                  )}
                >
                  {opt.label}
                </Button>
              ))}
            </div>
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" size="sm" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button variant="plate"
              type="submit"
              size="sm"
              disabled={!name.trim() || scopes.length === 0 || createKey.isPending}
            >
              {createKey.isPending ? "Creating…" : "Create key"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function SecretOnceDialog({
  created,
  onClose,
}: {
  created: CreatedApiKey | null;
  onClose: () => void;
}): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  React.useEffect(() => setCopied(false), [created]);

  return (
    <Dialog open={created !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Copy your new key</DialogTitle>
          <DialogDescription>
            {created ? `${created.key.name} · ${formatScopes(created.key.scopes)}` : ""}
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <Button variant="ghost"
            type="button"
            onClick={() =>
              created &&
              void copyText(created.secret).then((ok) => {
                if (ok) {
                  setCopied(true);
                  toast.success("Copied API key");
                }
              })
            }
            className="group flex w-full min-w-0 cursor-pointer items-center gap-2 rounded-md border-[0.5px] border-border-2 bg-section px-3 py-2 text-left"
          >
            <code className="min-w-0 flex-1 font-mono text-caption break-all text-foreground select-all">
              {created?.secret}
            </code>
            {copied ? (
              <Check className="size-4 shrink-0 text-success" />
            ) : (
              <Copy className="size-4 shrink-0 text-muted-foreground-2 group-hover:text-foreground" />
            )}
          </Button>
          <p className="flex items-start gap-2 rounded-md bg-warning-subtle px-3 py-2 text-caption text-warning-fg">
            <AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
            <span>
              This is the only time the key is shown. Store it somewhere safe; if
              you lose it, revoke it and create a new one.
            </span>
          </p>
        </div>
        <DialogFooter>
          <Button variant="plate" size="sm" onClick={onClose}>
            {copied ? "Done" : "I've stored it"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function CodeSnippet({ code }: { code: string }): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  return (
    <div className="relative">
      <pre className="overflow-x-auto rounded-md border-[0.5px] border-border-1 bg-section px-3 py-2.5 pr-10 font-mono text-[11.5px] leading-[18px] text-muted-foreground-1">
        {code}
      </pre>
      <Button variant="ghost"
        type="button"
        aria-label="Copy snippet"
        onClick={() =>
          void copyText(code).then((ok) => {
            if (ok) {
              setCopied(true);
              window.setTimeout(() => setCopied(false), 1500);
            }
          })
        }
        className="absolute top-2 right-2 inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
      >
        {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
      </Button>
    </div>
  );
}

function CopyField({ label, value }: { label: string; value: string }): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  return (
    <Button variant="ghost"
      type="button"
      onClick={() =>
        void copyText(value).then((ok) => {
          if (ok) {
            setCopied(true);
            window.setTimeout(() => setCopied(false), 1500);
          }
        })
      }
      className="group flex min-w-0 cursor-pointer flex-col gap-0.5 rounded-md border-[0.5px] border-border-1 px-2.5 py-1.5 text-left transition-colors hover:border-border-2"
    >
      <span className="flex items-center justify-between gap-2 text-micro text-muted-foreground-2">
        <span>{label}</span>
        {copied ? <Check className="size-3" /> : <Copy className="size-3 opacity-0 group-hover:opacity-100" />}
      </span>
      <code className="truncate font-mono text-[11px] text-foreground">{value}</code>
    </Button>
  );
}
