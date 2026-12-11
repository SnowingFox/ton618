import * as React from "react";
import {
  ArrowLeft,
  ArrowRight,
  Check,
  Container,
  Copy,
  RefreshCw,
  Search,
  Server,
} from "lucide-react";
import {
  useCreateTarget,
  useDiscoverDocker,
  useDiscoverSsh,
  usePlatform,
  useTargets,
  type DockerContainerInfo,
  type SSHConfigHost,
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
  Tabs,
  TabsList,
  TabsTrigger,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import {
  PHONE_SHEET,
  PHONE_SHEET_BODY,
  PHONE_SHEET_FOOTER,
  PHONE_SHEET_HEADER,
  useIsPhone,
} from "../settings/responsive";
import { CloudDevboxCard } from "./cloud-devbox-card";
import { resolveDaemonCommand } from "./devbox-utils";

export type AddDevboxStep = "cloud" | "custom";
type CustomTab = "ssh" | "docker" | "manual";

export interface AddDevboxDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  initialStep?: AddDevboxStep;
  defaultNodeId?: string;
}

export function AddDevboxDialog({
  open,
  onOpenChange,
  initialStep = "cloud",
  defaultNodeId,
}: AddDevboxDialogProps): React.JSX.Element {
  const [step, setStep] = React.useState<AddDevboxStep>(initialStep);
  const isPhone = useIsPhone();

  React.useEffect(() => {
    if (open) setStep(initialStep);
  }, [open, initialStep]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className={cn("gap-0 sm:max-w-xl", PHONE_SHEET)} initialFocus={!isPhone}>
        {step === "cloud" ? (
          <CloudStep
            onCustom={() => setStep("custom")}
            onClose={() => onOpenChange(false)}
          />
        ) : (
          <CustomStep
            open={open}
            defaultNodeId={defaultNodeId}
            onBack={() => setStep("cloud")}
            onDone={() => onOpenChange(false)}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function CloudStep({
  onCustom,
  onClose,
}: {
  onCustom: () => void;
  onClose: () => void;
}): React.JSX.Element {
  return (
    <>
      <DialogHeader className={cn("pb-4", PHONE_SHEET_HEADER)}>
        <DialogTitle>Add a devbox</DialogTitle>
        <DialogDescription className="text-caption">
          Agents run inside a devbox. Start with a cloud devbox we host for you,
          or connect a machine you already have.
        </DialogDescription>
      </DialogHeader>

      <div className={cn("flex min-w-0 flex-col", PHONE_SHEET_BODY)}>
        <CloudDevboxCard onReady={onClose} />

        <button
          type="button"
          onClick={onCustom}
          className="mt-3 mb-1 inline-flex w-fit cursor-pointer items-center gap-1 text-caption text-muted-foreground-2 underline-offset-4 transition-colors hover:text-foreground hover:underline max-sm:min-h-10"
        >
          <span>Use your own devbox (SSH / Docker)</span>
          <ArrowRight className="size-3" />
        </button>
      </div>
    </>
  );
}

function CustomStep({
  open,
  defaultNodeId,
  onBack,
  onDone,
}: {
  open: boolean;
  defaultNodeId?: string;
  onBack: () => void;
  onDone: () => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const createTarget = useCreateTarget();
  const targetsQuery = useTargets();
  const sshHostsQuery = useDiscoverSsh(defaultNodeId, { enabled: open });
  const dockerQuery = useDiscoverDocker(defaultNodeId, { enabled: open });

  const [tab, setTab] = React.useState<CustomTab>("ssh");
  const [hostFilter, setHostFilter] = React.useState("");
  const [pendingKey, setPendingKey] = React.useState<string | null>(null);
  const [copied, setCopied] = React.useState(false);

  const [manual, setManual] = React.useState({
    name: "",
    host: "",
    user: "",
    port: "22",
    identity: "",
    cwd: "",
  });

  const targets = targetsQuery.data ?? [];
  const sshHosts = sshHostsQuery.data ?? [];
  const containers = dockerQuery.data ?? [];
  const daemonCmd = resolveDaemonCommand(platform.wsBaseUrl);

  const addedSshAliases = React.useMemo(
    () =>
      new Set(
        targets
          .filter((t) => t.kind === "ssh")
          .map((t) => t.ssh?.hostAlias || t.ssh?.host || ""),
      ),
    [targets],
  );
  const addedContainers = React.useMemo(
    () =>
      new Set(
        targets
          .filter((t) => t.kind === "docker")
          .flatMap((t) => [t.docker?.containerId, t.docker?.containerName])
          .filter(Boolean) as string[],
      ),
    [targets],
  );

  const filteredHosts = React.useMemo(() => {
    const q = hostFilter.trim().toLowerCase();
    if (!q) return sshHosts;
    return sshHosts.filter(
      (h) =>
        h.alias.toLowerCase().includes(q) ||
        h.hostName.toLowerCase().includes(q) ||
        (h.user ?? "").toLowerCase().includes(q),
    );
  }, [hostFilter, sshHosts]);

  const handleImportSshHost = (host: SSHConfigHost) => {
    const key = `ssh:${host.alias}`;
    setPendingKey(key);
    createTarget.mutate(
      {
        nodeId: defaultNodeId,
        name: host.alias || host.hostName,
        kind: "ssh",
        ssh: {
          host: host.hostName,
          hostAlias: host.alias,
          user: host.user,
          port: host.port,
          identityFile: host.identityFile,
          proxyJump: host.proxyJump,
          controlMaster: true,
        },
      },
      {
        onSuccess: (target) => {
          toast.success(`Added ${target.name}`);
          onDone();
        },
        onError: (err) => toast.error(err.message),
        onSettled: () => setPendingKey(null),
      },
    );
  };

  const handleAttachDocker = (container: DockerContainerInfo) => {
    const key = `docker:${container.id}`;
    setPendingKey(key);
    createTarget.mutate(
      {
        nodeId: defaultNodeId,
        name: container.name || container.id.slice(0, 12),
        kind: "docker",
        defaultCwd: container.workdir || "/workspace",
        docker: {
          containerId: container.id,
          containerName: container.name,
          image: container.image,
          workdir: container.workdir,
        },
      },
      {
        onSuccess: (target) => {
          toast.success(`Attached ${target.name}`);
          onDone();
        },
        onError: (err) => toast.error(err.message),
        onSettled: () => setPendingKey(null),
      },
    );
  };

  const handleManualSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const host = manual.host.trim();
    if (!host) {
      toast.error("Host is required");
      return;
    }
    const cwd = manual.cwd.trim() || undefined;
    createTarget.mutate(
      {
        nodeId: defaultNodeId,
        name: manual.name.trim() || host,
        kind: "ssh",
        defaultCwd: cwd,
        ssh: {
          host,
          user: manual.user.trim() || undefined,
          port: Number(manual.port) || 22,
          identityFile: manual.identity.trim() || undefined,
          defaultCwd: cwd,
          controlMaster: true,
        },
      },
      {
        onSuccess: (target) => {
          toast.success(`Added ${target.name}`);
          onDone();
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleCopyDaemon = async () => {
    if (await copyText(daemonCmd)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    }
  };

  const setManualField =
    (field: keyof typeof manual) =>
    (e: React.ChangeEvent<HTMLInputElement>) =>
      setManual((prev) => ({ ...prev, [field]: e.target.value }));

  return (
    <>
      <DialogHeader className={cn("pb-3", PHONE_SHEET_HEADER)}>
        <div className="flex items-center gap-1.5">
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Back"
            onClick={onBack}
            className="-ml-1"
          >
            <ArrowLeft className="size-3.5" />
          </Button>
          <DialogTitle>Use your own devbox</DialogTitle>
        </div>
        <DialogDescription className="text-caption">
          Connect a machine over SSH or attach a running Docker container on
          this node.
        </DialogDescription>
      </DialogHeader>

      <div className={cn("flex min-w-0 flex-col", PHONE_SHEET_BODY, "max-sm:flex max-sm:overflow-hidden max-sm:pb-0")}>
      <Tabs
        value={tab}
        onValueChange={(v) => setTab(v as CustomTab)}
        className="shrink-0 gap-3"
      >
        <TabsList className="grid w-full grid-cols-3">
          <TabsTrigger value="ssh">
            <Server className="size-3.5" />
            <span>SSH hosts</span>
          </TabsTrigger>
          <TabsTrigger value="docker">
            <Container className="size-3.5" />
            <span>Docker</span>
          </TabsTrigger>
          <TabsTrigger value="manual">Manual</TabsTrigger>
        </TabsList>
      </Tabs>

      {/* Fixed-height body so switching tabs never shifts the dialog; fills the sheet on phones. */}
      <div className="mt-3 flex h-[288px] flex-col max-sm:h-auto max-sm:min-h-0 max-sm:flex-1 max-sm:pb-3">
        {tab === "ssh" && (
          <div className="flex min-h-0 flex-1 flex-col gap-2">
            <div className="flex items-center gap-2">
              <div className="flex h-8 flex-1 items-center gap-2 rounded-md border border-border-2 bg-field-bg px-2.5 focus-within:border-ring">
                <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
                <input
                  value={hostFilter}
                  onChange={(e) => setHostFilter(e.target.value)}
                  placeholder="Filter hosts from ~/.ssh/config"
                  className="w-full bg-transparent text-caption text-foreground outline-none placeholder:text-muted-foreground-2 max-sm:text-[16px]"
                />
              </div>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label="Rescan ~/.ssh/config"
                onClick={() => void sshHostsQuery.refetch()}
              >
                <RefreshCw
                  className={cn(
                    "size-3.5",
                    sshHostsQuery.isFetching && "animate-spin",
                  )}
                />
              </Button>
            </div>
            <ListFrame
              loading={sshHostsQuery.isLoading}
              loadingText="Reading ~/.ssh/config…"
              empty={filteredHosts.length === 0}
              emptyContent={
                <>
                  <span>
                    {sshHosts.length === 0
                      ? "No hosts found in ~/.ssh/config."
                      : "No hosts match."}
                  </span>
                  <button
                    type="button"
                    onClick={() => setTab("manual")}
                    className="cursor-pointer text-foreground underline-offset-4 hover:underline"
                  >
                    Add one manually
                  </button>
                </>
              }
            >
              {filteredHosts.map((host) => {
                const added = addedSshAliases.has(host.alias);
                const key = `ssh:${host.alias}`;
                return (
                  <PickRow
                    key={`${host.alias}-${host.hostName}`}
                    icon={<Server className="size-3.5" />}
                    title={host.alias}
                    subtitle={`${host.user ? `${host.user}@` : ""}${host.hostName}${
                      host.port && host.port !== 22 ? `:${host.port}` : ""
                    }${host.proxyJump ? ` via ${host.proxyJump}` : ""}`}
                    added={added}
                    pending={pendingKey === key}
                    disabled={createTarget.isPending}
                    actionLabel="Add"
                    onAction={() => handleImportSshHost(host)}
                  />
                );
              })}
            </ListFrame>
          </div>
        )}

        {tab === "docker" && (
          <div className="flex min-h-0 flex-1 flex-col gap-2">
            <div className="flex h-8 items-center justify-between">
              <span className="text-caption text-muted-foreground-2">
                Containers on this node
              </span>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label="Refresh containers"
                onClick={() => void dockerQuery.refetch()}
              >
                <RefreshCw
                  className={cn(
                    "size-3.5",
                    dockerQuery.isFetching && "animate-spin",
                  )}
                />
              </Button>
            </div>
            <ListFrame
              loading={dockerQuery.isLoading}
              loadingText="Asking Docker for containers…"
              empty={containers.length === 0}
              emptyContent={
                <span>
                  No containers found. Make sure Docker is running on this node.
                </span>
              }
            >
              {containers.map((c) => {
                const added =
                  addedContainers.has(c.id) || addedContainers.has(c.name);
                return (
                  <PickRow
                    key={c.id}
                    icon={
                      <span className="relative flex">
                        <Container className="size-3.5" />
                        <span
                          className={cn(
                            "absolute -right-0.5 -bottom-0.5 size-1.5 rounded-full ring-2 ring-card",
                            c.state === "running"
                              ? "bg-success"
                              : "bg-muted-foreground-3",
                          )}
                        />
                      </span>
                    }
                    title={c.name || c.id.slice(0, 12)}
                    subtitle={`${c.image} · ${c.status}`}
                    added={added}
                    pending={pendingKey === `docker:${c.id}`}
                    disabled={createTarget.isPending}
                    actionLabel="Attach"
                    onAction={() => handleAttachDocker(c)}
                  />
                );
              })}
            </ListFrame>
          </div>
        )}

        {tab === "manual" && (
          <form
            id="manual-ssh-form"
            onSubmit={handleManualSubmit}
            className="flex flex-col gap-3 max-sm:-mx-1 max-sm:overflow-y-auto max-sm:px-1 max-sm:[&_input]:h-10 max-sm:[&_input]:text-[16px]"
          >
            <div className="grid grid-cols-[1fr_88px] gap-2.5 sm:grid-cols-[1fr_120px_88px]">
              <Field label="Host" htmlFor="m-host" className="max-sm:col-span-2">
                <Input
                  id="m-host"
                  value={manual.host}
                  onChange={setManualField("host")}
                  placeholder="devbox.example.com"
                  className="font-mono text-caption"
                  autoFocus
                />
              </Field>
              <Field label="User" htmlFor="m-user">
                <Input
                  id="m-user"
                  value={manual.user}
                  onChange={setManualField("user")}
                  placeholder="ubuntu"
                  className="font-mono text-caption"
                />
              </Field>
              <Field label="Port" htmlFor="m-port">
                <Input
                  id="m-port"
                  inputMode="numeric"
                  value={manual.port}
                  onChange={setManualField("port")}
                  className="font-mono text-caption"
                />
              </Field>
            </div>
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <Field label="Name" htmlFor="m-name">
                <Input
                  id="m-name"
                  value={manual.name}
                  onChange={setManualField("name")}
                  placeholder="gpu-devbox"
                />
              </Field>
              <Field label="Identity file" htmlFor="m-identity">
                <Input
                  id="m-identity"
                  value={manual.identity}
                  onChange={setManualField("identity")}
                  placeholder="~/.ssh/id_ed25519"
                  className="font-mono text-caption"
                />
              </Field>
            </div>
            <Field label="Default folder" htmlFor="m-cwd">
              <Input
                id="m-cwd"
                value={manual.cwd}
                onChange={setManualField("cwd")}
                placeholder="~/dev"
                className="font-mono text-caption"
              />
            </Field>
            <p className="text-micro text-muted-foreground-2">
              Uses your local SSH agent and keys. Connections are multiplexed
              with ControlMaster.
            </p>
          </form>
        )}
      </div>
      </div>

      <DialogFooter className={cn("mt-4 items-center sm:justify-between", PHONE_SHEET_FOOTER)}>
        <button
          type="button"
          onClick={() => void handleCopyDaemon()}
          title="Copy daemon command"
          className="group inline-flex max-w-full min-w-0 cursor-pointer items-center gap-1.5 text-left text-micro text-muted-foreground-2 transition-colors hover:text-foreground"
        >
          <span className="shrink-0">Another machine? Run</span>
          <code className="min-w-0 truncate rounded bg-secondary px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground-1 group-hover:text-foreground">
            {daemonCmd}
          </code>
          {copied ? (
            <Check className="size-3 shrink-0" />
          ) : (
            <Copy className="size-3 shrink-0" />
          )}
        </button>
        <div className="flex shrink-0 items-center gap-2 max-sm:w-full">
          <Button type="button" variant="ghost" size="sm" onClick={onDone} className="max-sm:h-10 max-sm:flex-1">
            Cancel
          </Button>
          {tab === "manual" && (
            <Button
              type="submit"
              size="sm"
              form="manual-ssh-form"
              className="max-sm:h-10 max-sm:flex-[2]"
              disabled={createTarget.isPending || !manual.host.trim()}
            >
              {createTarget.isPending ? "Connecting…" : "Add devbox"}
            </Button>
          )}
        </div>
      </DialogFooter>
    </>
  );
}

function Field({
  label,
  htmlFor,
  className,
  children,
}: {
  label: string;
  htmlFor: string;
  className?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className={cn("flex min-w-0 flex-col gap-1.5", className)}>
      <Label htmlFor={htmlFor} className="text-caption text-muted-foreground-1">
        {label}
      </Label>
      {children}
    </div>
  );
}

function ListFrame({
  loading,
  loadingText,
  empty,
  emptyContent,
  children,
}: {
  loading: boolean;
  loadingText: string;
  empty: boolean;
  emptyContent: React.ReactNode;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="min-h-0 flex-1 overflow-y-auto rounded-lg border border-border-1 bg-card">
      {loading ? (
        <div className="flex h-full items-center justify-center text-caption text-muted-foreground-2">
          {loadingText}
        </div>
      ) : empty ? (
        <div className="flex h-full flex-col items-center justify-center gap-1 px-6 text-center text-caption text-muted-foreground-2">
          {emptyContent}
        </div>
      ) : (
        <div className="divide-y divide-border-1">{children}</div>
      )}
    </div>
  );
}

function PickRow({
  icon,
  title,
  subtitle,
  added,
  pending,
  disabled,
  actionLabel,
  onAction,
}: {
  icon: React.ReactNode;
  title: string;
  subtitle: string;
  added: boolean;
  pending: boolean;
  disabled: boolean;
  actionLabel: string;
  onAction: () => void;
}): React.JSX.Element {
  return (
    <div className="flex items-center gap-3 px-3 py-2 max-sm:min-h-14">
      <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-section text-muted-foreground-1">
        {icon}
      </span>
      <div className="min-w-0 flex-1">
        <div className="truncate text-label font-medium text-foreground">
          {title}
        </div>
        <div className="truncate font-mono text-micro text-muted-foreground-2">
          {subtitle}
        </div>
      </div>
      {added ? (
        <span className="inline-flex shrink-0 items-center gap-1 text-caption text-muted-foreground-2">
          <Check className="size-3" />
          Added
        </span>
      ) : (
        <Button
          type="button"
          size="xs"
          variant="outline"
          disabled={disabled}
          onClick={onAction}
        >
          {pending ? "Adding…" : actionLabel}
        </Button>
      )}
    </div>
  );
}
