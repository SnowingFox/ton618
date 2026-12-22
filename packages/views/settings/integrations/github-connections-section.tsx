import type * as React from "react";
import { ExternalLink, MoreHorizontal, Plus, RefreshCw } from "lucide-react";
import {
  usePlatform,
  type GitHubInstallRequest,
  type GitHubIntegration,
  type GitHubIntegrationInstallation,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  SettingsCard,
  SettingsSection,
  cn,
} from "@ton618/ui";
import {
  accountKind,
  installationNote,
  openInstallRequests,
  sortIntegrationInstallations,
} from "./integrations-model";
import { useOpenGitHub } from "./use-open-github";

/** "Connections": where the app is installed, as this person's own GitHub account sees it. */
export function GitHubConnectionsSection({
  data,
  syncing,
  onSync,
}: {
  data: GitHubIntegration;
  syncing: boolean;
  onSync: () => void;
}): React.JSX.Element {
  const { open, pending, intent } = useOpenGitHub();
  const connected = Boolean(data.account?.connected);
  const installations = sortIntegrationInstallations(data.installations);
  const requests = openInstallRequests(data.installRequests, data.installations);
  const installing = pending && intent === "install";
  const some = installations.length + requests.length > 0;
  const install = (label: string, variant: "ghost" | "outline") => (
    <Button size="xs" variant={variant} disabled={pending} onClick={() => open({ intent: "install" })}>
      {installing ? <DotGridLoader size={12} label="Opening GitHub" /> : <Plus className="size-3.5" />}
      <span>{label}</span>
    </Button>
  );
  return (
    <SettingsSection
      title="Connections"
      description="Where the ton618 GitHub App is installed for you"
      action={connected && some ? install("Install on another account", "ghost") : undefined}
    >
      <SettingsCard>
        {!connected ? (
          <EmptyRow text="Connect your account to see where the app is installed." />
        ) : data.installationsError ? (
          <EmptyRow
            text={data.installationsError}
            action={
              <Button size="xs" variant="outline" disabled={syncing} onClick={onSync}>
                <RefreshCw className="size-3.5" />
                <span className={syncing ? "ton-shimmer" : undefined}>Try again</span>
              </Button>
            }
          />
        ) : !some ? (
          <EmptyRow
            text="Not installed on any of your accounts yet. You choose the repositories on GitHub."
            action={install("Install on GitHub", "outline")}
          />
        ) : (
          <>
            <div className="flex h-8 items-center gap-3 bg-section px-4 text-micro text-muted-foreground-2">
              <span className="flex-1">Account</span>
              <span className="w-20 text-right">Repositories</span>
              <span className="w-[var(--button-height-xs)]" />
            </div>
            {installations.map((inst) => (
              <InstallationRow key={inst.id} inst={inst} syncing={syncing} onSync={onSync} />
            ))}
            {requests.map((request) => (
              <RequestRow key={request.accountId} request={request} />
            ))}
          </>
        )}
      </SettingsCard>
    </SettingsSection>
  );
}

function EmptyRow({ text, action }: { text: string; action?: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex min-h-14 items-center justify-between gap-3 px-4 py-2.5">
      <span className="min-w-0 text-caption text-muted-foreground-2">{text}</span>
      {action}
    </div>
  );
}

function AccountAvatar({ src, org, dim }: { src?: string; org: boolean; dim?: boolean }): React.JSX.Element {
  const cls = cn("size-8 shrink-0 border-[0.5px] border-border-1", org ? "rounded-md" : "rounded-full", dim && "opacity-50 grayscale");
  return src ? <img src={src} alt="" className={cls} /> : <span className={cn(cls, "bg-section")} />;
}

function InstallationRow({
  inst,
  syncing,
  onSync,
}: {
  inst: GitHubIntegrationInstallation;
  syncing: boolean;
  onSync: () => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const note = installationNote(inst);
  const manage = () => void platform.openExternal(inst.manageUrl);
  return (
    <div className="flex min-h-14 items-center gap-3 px-4 py-2.5" data-slot="github-installation">
      <AccountAvatar src={inst.avatarUrl} org={inst.accountType === "Organization"} dim={inst.suspended} />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label font-medium text-foreground">{inst.account}</span>
        <span className="text-caption text-muted-foreground-2">{note || accountKind(inst.accountType)}</span>
      </div>
      {note ? (
        <Button size="xs" variant="outline" onClick={manage}>
          <span>Review on GitHub</span>
        </Button>
      ) : (
        <span className="w-20 shrink-0 text-right text-caption text-muted-foreground-1 tabular-nums">
          {inst.repositoryCount.toLocaleString("en-US")}
        </span>
      )}
      <DropdownMenu>
        <DropdownMenuTrigger
          render={<Button type="button" variant="ghost" size="icon-xs" aria-label={`Actions for ${inst.account}`} />}
        >
          <MoreHorizontal className="size-3.5 text-muted-foreground-2" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-52">
          <DropdownMenuItem onClick={manage}>
            <ExternalLink className="size-3.5 text-muted-foreground-2" />
            <span>Manage on GitHub</span>
          </DropdownMenuItem>
          <DropdownMenuItem disabled={syncing} onClick={onSync}>
            <RefreshCw className="size-3.5 text-muted-foreground-2" />
            <span>Refresh</span>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  );
}

function RequestRow({ request }: { request: GitHubInstallRequest }): React.JSX.Element {
  return (
    <div className="flex min-h-14 items-center gap-3 px-4 py-2.5" data-slot="github-install-request">
      <AccountAvatar
        src={request.accountId > 0 ? `https://avatars.githubusercontent.com/u/${request.accountId}?v=4` : undefined}
        org={request.accountType === "Organization"}
        dim
      />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label font-medium text-foreground">{request.account}</span>
        <span className="text-caption text-muted-foreground-2">
          Install requested. Waiting for an owner of {request.account} to approve it on GitHub.
        </span>
      </div>
    </div>
  );
}
