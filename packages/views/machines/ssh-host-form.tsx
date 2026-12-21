import * as React from "react";
import {
  useCreateSshHost,
  useSetSshHostKey,
  useTestSshHost,
  type PairedDevice,
  type SSHHostTest,
} from "@ton618/core";
import {
  Button,
  Collapse,
  Input,
  Label,
  SetupState,
  SetupStateAction,
  Textarea,
  cn,
  toast,
} from "@ton618/ui";

import { DeviceInvites } from "./device-access-controls";

type Access = PairedDevice["access"];

/** Largest key file read from disk (the server refuses more). */
const MAX_KEY_FILE_BYTES = 16 * 1024;

/**
 * Key-only SSH host form (TON-160). Host, port, user and a private key (pasted or from a file);
 * Test connects once and shows the host key fingerprint, Add pins that key and stores the
 * private key sealed on the server. Nothing is read from ~/.ssh/config or the ssh-agent.
 */
export function SshHostForm({
  access,
  onAdded,
  onCancel,
}: {
  access: Access;
  onAdded: (device: PairedDevice) => void;
  onCancel: () => void;
}): React.JSX.Element {
  const test = useTestSshHost();
  const create = useCreateSshHost();
  const [host, setHost] = React.useState("");
  const [port, setPort] = React.useState("22");
  const [user, setUser] = React.useState("");
  const [name, setName] = React.useState("");
  const key = useKeyInput();
  const [result, setResult] = React.useState<SSHHostTest | null>(null);

  // Any change to what was tested asks for a new test.
  const fingerprint = `${host}\u0000${port}\u0000${user}\u0000${key.value}\u0000${key.passphrase}`;
  const tested = React.useRef("");
  React.useEffect(() => {
    if (tested.current !== fingerprint) setResult(null);
  }, [fingerprint]);

  const portNum = Number(port) || 22;
  const ready = host.trim() !== "" && user.trim() !== "" && key.value.trim() !== "";
  const input = {
    name: name.trim() || undefined,
    host: host.trim(),
    port: portNum,
    user: user.trim(),
    privateKey: key.value,
    passphrase: key.passphrase || undefined,
    access,
    memberUserIds: React.useContext(DeviceInvites),
  };

  const runTest = () => {
    if (!ready) return;
    tested.current = fingerprint;
    test.mutate(input, {
      onSuccess: setResult,
      onError: (err) => setResult({ ok: false, error: err.message }),
    });
  };
  const add = () => {
    if (!result?.ok || !result.hostKey) return;
    create.mutate(
      { ...input, hostKey: result.hostKey },
      {
        onSuccess: (res) => {
          toast.success(`Added ${res.device.name}`);
          onAdded(res.device);
        },
        onError: (err) => {
          const body = (err as { details?: unknown }).details as SSHHostTest | undefined;
          setResult(body && typeof body === "object" && "ok" in body ? body : { ok: false, error: err.message });
        },
      },
    );
  };

  return (
    <form
      data-slot="ssh-host-form"
      className="flex min-w-0 flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        if (result?.ok) add();
        else runTest();
      }}
    >
      <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_72px] gap-2">
        <Field label="Host" htmlFor="ssh-host">
          <Input
            id="ssh-host"
            autoFocus
            autoComplete="off"
            spellCheck={false}
            placeholder="devbox.example.com"
            value={host}
            onChange={(e) => setHost(e.target.value)}
            className="font-mono text-caption max-sm:text-[16px]"
          />
        </Field>
        <Field label="Port" htmlFor="ssh-port">
          <Input
            id="ssh-port"
            inputMode="numeric"
            value={port}
            onChange={(e) => setPort(e.target.value.replace(/[^0-9]/g, "").slice(0, 5))}
            className="font-mono text-caption max-sm:text-[16px]"
          />
        </Field>
      </div>
      <div className="grid min-w-0 grid-cols-2 gap-2">
        <Field label="User" htmlFor="ssh-user">
          <Input
            id="ssh-user"
            autoComplete="off"
            spellCheck={false}
            placeholder="ubuntu"
            value={user}
            onChange={(e) => setUser(e.target.value)}
            className="font-mono text-caption max-sm:text-[16px]"
          />
        </Field>
        <Field label="Name" htmlFor="ssh-name">
          <Input
            id="ssh-name"
            autoComplete="off"
            placeholder={host.trim() || "Optional"}
            value={name}
            onChange={(e) => setName(e.target.value)}
            className="max-sm:text-[16px]"
          />
        </Field>
      </div>
      <KeyField keyInput={key} />

      <SshTestLine pending={test.isPending || create.isPending} adding={create.isPending} result={result} />

      <div className="flex min-w-0 items-center justify-end gap-2">
        <Button type="button" variant="ghost" size="sm" onClick={onCancel}>
          Back
        </Button>
        {result?.ok ? (
          <Button variant="plate" type="submit" size="sm" disabled={create.isPending}>
            {create.isPending ? "Adding…" : "Add"}
          </Button>
        ) : (
          <Button type="submit" size="sm" variant="outline" disabled={!ready || test.isPending}>
            {test.isPending ? "Testing…" : "Test connection"}
          </Button>
        )}
      </div>
    </form>
  );
}

