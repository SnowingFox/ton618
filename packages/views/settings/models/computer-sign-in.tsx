import * as React from "react";
import {
  queryKeys, sameScope, useCore, usePlatform, useSubscriptionComputers, useWorkspaceStore,
  type ComputerProvider, type ComputerSignIn as SignIn, type SubscriptionComputer,
} from "@ton618/core";
import {
  Button, Pressable, ProviderLogo, Select, SelectContent, SelectItem, SelectTrigger,
  Sheet, SheetContent,
} from "@ton618/ui";
import { ComputerSignInPanel } from "./computer-sign-in-panel";
import { WebConnectionList } from "./web-sign-in";
import { connectionNotices } from "./connection-notices";

const labels = { chatgpt: "ChatGPT", grok: "Grok" };
const logos = { chatgpt: "openai", grok: "xai" };
const providers = Object.keys(labels) as ComputerProvider[];

export function computerRows(computers?: SubscriptionComputer[]) {
  return (computers ?? []).flatMap((device) => providers.filter((p) => device.connected[p]).map((provider) => ({ device, provider })));
}

function isThisComputer(device?: SubscriptionComputer) {
  return Boolean(device?.local && typeof window !== "undefined" &&
    ["localhost", "127.0.0.1", "[::1]"].includes(window.location.hostname));
}

export function ComputerSignIn({
  provider, initialId, onBack, onClose, children,
}: {
  provider: ComputerProvider;
  initialId?: string;
  onBack: () => void;
  onClose: () => void;
  children?: React.ReactNode;
}) {
  const { api, queryClient } = useCore();
  const platform = usePlatform();
  const devices = useSubscriptionComputers();
  const choices = (devices.data ?? []).filter((d) => provider !== "chatgpt" || d.embedded);
  const [selected, setSelected] = React.useState(initialId);
  const [allow, setAllow] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [signIn, setSignIn] = React.useState<SignIn>();
  const [error, setError] = React.useState("");
  const active = React.useRef<string | null>(null);
  const mounted = React.useRef(false);
  const current = React.useMemo(() => sameScope(), []);
  const device = selected ? choices.find((d) => d.id === selected) :
    choices.find((d) => d.connected[provider]) ?? choices.find((d) => d.online) ?? choices[0];
  const connected = Boolean(device?.connected[provider]);
  const remote = !isThisComputer(device);
  const name = remote ? device?.name ?? "Your computer" : "This computer";
  const refresh = React.useCallback(async () => {
    await Promise.all([queryKeys.modelConnections.all, queryKeys.models.all, queryKeys.providers.all, queryKeys.quotas.all]
      .map((queryKey) => queryClient.invalidateQueries({ queryKey })));
  }, [queryClient]);
  const cancel = React.useCallback(() => {
    if (active.current && current()) void api.cancelComputerSignIn(active.current).catch(() => {});
    active.current = null;
  }, [api, current]);
  React.useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; cancel(); };
  }, [cancel]);

  // Keep one-time codes and the authorization URL out of the persisted query cache.
  const session = signIn?.sessionId;
  React.useEffect(() => {
    if (!session) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      if (controller.signal.aborted || !current() || session !== active.current) return;
      try {
        const result = await api.computerSignIn(session!, controller.signal);
        if (controller.signal.aborted || !current() || session !== active.current) return;
        if (result.status === "pending") {
          setSignIn(result);
          timer = setTimeout(poll, 1400);
          return;
        }
        active.current = null;
        setSignIn(undefined);
        if (result.status === "connected") {
          connectionNotices(current).success(`${labels[provider]} connected`);
          await refresh();
        } else setError(result.message || "Sign-in ended. Try again.");
      } catch (e) {
        if (controller.signal.aborted || !current()) return;
        cancel();
        setSignIn(undefined);
        setError(e instanceof Error ? e.message : "Couldn’t check sign-in.");
      }
    }
    void poll();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [api, session, provider, cancel, current, refresh]);

  async function action(kind: "start" | "disconnect" | "background", background = allow) {
    if (!device || busy || !current()) return;
    setSelected(device.id);
    setError("");
    setBusy(true);
    try {
      const response = await api.computerAction({ provider, nodeId: device.id, background, remote, action: kind });
      if (!current()) return;
      if (response.status === "pending") {
        active.current = response.sessionId;
        if (!mounted.current) cancel();
        else setSignIn(response);
      } else {
        setAllow(false);
        await refresh();
      }
    } catch (e) {
      if (!current()) return;
      const message = e instanceof Error ? e.message : "Couldn’t change this connection.";
      // Removing a local sign-in can unmount Manage before the server
      // reports that the person still needs to revoke it at OpenAI.
      if (kind === "disconnect" && provider === "chatgpt" && (initialId || !mounted.current)) {
        connectionNotices(current).persistentError(message);
      } else if (mounted.current) {
        setError(message);
      }
      await refresh();
    } finally { setBusy(false); }
  }
  const unavailable = devices.isLoading ? "Checking your computers…" : devices.error ? devices.error.message :
    !device ? (provider === "chatgpt" ? "Open the locally hosted version of TON 618 on your computer to connect ChatGPT." :
      "Connect your own computer in Settings > Devices first.") : !device.online ? `${name} is offline. Bring it online to continue.` : "";
  const detail = provider === "grok" ? "Disconnecting signs this xAI account out of OpenCode." :
    "Codex usage counts toward your ChatGPT plan. Disconnecting revokes this sign-in with OpenAI.";
  return (
    <ComputerSignInPanel
      provider={provider} device={name} remote={remote && !!device} busy={busy} unavailable={!device ? unavailable : undefined} disabled={!device?.online}
      devicePicker={choices.length > 1 && device ? (
        <Select value={device.id} disabled={!!session || busy} onValueChange={(id) => {
          if (id) { setSelected(id); setError(""); setAllow(false); }
        }}>
          <SelectTrigger size="sm" aria-label="Computer" className="max-w-full border-0 bg-transparent px-0 text-[12px]">
            <span className="truncate">{name}</span>
          </SelectTrigger>
          <SelectContent>{choices.map((d) => <SelectItem key={d.id} value={d.id}>{d.name}{d.online ? "" : " · Offline"}</SelectItem>)}</SelectContent>
        </Select>
      ) : undefined}
      background={connected ? Boolean(device?.background) : allow}
      onBackground={(value) => connected ? void action("background", value) : setAllow(value)}
      pending={!!session} code={signIn?.code} url={signIn?.url}
      connected={connected ? `${labels[provider]} connected on ${device?.name}. ${detail}` : undefined}
      error={error || (device ? unavailable : undefined)}
      onAction={() => {
        if (signIn?.url) void platform.openExternal(signIn.url);
        else void action(connected ? "disconnect" : "start");
      }}
      onClose={onClose} onBack={onBack}
    >
      {!session && provider === "chatgpt" && <WebConnectionList provider="codex" compact />}
      {!session && children}
    </ComputerSignInPanel>
  );
}

