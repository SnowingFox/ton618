import * as React from "react";
import {
  Mail,
  Send,
  Trash2,
  X,
} from "lucide-react";
import {
  useAuthProviders,
  useCreateWorkspaceInvitation,
  useRemoveWorkspaceMember,
  useRevokeWorkspaceInvitation,
  useUpdateWorkspaceMember,
  useWorkspaceInvitations,
  useWorkspaceMembers,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  IconTile,
  Input,
  Label,
  Pill,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsSection,
  Skeleton,
  toast,
} from "@ton618/ui";
import { useSettingsWorkspace } from "./settings-workspace";
import { WorkspaceProfile } from "./workspace-profile";
import { WorkspaceInviteLinks } from "./workspace-invite-links";

function getInitials(name: string, email?: string): string {
  const src = name.trim() || email?.split("@")[0] || "U";
  const parts = src.split(/[\s._-]+/).filter(Boolean);
  if (parts.length >= 2) {
    return `${parts[0]![0] ?? ""}${parts[1]![0] ?? ""}`.toUpperCase();
  }
  return src.slice(0, 2).toUpperCase();
}

function formatDate(iso?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso.slice(0, 10);
  return d.toLocaleDateString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
  });
}

export function WorkspaceSettings(): React.JSX.Element {
  const { current: workspace, me, loading } = useSettingsWorkspace();
  const providers = useAuthProviders();
  const workspaceId = workspace?.id;
  const membersQuery = useWorkspaceMembers(workspaceId);
  const invitationsQuery = useWorkspaceInvitations(workspaceId);

  const updateMember = useUpdateWorkspaceMember();
  const removeMember = useRemoveWorkspaceMember();
  const createInvitation = useCreateWorkspaceInvitation();
  const revokeInvitation = useRevokeWorkspaceInvitation();

  const effectiveRole = workspace?.role ?? (me?.workspaceId === workspaceId ? me?.role : undefined);
  const canAdmin =
    me?.kind === "local_owner" ||
    effectiveRole === "owner" ||
    effectiveRole === "admin";
  const canManageOwners =
    me?.kind === "local_owner" || effectiveRole === "owner";

  const [confirmRemoveUserId, setConfirmRemoveUserId] = React.useState<string | null>(
    null,
  );
  const [inviteEmail, setInviteEmail] = React.useState("");
  const [inviteRole, setInviteRole] = React.useState<"member" | "admin">("member");

  const members = membersQuery.data ?? [];
  const invitations = invitationsQuery.data ?? [];
  const ownerCount = React.useMemo(
    () => members.filter((m) => m.role === "owner").length,
    [members],
  );

  const handleSendInvite = (e: React.FormEvent) => {
    e.preventDefault();
    const email = inviteEmail.trim();
    if (!workspaceId || !canAdmin || !email) return;
    createInvitation.mutate(
      { workspaceId, input: { email, role: inviteRole } },
      {
        onSuccess: (inv) => {
          toast.success(
            inviteEmails
              ? `Invitation sent to ${inv.email}`
              : `Invited ${inv.email}. They'll see it when they sign in with that address.`,
          );
          setInviteEmail("");
          setInviteRole("member");
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  // Email invitations reach the person only when this server sends mail (TON-197); without
  // it they still work, the person finds the invitation when they sign in with that address.
  const inviteEmails = providers.data?.inviteEmails ?? false;

  if (!workspace && !loading) {
    return (
      <p role="alert" className="text-caption text-muted-foreground-1">
        Couldn’t load this workspace. Choose a workspace from the menu above.
      </p>
    );
  }

  return (
    <div className="flex flex-col gap-6">
      <WorkspaceProfile workspace={workspace} canAdmin={canAdmin} />

      <SettingsSection title="Members" count={membersQuery.data?.length}>
        <SettingsCard>
          {loading || membersQuery.isLoading ? (
            <RowsSkeleton count={2} />
          ) : membersQuery.isError ? (
            <div className="px-4 py-6 text-caption text-destructive">
              {membersQuery.error?.message || "Could not load workspace members."}
            </div>
          ) : members.length === 0 ? (
            <div className="px-4 py-8 text-center text-caption text-muted-foreground-2">
              No members found for this workspace.
            </div>
          ) : (
            members.map((member) => {
              const isSelf = member.userId === me?.userId;
              const isLastOwner = member.role === "owner" && ownerCount <= 1;
              const canEditRole =
                canAdmin &&
                !(member.role === "owner" && !canManageOwners) &&
                !isLastOwner;
              const canRemove =
                !isLastOwner &&
                (isSelf ||
                  (canAdmin && !(member.role === "owner" && !canManageOwners)));
              const confirming = confirmRemoveUserId === member.userId;

              return (
                <div
                  key={member.userId}
                  className="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
                >
                  <div className="flex min-w-0 flex-1 items-center gap-3">
                    {member.avatarUrl ? (
                      <img
                        src={member.avatarUrl}
                        alt=""
                        className="size-8 shrink-0 rounded-full object-cover ring-[0.5px] ring-border-2"
                      />
                    ) : (
                      <span className="flex size-8 shrink-0 items-center justify-center rounded-full bg-secondary text-caption font-medium text-foreground">
                        {getInitials(member.name, member.email)}
                      </span>
                    )}
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <div className="flex items-center gap-1.5">
                        <span className="truncate text-label font-medium text-foreground">
                          {member.name || member.email}
                        </span>
                        {isSelf && (
                          <Pill tone="outline" size="sm">
                            You
                          </Pill>
                        )}
                      </div>
                      <span className="truncate text-micro text-muted-foreground-2">
                        {[member.email, member.githubLogin && `@${member.githubLogin}`].filter(Boolean).join(" · ")}
                        {member.joinedAt && (
                          <span className={member.email || member.githubLogin ? "max-sm:hidden" : undefined}>
                            {member.email || member.githubLogin ? " · " : ""}Joined {formatDate(member.joinedAt)}
                          </span>
                        )}
                      </span>
                    </div>
                  </div>

                  <div className="flex shrink-0 items-center gap-2">
                    {canEditRole ? (
                      <Select
                        value={member.role}
                        onValueChange={(v) => {
                          if (
                            !workspaceId ||
                            (v !== "owner" && v !== "admin" && v !== "member") ||
                            v === member.role
                          ) {
                            return;
                          }
                          updateMember.mutate(
                            { workspaceId, userId: member.userId, role: v },
                            {
                              onSuccess: () =>
                                toast.success(
                                  `Updated ${member.name || member.email} to ${v}`,
                                ),
                              onError: (err) => toast.error(err.message),
                            },
                          );
                        }}
                      >
                        <SelectTrigger
                          size="sm"
                          aria-label={`Role for ${member.name || member.email}`}
                          className="w-24 capitalize sm:w-28"
                        >
                          <SelectValue>{member.role}</SelectValue>
                        </SelectTrigger>
                        <SelectContent>
                          {canManageOwners && <SelectItem value="owner">Owner</SelectItem>}
                          <SelectItem value="admin">Admin</SelectItem>
                          <SelectItem value="member">Member</SelectItem>
                        </SelectContent>
                      </Select>
                    ) : (
                      <Pill tone="neutral" className="capitalize">
                        {member.role}
                      </Pill>
                    )}

                    {canRemove &&
                      (confirming ? (
                        <div className="flex items-center gap-1">
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            disabled={removeMember.isPending}
                            onClick={() => setConfirmRemoveUserId(null)}
                          >
                            Cancel
                          </Button>
                          <Button
                            type="button"
                            size="xs"
                            variant="destructive"
                            disabled={removeMember.isPending}
                            onClick={() => {
                              if (!workspaceId) return;
                              removeMember.mutate(
                                { workspaceId, userId: member.userId },
                                {
                                  onSuccess: () => {
                                    toast.success(
                                      `Removed ${member.name || member.email}`,
                                    );
                                    setConfirmRemoveUserId(null);
                                  },
                                  onError: (err) => toast.error(err.message),
                                },
                              );
                            }}
                          >
                            {isSelf ? "Leave" : "Remove"}
                          </Button>
                        </div>
                      ) : (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          aria-label={
                            isSelf
                              ? "Leave workspace"
                              : `Remove ${member.name || member.email}`
                          }
                          onClick={() => setConfirmRemoveUserId(member.userId)}
                        >
                          <Trash2 className="size-3.5 text-muted-foreground-2 hover:text-destructive" />
                        </Button>
                      ))}
                  </div>
                </div>
              );
            })
          )}
        </SettingsCard>
      </SettingsSection>

      {/* Invite links (TON-197): admins only, the list holds usable links. */}
      {canAdmin && <WorkspaceInviteLinks workspaceId={workspaceId} />}

      {/* Invitations */}
      <SettingsSection
        title="Invitations"
        description={
          inviteEmails
            ? "Invite teammates by email."
            : "Invite teammates by email address. This server doesn't send email, so they see the invitation when they sign in with that address. Use an invite link to share it yourself."
        }
      >
        <SettingsCard>
          {canAdmin && (
            <form
              onSubmit={handleSendInvite}
              className="flex flex-col gap-3 px-4 py-3.5 sm:flex-row sm:items-end"
            >
              <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                <Label htmlFor="ws-invite-email" className="text-micro text-muted-foreground-2">
                  Email address
                </Label>
                <Input
                  id="ws-invite-email"
                  type="email"
                  value={inviteEmail}
                  onChange={(e) => setInviteEmail(e.target.value)}
                  placeholder="teammate@company.com"
                  required
                />
              </div>

              <div className="flex items-end gap-2">
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="ws-invite-role" className="text-micro text-muted-foreground-2">
                    Role
                  </Label>
                  <Select
                    value={inviteRole}
                    onValueChange={(v) => {
                      if (v === "member" || v === "admin") setInviteRole(v);
                    }}
                  >
                    <SelectTrigger id="ws-invite-role" className="w-28 capitalize">
                      <SelectValue>{inviteRole}</SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="member">Member</SelectItem>
                      <SelectItem value="admin">Admin</SelectItem>
                    </SelectContent>
                  </Select>
                </div>

                <Button variant="plate"
                  type="submit"
                  disabled={createInvitation.isPending || !inviteEmail.trim() || !workspaceId}
                >
                  {createInvitation.isPending ? (
                    <>
                      <DotGridLoader size={12} label="Sending invitation" />
                      <span>Sending…</span>
                    </>
                  ) : (
                    <>
                      <Send className="size-3.5" />
                      <span>{inviteEmails ? "Send invite" : "Invite"}</span>
                    </>
                  )}
                </Button>
              </div>
            </form>
          )}

          {loading || invitationsQuery.isLoading ? (
            <RowsSkeleton count={1} />
          ) : invitations.length === 0 ? (
            <div className="px-4 py-7 text-center text-caption text-muted-foreground-2">
              No pending invitations.
            </div>
          ) : (
            invitations.map((inv) => (
              <div
                key={inv.id}
                className="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
              >
                <div className="flex min-w-0 items-center gap-3">
                  <IconTile className="rounded-full text-muted-foreground-1">
                    <Mail className="size-3.5" />
                  </IconTile>
                  <div className="flex min-w-0 flex-col gap-0.5">
                    <div className="flex items-center gap-2">
                      <span className="truncate text-label font-medium text-foreground">
                        {inv.email}
                      </span>
                      <Pill tone="outline" className="capitalize">
                        {inv.role}
                      </Pill>
                    </div>
                    <span className="truncate text-micro text-muted-foreground-2">
                      {inv.invitedByName ? `Invited by ${inv.invitedByName} · ` : ""}
                      Expires {formatDate(inv.expiresAt)}
                    </span>
                  </div>
                </div>

                {canAdmin && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    disabled={revokeInvitation.isPending}
                    onClick={() => {
                      if (!workspaceId) return;
                      revokeInvitation.mutate(
                        { workspaceId, invId: inv.id },
                        {
                          onSuccess: () =>
                            toast.success(`Revoked invitation for ${inv.email}`),
                          onError: (err) => toast.error(err.message),
                        },
                      );
                    }}
                  >
                    <X className="size-3.5" />
                    <span>Revoke</span>
                  </Button>
                )}
              </div>
            ))
          )}
        </SettingsCard>
      </SettingsSection>
    </div>
  );
}

function RowsSkeleton({ count }: { count: number }): React.JSX.Element {
  return (
    <div className="divide-y-[0.5px] divide-border-1" aria-hidden="true">
      {Array.from({ length: count }, (_, idx) => (
        <div
          key={idx}
          className="flex items-center justify-between gap-4 px-4 py-3"
        >
          <div className="flex items-center gap-3">
            <Skeleton className="size-8 rounded-full" />
            <div className="flex flex-col gap-1.5">
              <Skeleton className="h-3.5 w-36 rounded-[3px]" />
              <Skeleton className="h-3 w-36 rounded-[3px]" />
            </div>
          </div>
          <Skeleton className="h-7 w-24 rounded-md" />
        </div>
      ))}
    </div>
  );
}