/**
 * Add or replace an SSH host's key (a "Needs a key" row, or Replace key). The first call
 * shows the host key to confirm when none is pinned (or it changed); the second stores both.
 */
export function SshKeyForm({
  device,
  onDone,
  onCancel,
}: {
  device: PairedDevice;
  onDone: () => void;
  onCancel: () => void;
}): React.JSX.Element {
  const setKey = useSetSshHostKey();
  const key = useKeyInput();
  const [result, setResult] = React.useState<SSHHostTest | null>(null);
  const [confirmHostKey, setConfirmHostKey] = React.useState<string | undefined>(undefined);
  const ssh = device.ssh;

  React.useEffect(() => {
    setResult(null);
    setConfirmHostKey(undefined);
  }, [key.value, key.passphrase]);

  const submit = () => {
    if (!key.value.trim()) return;
    setKey.mutate(
      {
        nodeId: device.nodeId,
        privateKey: key.value,
        passphrase: key.passphrase || undefined,
        hostKey: confirmHostKey,
      },
      {
        onSuccess: () => {
          toast.success(`Key saved for ${device.name}`);
          onDone();
        },
        onError: (err) => {
          const body = (err as { details?: unknown }).details as SSHHostTest | undefined;
          if (body && typeof body === "object" && "ok" in body) {
            setResult(body);
            // The host answered with a key to confirm: the next submit pins it.
            if (body.hostKey && (body.error === "Confirm the host key" || body.error === "Host key changed")) {
              setConfirmHostKey(body.hostKey);
            }
            return;
          }
          setResult({ ok: false, error: err.message });
        },
      },
    );
  };

  const confirming = Boolean(confirmHostKey);
  return (
    <form
      data-slot="ssh-key-form"
      className="flex min-w-0 flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
    >
      {ssh ? (
        <span className="truncate font-mono text-micro text-muted-foreground-2">
          {ssh.user ? `${ssh.user}@` : ""}
          {ssh.host}
          {ssh.port && ssh.port !== 22 ? `:${ssh.port}` : ""}
        </span>
      ) : null}
      <KeyField keyInput={key} autoFocus />
      <SshTestLine
        pending={setKey.isPending}
        adding={setKey.isPending}
        result={
          confirming && result
            ? { ...result, ok: true, error: result.error === "Host key changed" ? "Host key changed" : undefined }
            : result
        }
        confirm={confirming}
      />
      <div className="flex min-w-0 items-center justify-end gap-2">
        <Button type="button" variant="ghost" size="sm" onClick={onCancel}>
          Cancel
        </Button>
        <Button variant="plate" type="submit" size="sm" disabled={!key.value.trim() || setKey.isPending}>
          {setKey.isPending ? "Checking…" : confirming ? "Trust and save" : "Save key"}
        </Button>
      </div>
    </form>
  );
}

interface KeyInput {
  value: string;
  setValue: (v: string) => void;
  passphrase: string;
  setPassphrase: (v: string) => void;
  needsPassphrase: boolean;
  fileName: string | null;
  setFileName: (v: string | null) => void;
}

function useKeyInput(): KeyInput {
  const [value, setValue] = React.useState("");
  const [passphrase, setPassphrase] = React.useState("");
  const [fileName, setFileName] = React.useState<string | null>(null);
  // An encrypted key shows a passphrase field; it is used once, the stored key has none.
  const needsPassphrase = /ENCRYPTED|aes\d+-c|bcrypt/.test(value.slice(0, 400)) || looksEncryptedOpenSSH(value);
  return { value, setValue, passphrase, setPassphrase, needsPassphrase, fileName, setFileName };
}

