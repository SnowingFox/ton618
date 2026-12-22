import * as React from "react";
import { ShieldAlert } from "lucide-react";
import {
  useDetectGitHost,
  useSaveGitHostToken,
  type GitHostToken,
  type GitHostTokenKind,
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
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Switch,
  toast,
} from "@ton618/ui";
import { blockedHost, detectTypedHost, looksLikeGitUrl } from "./git-host-model";

const HOST_KIND_LABELS: Record<"gitlab" | "git", string> = {
  gitlab: "GitLab",
  git: "Other HTTPS Git",
};

const TOKEN_KIND_LABELS: Record<GitHostTokenKind, string> = {
  pat: "Access token",
  oauth: "OAuth token",
};

/** Connects a host, or replaces the token of one that is already connected. */
export function GitHostTokenDialog({
  open,
  onOpenChange,
  replacing,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The connected host whose token is replaced; unset = a new host. */
  replacing?: GitHostToken;
}): React.JSX.Element {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{replacing ? `Replace the token for ${replacing.host}` : "Connect GitLab"}</DialogTitle>
          <DialogDescription>
            Create a token on the host with the api scope, or read_repository and write_repository to clone and push
            only. It is stored encrypted and never shown again.
          </DialogDescription>
        </DialogHeader>
        <GitHostTokenForm key={replacing?.id ?? "new"} replacing={replacing} onSaved={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

function Field({ label, htmlFor, children }: { label: React.ReactNode; htmlFor?: string; children: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <label htmlFor={htmlFor} className="text-micro font-medium text-muted-foreground-1">
        {label}
      </label>
      {children}
    </div>
  );
}

function GitHostTokenForm({ replacing, onSaved }: { replacing?: GitHostToken; onSaved: () => void }): React.JSX.Element {
  const saveToken = useSaveGitHostToken();
  const detectHost = useDetectGitHost();
  const [hostInput, setHostInput] = React.useState(replacing?.host ?? "gitlab.com");
  const [hostKind, setHostKind] = React.useState<"gitlab" | "git">(replacing?.hostKind === "git" ? "git" : "gitlab");
  const [tokenKind, setTokenKind] = React.useState<GitHostTokenKind>(replacing?.tokenKind === "oauth" ? "oauth" : "pat");
  const [token, setToken] = React.useState("");
  const [username, setUsername] = React.useState(replacing?.gitUsername ?? "");
  const [allowSandbox, setAllowSandbox] = React.useState(replacing?.allowSandbox ?? false);
  const [blocked, setBlocked] = React.useState<{ host: string; message: string; allowlistEligible: boolean } | null>(null);

  const typed = detectTypedHost(hostInput);
  const host = replacing?.host ?? typed?.host ?? hostInput.trim();
  const isGitHub = typed?.kind === "github";

  const failed = (err: Error) => {
    const why = blockedHost(err);
    if (why) setBlocked({ host, message: err.message, ...why });
    toast.error(err.message);
  };

  // Leaving the host field asks the server what runs there, so nobody has to know.
  const detect = () => {
    const raw = hostInput.trim();
    if (replacing || !raw || isGitHub || typed?.kind === "gitlab") return;
    detectHost.mutate(
      { repoUrl: looksLikeGitUrl(raw) ? raw : `https://${raw.replace(/\/+$/, "")}/group/repo.git`, probe: true },
      {
        onSuccess: (res) => {
          setBlocked(null);
          if (res.ref.hostKind === "gitlab" || res.ref.hostKind === "git") setHostKind(res.ref.hostKind);
        },
        onError: (err) => {
          const why = blockedHost(err);
          if (why) setBlocked({ host, message: err.message, ...why });
        },
      },
    );
  };

  const save = (e: React.FormEvent) => {
    e.preventDefault();
    setBlocked(null);
    saveToken.mutate(
      {
        host,
        hostKind,
        tokenKind,
        token: token.trim(),
        gitUsername: username.trim() || undefined,
        allowSandbox, // always explicit: off must never inherit a server default
        verify: hostKind === "gitlab",
      },
      {
        onSuccess: (res) => {
          const who = res.token.accountLogin ? ` as @${res.token.accountLogin}` : "";
          toast.success(`Connected ${res.token.host}${who}`);
          onSaved();
        },
        onError: failed,
      },
    );
  };

  return (
    <form onSubmit={save} className="flex flex-col gap-3">
      {!replacing && (
        <Field label="Host" htmlFor="git-host-input">
          <Input
            id="git-host-input"
            value={hostInput}
            onChange={(e) => {
              setHostInput(e.target.value);
              setBlocked(null);
              if (detectTypedHost(e.target.value)?.kind === "gitlab") setHostKind("gitlab");
            }}
            onBlur={detect}
            autoCapitalize="none"
            spellCheck={false}
            placeholder="gitlab.com or a repository address"
            className="text-caption max-md:text-[16px]"
          />
          {isGitHub && (
            <p className="text-micro text-muted-foreground-2">GitHub has its own page: Integrations → GitHub.</p>
          )}
        </Field>
      )}
      <Field label="Token" htmlFor="git-host-token">
        <Input
          id="git-host-token"
          type="password"
          autoComplete="new-password"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          placeholder="glpat-…"
          className="text-caption max-md:text-[16px]"
        />
      </Field>
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field label="Host type">
          <Select value={hostKind} onValueChange={(v) => (v === "gitlab" || v === "git") && setHostKind(v)}>
            <SelectTrigger className="w-full text-caption">
              <SelectValue>{HOST_KIND_LABELS[hostKind]}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="gitlab">{HOST_KIND_LABELS.gitlab}</SelectItem>
              <SelectItem value="git">{HOST_KIND_LABELS.git}</SelectItem>
            </SelectContent>
          </Select>
        </Field>
        <Field label="Token type">
          <Select value={tokenKind} onValueChange={(v) => (v === "pat" || v === "oauth") && setTokenKind(v)}>
            <SelectTrigger className="w-full text-caption">
              <SelectValue>{TOKEN_KIND_LABELS[tokenKind]}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="pat">{TOKEN_KIND_LABELS.pat}</SelectItem>
              <SelectItem value="oauth">{TOKEN_KIND_LABELS.oauth}</SelectItem>
            </SelectContent>
          </Select>
        </Field>
      </div>
      {hostKind === "git" && tokenKind === "pat" && (
        <Field label="Username (optional)" htmlFor="git-host-username">
          <Input
            id="git-host-username"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            autoCapitalize="none"
            placeholder="oauth2"
            className="text-caption max-md:text-[16px]"
          />
        </Field>
      )}
      <label className="flex cursor-pointer items-start gap-2.5 text-caption text-muted-foreground-1">
        <Switch size="sm" checked={allowSandbox} onCheckedChange={setAllowSandbox} className="mt-0.5" />
        <span className="flex min-w-0 flex-col gap-0.5">
          Use in the cloud and on shared computers
          <span className="text-micro text-muted-foreground-2">
            Off: only on your own computers. This token opens everything it can reach, not one repository.
          </span>
        </span>
      </label>
      {blocked && <BlockedHostNotice {...blocked} />}
      <DialogFooter>
        <Button type="submit" size="sm" variant="primary" disabled={saveToken.isPending || !host || !token.trim() || isGitHub}>
          <span className={saveToken.isPending ? "ton-shimmer" : undefined}>{replacing ? "Replace token" : "Connect"}</span>
        </Button>
      </DialogFooter>
    </form>
  );
}

function BlockedHostNotice({ host, message, allowlistEligible }: { host: string; message: string; allowlistEligible: boolean }): React.JSX.Element {
  return (
    <div
      role="alert"
      data-slot="git-host-blocked-notice"
      className="flex items-start gap-2 rounded-lg border-[0.5px] border-border-2 bg-section/45 px-3 py-2 text-micro text-muted-foreground-1"
    >
      <ShieldAlert className="mt-0.5 size-3.5 shrink-0 text-warning-fg" />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <span className="font-medium text-foreground">
          {allowlistEligible ? `${host} is on a private network` : `This server can't reach ${host}`}
        </span>
        <span className="break-words text-muted-foreground-2">
          {allowlistEligible ? (
            <>
              Ask the server's operator to allow it with{" "}
              <code className="rounded bg-secondary px-1 py-0.5 font-mono text-[11px] text-foreground">
                TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS={host}
              </code>
            </>
          ) : (
            message
          )}
        </span>
      </div>
    </div>
  );
}
