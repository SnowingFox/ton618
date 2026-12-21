import * as React from "react";
import { Link2, X } from "lucide-react";
import {
  useCreateWorkspaceInviteLink,
  useRevokeWorkspaceInviteLink,
  useWorkspaceInviteLinks,
  type WorkspaceInviteLink,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  IconTile,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsSection,
  Skeleton,
  copyText,
  toast,
} from "@ton618/ui";
import { CopyButton } from "./connectors/lark-qr-setup";
import {
  INVITE_LINK_EXPIRY_OPTIONS,
  INVITE_LINK_USES_OPTIONS,
  inviteLinkMeta,
  maskInviteLinkUrl,
} from "./invite-links-model";

/**
 * Settings → Workspace & Members → Invite link (TON-197). Admins create a link (role, expiry,
 * optional max uses), copy it, and revoke it; the list shows live links with uses and expiry.
 * Whoever opens a link signs in and decides on the invite page.
 */
export function WorkspaceInviteLinks({
  workspaceId,
}: {
  workspaceId: string | undefined;
}): React.JSX.Element {
  const linksQuery = useWorkspaceInviteLinks(workspaceId);
  const createLink = useCreateWorkspaceInviteLink();
  const revokeLink = useRevokeWorkspaceInviteLink();
  const [role, setRole] = React.useState<"member" | "admin">("member");
  const [days, setDays] = React.useState("7");
  const [uses, setUses] = React.useState("0");
  const [revokingId, setRevokingId] = React.useState<string | null>(null);

  const links = linksQuery.data ?? [];

  const onCreate = (e: React.FormEvent) => {
    e.preventDefault();
    if (!workspaceId) return;
    createLink.mutate(
      {
        workspaceId,
        input: { role, expiresInDays: Number(days), maxUses: Number(uses) || undefined },
      },
      {
        onSuccess: (link) => {
          if (!link.url) {
            toast.success("Invite link created");
            return;
          }
          void copyText(link.url).then((ok) =>
            ok ? toast.success("Invite link created and copied") : toast.success("Invite link created"),
          );
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const onRevoke = (link: WorkspaceInviteLink) => {
    if (!workspaceId) return;
    setRevokingId(link.id);
    revokeLink.mutate(
      { workspaceId, linkId: link.id },
      {
        onSuccess: () => toast.success("Invite link revoked"),
        onError: (err) => toast.error(err.message),
        onSettled: () => setRevokingId(null),
      },
    );
  };

  return (
    <SettingsSection
      title="Invite link"
      description="Anyone with the link can sign in and request access."
    >
      <SettingsCard>
        <form
          onSubmit={onCreate}
          className="grid grid-cols-2 items-end gap-2 px-4 py-3.5 sm:flex sm:flex-wrap"
          aria-label="Create an invite link"
        >
          <Field id="ws-link-role" label="Role">
            <Select value={role} onValueChange={(v) => (v === "member" || v === "admin") && setRole(v)}>
              <SelectTrigger size="sm" id="ws-link-role" className="w-full capitalize sm:w-28">
                <SelectValue>{role}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="member">Member</SelectItem>
                <SelectItem value="admin">Admin</SelectItem>
              </SelectContent>
            </Select>
          </Field>
          <Field id="ws-link-expiry" label="Expires after">
            <Select value={days} onValueChange={(v) => typeof v === "string" && setDays(v)}>
              <SelectTrigger size="sm" id="ws-link-expiry" className="w-full sm:w-28">
                <SelectValue>{INVITE_LINK_EXPIRY_OPTIONS.find((o) => o.value === days)?.label}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                {INVITE_LINK_EXPIRY_OPTIONS.map((o) => (
                  <SelectItem key={o.value} value={o.value}>
                    {o.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <Field id="ws-link-uses" label="Uses">
            <Select value={uses} onValueChange={(v) => typeof v === "string" && setUses(v)}>
              <SelectTrigger size="sm" id="ws-link-uses" className="w-full sm:w-28">
                <SelectValue>{INVITE_LINK_USES_OPTIONS.find((o) => o.value === uses)?.label}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                {INVITE_LINK_USES_OPTIONS.map((o) => (
                  <SelectItem key={o.value} value={o.value}>
                    {o.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <Button
            type="submit"
            size="sm"
            variant="plate"
            className="sm:ml-auto"
            disabled={createLink.isPending || !workspaceId}
          >
            {createLink.isPending ? (
              <DotGridLoader size={12} label="Creating link" />
            ) : (
              <Link2 className="size-3.5" />
            )}
            <span>Create link</span>
          </Button>
        </form>

        {linksQuery.isLoading ? (
          <LinkRowSkeleton />
        ) : linksQuery.isError ? (
          <div className="px-4 py-6 text-caption text-destructive">
            {linksQuery.error?.message || "Could not load invite links."}
          </div>
        ) : links.length === 0 ? (
          <div className="px-4 py-4 text-center text-caption text-muted-foreground-2">
            No active invite links.
          </div>
        ) : (
          links.map((link) => (
            <div
              key={link.id}
              data-slot="invite-link-row"
              className="flex flex-col gap-2 px-4 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-3"
            >
              <div className="flex min-w-0 flex-1 items-center gap-3">
                <IconTile className="rounded-full text-muted-foreground-1">
                  <Link2 className="size-3.5" />
                </IconTile>
                <div className="flex min-w-0 flex-col gap-0.5">
                  <span className="truncate font-mono text-caption text-foreground">
                    {link.url ? maskInviteLinkUrl(link.url) : "Link hidden"}
                  </span>
                  <span className="truncate text-micro text-muted-foreground-2 tabular-nums">
                    {inviteLinkMeta(link)}
                  </span>
                </div>
              </div>
              <div className="-mr-1.5 flex shrink-0 items-center justify-end gap-1">
                {link.url && <CopyButton text={link.url} label="Copy" />}
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  disabled={revokingId === link.id}
                  onClick={() => onRevoke(link)}
                  aria-label="Revoke invite link"
                >
                  <X className="size-3.5" />
                  <span>Revoke</span>
                </Button>
              </div>
            </div>
          ))
        )}
      </SettingsCard>
    </SettingsSection>
  );
}

function Field({
  id,
  label,
  children,
}: {
  id: string;
  label: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id} className="text-micro text-muted-foreground-2">
        {label}
      </Label>
      {children}
    </div>
  );
}

function LinkRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-center justify-between gap-4 px-4 py-3" aria-hidden="true">
      <div className="flex items-center gap-3">
        <Skeleton className="size-8 rounded-full" />
        <div className="flex flex-col gap-1.5">
          <Skeleton className="h-3.5 w-52 rounded-[3px]" />
          <Skeleton className="h-3 w-40 rounded-[3px]" />
        </div>
      </div>
      <Skeleton className="h-6 w-32 rounded-md" />
    </div>
  );
}