/** OpenSSH keys say "none" as their cipher when they have no passphrase. */
function looksEncryptedOpenSSH(pem: string): boolean {
  const m = /-----BEGIN OPENSSH PRIVATE KEY-----\s*([A-Za-z0-9+/=\s]+)-----END/.exec(pem);
  if (!m) return false;
  try {
    const head = atob(m[1].replace(/\s+/g, "").slice(0, 64));
    return !head.includes("none");
  } catch {
    return false;
  }
}

function KeyField({ keyInput, autoFocus }: { keyInput: KeyInput; autoFocus?: boolean }): React.JSX.Element {
  const fileRef = React.useRef<HTMLInputElement>(null);
  const loadFile = async (file: File | undefined) => {
    if (!file) return;
    if (file.size > MAX_KEY_FILE_BYTES) {
      toast.error("That file is too large to be a private key");
      return;
    }
    keyInput.setValue((await file.text()).trim());
    keyInput.setFileName(file.name);
  };
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex min-w-0 items-center justify-between gap-2">
        <Label htmlFor="ssh-key" className="text-caption text-muted-foreground-1">
          Private key
        </Label>
        <SetupStateAction
          className="text-micro font-normal text-muted-foreground-1"
          onClick={() => fileRef.current?.click()}
        >
          {keyInput.fileName ? keyInput.fileName : "Choose file"}
        </SetupStateAction>
        <Input
          ref={fileRef}
          type="file"
          className="hidden"
          onChange={(e) => {
            void loadFile(e.target.files?.[0]);
            e.target.value = "";
          }}
        />
      </div>
      <Textarea
        id="ssh-key"
        autoFocus={autoFocus}
        autoComplete="off"
        spellCheck={false}
        rows={3}
        placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
        value={keyInput.value}
        onChange={(e) => {
          keyInput.setValue(e.target.value);
          keyInput.setFileName(null);
        }}
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => {
          e.preventDefault();
          void loadFile(e.dataTransfer.files?.[0]);
        }}
        className="field-sizing-fixed h-[68px] resize-none font-mono text-[11px] leading-snug [-webkit-text-security:disc] focus:[-webkit-text-security:none] max-sm:text-[16px]"
      />
      <Collapse open={keyInput.needsPassphrase}>
        <Input
          type="password"
          aria-label="Key passphrase"
          placeholder="Passphrase (used once)"
          value={keyInput.passphrase}
          onChange={(e) => keyInput.setPassphrase(e.target.value)}
          className="mt-0.5 text-caption max-sm:text-[16px]"
        />
      </Collapse>
    </div>
  );
}

/** One quiet line under the form: idle hint, testing, the host key to trust, or the reason. */
function SshTestLine({
  pending,
  adding,
  result,
  confirm,
}: {
  pending: boolean;
  adding: boolean;
  result: SSHHostTest | null;
  confirm?: boolean;
}): React.JSX.Element {
  return (
    <div className="flex min-h-[34px] min-w-0 flex-col justify-center gap-0.5" aria-live="polite">
      {pending ? (
        <SetupState size="micro" live state="working" label={adding ? "Connecting" : "Testing"} />
      ) : result?.ok ? (
        <>
          <SetupState
            size="micro"
            state={confirm ? "found" : "connected"}
            label={confirm ? (result.error === "Host key changed" ? "Host key changed" : "New host key") : "Connected"}
            detail={confirm ? "check it, then trust it" : "trust this host key"}
          />
          <span
            data-slot="ssh-host-key"
            title={result.hostKeyFingerprint}
            className="truncate pl-[18px] font-mono text-[11px] text-muted-foreground-1"
          >
            {result.hostKeyFingerprint}
          </span>
        </>
      ) : result ? (
        <>
          <SetupState size="micro" state="error" label={result.error || "Couldn't connect"} />
          {result.hostKeyFingerprint ? (
            <span className="truncate pl-[18px] font-mono text-[11px] text-muted-foreground-2">
              {result.hostKeyFingerprint}
            </span>
          ) : null}
        </>
      ) : (
        <span className={cn("text-micro text-muted-foreground-2")}>
          The key is stored encrypted and never shown again.
        </span>
      )}
    </div>
  );
}

function Field({
  label,
  htmlFor,
  children,
}: {
  label: string;
  htmlFor: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <Label htmlFor={htmlFor} className="text-caption text-muted-foreground-1">
        {label}
      </Label>
      {children}
    </div>
  );
}
