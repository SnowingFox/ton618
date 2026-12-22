import * as React from "react";
import { MoreHorizontal, RefreshCw, Unlink } from "lucide-react";
import { useDisconnectGitHubAccount, type GitHubIntegration } from "@ton618/core";
import {
  Button,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  GitHubLogo,
  SettingsCard,
  SettingsSection,
  toast,
} from "@ton618/ui";
import { DisconnectDialog } from "./disconnect-dialog";
import { IntegrationStatusPill } from "./integration-row";
import { useOpenGitHub } from "./use-open-github";

/** "Your account": who agents working for this person are on GitHub. */
export function GitHubAccountSection({ data }: { data: GitHubIntegration }): React.JSX.Element {
  const { open, pending, intent } = useOpenGitHub();
  const disconnect = useDisconnectGitHubAccount();
  const [confirming, setConfirming] = React.useState(false);
  const account = data.account;
  const stale = Boolean(account && !account.connected);
  const connecting = pending && intent === "connect";
  return (
    <SettingsSection title="Your account" description="Clone, push, and open pull requests as you">
      <SettingsCard>
        <div className="flex min-h-16 items-center gap-3 px-4 py-3" data-slot="github-account">
          {account?.avatarUrl ? (
            <img src={account.avatarUrl} alt="" className="size-8 shrink-0 rounded-full border-[0.5px] border-border-1" />
          ) : (
            <span className="flex size-8 shrink-0 items-center justify-center rounded-full border-[0.5px] border-border-1 bg-section">
              <GitHubLogo className="size-4 text-muted-foreground-2" />
            </span>
          )}
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="truncate text-label font-medium text-foreground">
              {account ? "Personal GitHub account" : "Not connected"}
            </span>
            <span className="text-caption text-muted-foreground-2">
              {!account
                ? "Connect it so agents can use your private repositories. Public ones clone without it."
                : stale
                  ? `@${account.login} · The connection expired or was revoked on GitHub`
                  : `@${account.login}`}
            </span>
          </div>
          {account && (
            <IntegrationStatusPill status={stale ? "needs_reconnect" : "connected"} className="max-sm:hidden" />
          )}
          {(!account || stale) && (
            <Button size="xs" variant="primary" disabled={pending} onClick={() => open({ intent: "connect" })}>
              {connecting && <DotGridLoader size={12} label="Opening GitHub" />}
              <span>{account ? "Reconnect" : "Connect GitHub"}</span>
            </Button>
          )}
          {account && (
            <DropdownMenu>
              <DropdownMenuTrigger
                render={<Button type="button" variant="ghost" size="icon-xs" aria-label="Account actions" />}
              >
                <MoreHorizontal className="size-3.5 text-muted-foreground-2" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-52">
                <DropdownMenuItem onClick={() => open({ intent: "connect" })}>
                  <RefreshCw className="size-3.5 text-muted-foreground-2" />
                  <span>{stale ? "Reconnect" : "Use another account"}</span>
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem variant="destructive" onClick={() => setConfirming(true)}>
                  <Unlink className="size-3.5" />
                  <span>Disconnect</span>
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      </SettingsCard>
      <DisconnectDialog
        open={confirming}
        onOpenChange={setConfirming}
        title="Disconnect GitHub?"
        description="Agents, automations and your captains stop using your private repositories right away, including runs that are going on now. The app stays installed on GitHub."
        pending={disconnect.isPending}
        onConfirm={() =>
          disconnect.mutate(undefined, {
            onSuccess: () => {
              setConfirming(false);
              toast.success("GitHub disconnected");
            },
            onError: (e) => toast.error(e.message),
          })
        }
      />
    </SettingsSection>
  );
}