type ComputerConnectionProps = { provider: ComputerProvider; device?: SubscriptionComputer };

export function ComputerConnection(props: ComputerConnectionProps) {
  // Onboarding can stay mounted through an account or workspace change.
  // Drop the sheet itself, including its prompt, poll and consent draft.
  const revision = useWorkspaceStore((state) => state.scopeRevision);
  return <ReaderComputerConnection key={revision} {...props} />;
}

function ReaderComputerConnection({ provider, device }: ComputerConnectionProps) {
  const [open, setOpen] = React.useState(false);
  const close = () => setOpen(false);
  return <>
    {device ? (
      <Pressable className="flex w-full items-center gap-3 px-3 py-3 text-left text-[13px] hover:bg-secondary/50" onClick={() => setOpen(true)}>
        <ProviderLogo provider={logos[provider]} size={18} mono />
        <span className="min-w-0 flex-1 truncate">{labels[provider]} <span className="text-[12px] text-muted-foreground-2">· {device.name}</span></span>
        <span className="text-[12px] text-muted-foreground-2">{device.online ? "Manage" : "Offline"}</span>
      </Pressable>
    ) : (
      <Button size="sm" variant="outline" onClick={() => setOpen(true)}>
        {provider === "grok" ? "Sign in with Grok" : "Sign in with ChatGPT"}
      </Button>
    )}
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetContent side="right" showCloseButton={false} initialFocus={false} className="flex h-full w-full flex-col gap-0 bg-card p-0 sm:max-w-[520px]">
        {open && <ComputerSignIn provider={provider} initialId={device?.id} onBack={close} onClose={close} />}
      </SheetContent>
    </Sheet>
  </>;
}
