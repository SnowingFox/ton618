import * as React from "react";
import { CheckCircle2, GitBranch, MoreHorizontal, Plus, RefreshCw, Unlink } from "lucide-react";
import {
  useDeleteGitHostToken,
  useGitHostTokens,
  useTestGitHostToken,
  useUpdateGitHostToken,
  type GitHostToken,
} from "@ton618/core";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  SettingsCard,
  SettingsSection,
  Skeleton,
  Switch,
  toast,
} from "@ton618/ui";
import { DisconnectDialog } from "./disconnect-dialog";
import { tokenExpiry, tokenReach } from "./git-host-model";
import { GitHostTokenDialog } from "./git-host-token-form";
import { IntegrationIconTile, IntegrationStatusPill } from "./integration-row";

/** Settings → Account → Integrations → GitLab: the person's own token per host. */
export function GitLabIntegrationPage(): React.JSX.Element {
  const query = useGitHostTokens();
  const [dialog, setDialog] = React.useState<{ open: boolean; replacing?: GitHostToken }>({ open: false });
  const tokens = query.data ?? [];
  return (
    <div className="flex flex-col gap-6">
      <div className="flex items-center gap-3">
        <IntegrationIconTile>
          <GitBranch />
        </IntegrationIconTile>
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <h2 className="text-title-sm font-medium tracking-[-0.01em] text-foreground">GitLab</h2>
          <p className="text-caption text-muted-foreground-2">GitLab.com and self-hosted, with your own token</p>
        </div>
      </div>

      <SettingsSection
        title="Your accounts"
        description="Clone, push, and open merge requests as you"
        action={
          tokens.length > 0 ? (
            <Button size="xs" variant="ghost" onClick={() => setDialog({ open: true })}>
              <Plus className="size-3.5" />
              <span>Connect another host</span>
            </Button>
          ) : undefined
        }
      >
        {query.isLoading ? (
          <SettingsCard>
            <div className="flex min-h-16 items-center gap-3 px-4 py-3" aria-hidden="true">
              <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                <Skeleton className="h-3.5 w-32 rounded-[3px]" />
                <Skeleton className="h-3 w-56 max-w-full rounded-[3px]" />
              </div>
              <Skeleton className="h-6 w-[92px] rounded-full" />
            </div>
          </SettingsCard>
        ) : query.isError ? (
          <SettingsCard>
            <div className="px-4 py-4 text-caption text-destructive">
              {query.error?.message ?? "Couldn't load your accounts."}
            </div>
          </SettingsCard>
        ) : tokens.length === 0 ? (
          <SettingsCard>
            <div className="flex min-h-16 items-center justify-between gap-3 px-4 py-3">
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="text-label font-medium text-foreground">Not connected</span>
                <span className="text-caption text-muted-foreground-2">
                  Connect it so agents can use your private repositories. Public ones clone without it.
                </span>
              </div>
              <Button size="xs" variant="primary" onClick={() => setDialog({ open: true })}>
                Connect GitLab
              </Button>
            </div>
          </SettingsCard>
        ) : (
          tokens.map((token) => (
            <HostCard key={token.id} token={token} onReplace={() => setDialog({ open: true, replacing: token })} />
          ))
        )}
      </SettingsSection>
      <GitHostTokenDialog
        open={dialog.open}
        onOpenChange={(open) => setDialog((d) => ({ ...d, open }))}
        replacing={dialog.replacing}
      />
    </div>
  );
}

function HostCard({ token, onReplace }: { token: GitHostToken; onReplace: () => void }): React.JSX.Element {
  const update = useUpdateGitHostToken();
  const test = useTestGitHostToken();
  const remove = useDeleteGitHostToken();
  const [confirming, setConfirming] = React.useState(false);
  const expiry = tokenExpiry(token.expiresAt);
  const expired = expiry.state === "expired";
  const facts = [token.accountLogin ? `@${token.accountLogin}` : "", expired ? "The token expired" : expiry.label]
    .filter(Boolean)
    .join(" · ");
  const reach = tokenReach(token);
  return (
    <SettingsCard data-slot="git-host">
      <div className="flex min-h-16 items-center gap-3 px-4 py-3">
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="truncate text-label font-medium text-foreground">{token.host}</span>
          <span className="text-caption text-muted-foreground-2">{facts || token.tokenHint || "Token saved"}</span>
        </div>
        <IntegrationStatusPill status={expired ? "needs_reconnect" : "connected"} className="max-sm:hidden" />
        {(expired || expiry.state === "soon") && (
          <Button size="xs" variant={expired ? "primary" : "outline"} onClick={onReplace}>
            Replace token
          </Button>
        )}
        <DropdownMenu>
          <DropdownMenuTrigger
            render={<Button type="button" variant="ghost" size="icon-xs" aria-label={`Actions for ${token.host}`} />}
          >
            <MoreHorizontal className="size-3.5 text-muted-foreground-2" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-48">
            <DropdownMenuItem
              disabled={test.isPending}
              onClick={() =>
                test.mutate(token.id, {
                  onSuccess: (res) => toast.success(res.message ?? `${token.host} accepts the token`),
                  onError: (e) => toast.error(e.message),
                })
              }
            >
              <CheckCircle2 className="size-3.5 text-muted-foreground-2" />
              <span>Check the token</span>
            </DropdownMenuItem>
            <DropdownMenuItem onClick={onReplace}>
              <RefreshCw className="size-3.5 text-muted-foreground-2" />
              <span>Replace token</span>
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem variant="destructive" onClick={() => setConfirming(true)}>
              <Unlink className="size-3.5" />
              <span>Disconnect</span>
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      {reach && (
        <div className="flex min-h-11 items-center justify-between gap-3 px-4 py-2.5 text-caption">
          <span className="shrink-0 text-muted-foreground-2">This token can</span>
          <span className="min-w-0 text-right text-foreground">{reach}</span>
        </div>
      )}
      <label className="flex min-h-11 cursor-pointer items-center justify-between gap-3 px-4 py-2.5">
        <span className="flex min-w-0 flex-col gap-0.5">
          <span className="text-caption text-foreground">Use in the cloud and on shared computers</span>
          <span className="text-micro text-muted-foreground-2">
            {token.allowSandbox
              ? "Agents there can use everything this token reaches"
              : "Only your own computers use it. Cloud threads can't open private repositories here"}
          </span>
        </span>
        <Switch
          size="sm"
          checked={Boolean(token.allowSandbox)}
          disabled={update.isPending}
          onCheckedChange={(allowSandbox) =>
            update.mutate({ id: token.id, allowSandbox }, { onError: (e) => toast.error(e.message) })
          }
        />
      </label>
      <DisconnectDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={`Disconnect ${token.host}?`}
        description="Agents, automations and your captains can't use your private repositories there any more. The token itself stays valid until you revoke it on the host."
        pending={remove.isPending}
        onConfirm={() =>
          remove.mutate(token.id, {
            onSuccess: () => {
              setConfirming(false);
              toast.success(`${token.host} disconnected`);
            },
            onError: (e) => toast.error(e.message),
          })
        }
      />
    </SettingsCard>
  );
}
