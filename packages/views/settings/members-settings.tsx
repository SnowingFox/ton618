import * as React from "react";
import {
  Mail,
  Trash2,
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
  Input,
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
import { SettingsAvatar } from "./settings-identity";
import { SettingsPage } from "./settings-page";
import { settingsRole, useSettingsWorkspace } from "./settings-workspace";
import { WorkspaceInviteLinks } from "./workspace-invite-links";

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

/** Settings → Organization → Members. */
export function MembersSettings(): React.JSX.Element {
  const selection = useSettingsWorkspace();
  const { current: workspace, me, loading } = selection;
  const providers = useAuthProviders();
  const workspaceId = workspace?.id;
  const membersQuery = useWorkspaceMembers(workspaceId);
  const invitationsQuery = useWorkspaceInvitations(workspaceId);

  const updateMember = useUpdateWorkspaceMember();
  const removeMember = useRemoveWorkspaceMember();
  const createInvitation = useCreateWorkspaceInvitation();
  const revokeInvitation = useRevokeWorkspaceInvitation();

  const { canAdmin, isOwner: canManageOwners } = settingsRole(selection);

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
      <SettingsPage title="Members">
        <p role="alert" className="text-label text-muted-foreground-1">This organization couldn’t be loaded. Choose one at the bottom of the list.</p>
      </SettingsPage>
    );
  }

  return (
    <SettingsPage title="Members">
        <SettingsCard>
          {loading || membersQuery.isLoading ? (
            <RowsSkeleton count={2} />
          ) : membersQuery.isError ? (
            <div className="px-4 py-6 text-caption text-destructive">
              {membersQuery.error?.message || "The members couldn’t be loaded."}
            </div>
          ) : members.length === 0 ? (
            <div className="px-4 py-8 text-center text-caption text-muted-foreground-2">
              Nobody is here yet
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
                  className="flex min-h-16 items-center justify-between gap-3 px-4 py-3"
                >
                  <div className="flex min-w-0 flex-1 items-center gap-3">
                    <SettingsAvatar person={member} size={32} />
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <div className="flex items-center gap-1.5">
                        <span className="truncate text-label font-medium text-foreground">
                          {member.name || member.email}
                        </span>
                        {isSelf && (
                          <span className="shrink-0 text-label text-muted-foreground-2">you</span>
                        )}
                      </div>
                      <span className="truncate text-label text-muted-foreground-2">
                        {member.email || (member.githubLogin && `@${member.githubLogin}`)}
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
                          variant="quiet"
                          aria-label={`Role for ${member.name || member.email}`}
                          className="capitalize"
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
                      <span className="px-2 text-label text-muted-foreground-2 capitalize">{member.role}</span>
                    )}

                    {canRemove &&
                      (confirming ? (
                        <div className="flex items-center gap-1">
                          <Button
                            type="button"
                            size="sm"
                            variant="ghost"
                            disabled={removeMember.isPending}
                            onClick={() => setConfirmRemoveUserId(null)}
                          >
                            Cancel
                          </Button>
                          <Button
                            type="button"
                            size="sm"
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
                          size="icon-sm"
                          className="-mr-1.5 text-muted-foreground-2"
                          aria-label={
                            isSelf
                              ? "Leave the organization"
                              : `Remove ${member.name || member.email}`
                          }
                          onClick={() => setConfirmRemoveUserId(member.userId)}
                        >
                          <Trash2 />
                        </Button>
                      ))}
                  </div>
                </div>
              );
            })
          )}
        </SettingsCard>

      {/* Invite links (TON-197): admins only, the list holds usable links. */}
      {canAdmin && <WorkspaceInviteLinks workspaceId={workspaceId} />}

      {/* Invitations */}
      <SettingsSection
        title="Invitations"
        description={providers.data && !inviteEmails ? "This server sends no email. They find it when they sign in with the address." : undefined}
      >
        <SettingsCard>
          {canAdmin && (
            <form
              onSubmit={handleSendInvite}
              className="flex min-h-16 flex-wrap items-center gap-2 px-4 py-3"
            >
                <Input
                  aria-label="Email address"
                  className="h-7 min-w-48 flex-1"
                  type="email"
                  value={inviteEmail}
                  onChange={(e) => setInviteEmail(e.target.value)}
                  placeholder="teammate@company.com"
                  required
                />
                  <Select
                    value={inviteRole}
                    onValueChange={(v) => {
                      if (v === "member" || v === "admin") setInviteRole(v);
                    }}
                  >
                    <SelectTrigger size="sm" variant="quiet" aria-label="Role of the new member" className="capitalize">
                      <SelectValue>{inviteRole}</SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="member">Member</SelectItem>
                      <SelectItem value="admin">Admin</SelectItem>
                    </SelectContent>
                  </Select>
                <Button variant="outline" size="sm"
                  type="submit"
                  disabled={createInvitation.isPending || !inviteEmail.trim() || !workspaceId}
                >
                  {createInvitation.isPending ? (
                    <>
                      <DotGridLoader size={12} label="Sending invitation" />
                      <span>Sending…</span>
                    </>
                  ) : (
                    <span>Invite</span>
                  )}
                </Button>
            </form>
          )}

          {loading || invitationsQuery.isLoading ? (
            <RowsSkeleton count={1} />
          ) : invitations.length === 0 ? (
            canAdmin ? null : <p className="flex min-h-16 items-center px-4 text-label text-muted-foreground-2">Nobody is invited</p>
          ) : (
            invitations.map((inv) => (
              <div
                key={inv.id}
                className="flex min-h-16 items-center justify-between gap-3 px-4 py-3"
              >
                <div className="flex min-w-0 items-center gap-3">
                  <Mail className="size-4 shrink-0 text-muted-foreground-2" strokeWidth={1.75} />
                  <div className="flex min-w-0 flex-col gap-0.5">
                    <span className="truncate text-label font-medium text-foreground">{inv.email}</span>
                    <span className="truncate text-label text-muted-foreground-2">
                      <span className="capitalize">{inv.role}</span>, until {formatDate(inv.expiresAt)}
                    </span>
                  </div>
                </div>

                {canAdmin && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="-mr-1.5"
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
                    Revoke
                  </Button>
                )}
              </div>
            ))
          )}
        </SettingsCard>
      </SettingsSection>
    </SettingsPage>
  );
}

function RowsSkeleton({ count }: { count: number }): React.JSX.Element {
  return (
    <>
      {Array.from({ length: count }, (_, idx) => (
        <div
          key={idx}
          aria-hidden="true"
          className="flex min-h-16 items-center justify-between gap-4 px-4 py-3"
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
    </>
  );
}
