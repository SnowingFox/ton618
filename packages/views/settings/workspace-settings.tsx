import * as React from "react";
import {
  Building2,
  Mail,
  Send,
  Shield,
  Trash2,
  User,
  Users,
  X,
} from "lucide-react";
import {
  useAuthMe,
  useAuthProviders,
  useBootstrap,
  useCreateWorkspaceInvitation,
  useRemoveWorkspaceMember,
  useRevokeWorkspaceInvitation,
  useUpdateWorkspace,
  useUpdateWorkspaceMember,
  useWorkspaceInvitations,
  useWorkspaceMembers,
  useWorkspaces,
  useWorkspaceStore,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  IconTile,
  Input,
  Label,
  Pill,
  SegmentedControl,
  SegmentedControlItem,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  Switch,
  toast,
} from "@ton618/ui";
import { SettingsPageHeader } from "./settings-page-header";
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

/**
 * Settings → Workspace: manage workspace profile, kind, default thread visibility,
 * members, roles, and pending invitations.
 */
export function WorkspaceSettings(): React.JSX.Element {
  const authMe = useAuthMe();
  const providers = useAuthProviders();
  const bootstrap = useBootstrap();
  const workspacesQuery = useWorkspaces();
  const activeWorkspaceId = useWorkspaceStore((s) => s.activeWorkspaceId);

  const workspace = React.useMemo(() => {
    const list = workspacesQuery.data ?? [];
    const targetId =
      activeWorkspaceId ||
      authMe.data?.activeWorkspaceId ||
      authMe.data?.workspaceId ||
      bootstrap.data?.workspace?.id;
    return (
      list.find((w) => w.id === targetId) ??
      list[0] ??
      bootstrap.data?.workspace
    );
  }, [
    workspacesQuery.data,
    activeWorkspaceId,
    authMe.data?.activeWorkspaceId,
    authMe.data?.workspaceId,
    bootstrap.data?.workspace,
  ]);

  const workspaceId = workspace?.id;
  const membersQuery = useWorkspaceMembers(workspaceId);
  const invitationsQuery = useWorkspaceInvitations(workspaceId);

  const updateWorkspace = useUpdateWorkspace();
  const updateMember = useUpdateWorkspaceMember();
  const removeMember = useRemoveWorkspaceMember();
  const createInvitation = useCreateWorkspaceInvitation();
  const revokeInvitation = useRevokeWorkspaceInvitation();

  const effectiveRole = workspace?.role ?? authMe.data?.role;
  const canAdmin =
    authMe.data?.kind === "local_owner" ||
    effectiveRole === "owner" ||
    effectiveRole === "admin";
  const canManageOwners =
    authMe.data?.kind === "local_owner" || effectiveRole === "owner";

  const [nameInput, setNameInput] = React.useState(workspace?.name ?? "");
  const [confirmRemoveUserId, setConfirmRemoveUserId] = React.useState<string | null>(
    null,
  );
  const [inviteEmail, setInviteEmail] = React.useState("");
  const [inviteRole, setInviteRole] = React.useState<"member" | "admin">("member");

  React.useEffect(() => {
    setNameInput(workspace?.name ?? "");
  }, [workspace?.id, workspace?.name]);

  const members = membersQuery.data ?? [];
  const invitations = invitationsQuery.data ?? [];
  const ownerCount = React.useMemo(
    () => members.filter((m) => m.role === "owner").length,
    [members],
  );

  const nameDirty =
    Boolean(workspace) &&
    nameInput.trim().length > 0 &&
    nameInput.trim() !== workspace?.name;

  const handleSaveName = (e: React.FormEvent) => {
    e.preventDefault();
    if (!workspaceId || !canAdmin || !nameDirty) return;
    updateWorkspace.mutate(
      { id: workspaceId, input: { name: nameInput.trim() } },
      {
        onSuccess: (updated) => {
          toast.success(`Renamed workspace to "${updated.name}"`);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleUpdateField = (
    input: Parameters<typeof updateWorkspace.mutate>[0]["input"],
    successMsg: string,
  ) => {
    if (!workspaceId || !canAdmin) return;
    updateWorkspace.mutate(
      { id: workspaceId, input },
      {
        onSuccess: () => toast.success(successMsg),
        onError: (err) => toast.error(err.message),
      },
    );
  };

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

  const currentKind = workspace?.kind ?? "personal";
  const currentVisibility = workspace?.defaultThreadVisibility ?? "workspace";
  const allowPrivateThreads = workspace?.allowPrivateThreads ?? true;

  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader
        title="Workspace"
        description="Manage workspace identity, thread privacy defaults, team members, invite links and invitations."
        actions={
          !canAdmin && workspace ? (
            <Pill tone="neutral">
              <Shield />
              <span>Member view</span>
            </Pill>
          ) : undefined
        }
      />

      {/* Workspace Profile */}
      <SettingsSection
        title="Profile & Privacy"
        description={
          workspace?.slug ? (
            <span>
              Slug: <code className="font-mono text-foreground">{workspace.slug}</code>
            </span>
          ) : undefined
        }
      >
        <SettingsCard>
          {workspacesQuery.isLoading && !workspace ? (
            <ProfileSkeleton />
          ) : (
            <>
              <SettingsRow
                title="Workspace name"
                description="Displayed in the workspace switcher and invitation emails."
                icon={<Building2 className="size-4" />}
                stacked
                control={
                  <form onSubmit={handleSaveName} className="flex items-center gap-2">
                    <Input
                      value={nameInput}
                      onChange={(e) => setNameInput(e.target.value)}
                      disabled={!canAdmin || updateWorkspace.isPending}
                      placeholder="Workspace name"
                      className="max-w-xs"
                    />
                    {canAdmin && (
                      <Button
                        type="submit"
                        size="sm"
                        variant={nameDirty ? "default" : "outline"}
                        disabled={!nameDirty || updateWorkspace.isPending}
                      >
                        {updateWorkspace.isPending ? "Saving…" : "Save"}
                      </Button>
                    )}
                  </form>
                }
              />

              <SettingsRow
                title="Workspace kind"
                description="Team workspaces enable shared threads, member roles, and invitations."
                icon={currentKind === "team" ? <Users className="size-4" /> : <User className="size-4" />}
                control={
                  <SegmentedControl aria-label="Workspace kind">
                    {(
                      [
                        { id: "personal" as const, label: "Personal" },
                        { id: "team" as const, label: "Team" },
                      ] as const
                    ).map((opt) => (
                      <SegmentedControlItem
                        key={opt.id}
                        active={currentKind === opt.id}
                        disabled={!canAdmin || updateWorkspace.isPending}
                        onClick={() => {
                          if (currentKind !== opt.id) {
                            handleUpdateField(
                              { kind: opt.id },
                              `Workspace set to ${opt.label}`,
                            );
                          }
                        }}
                        className="px-3"
                      >
                        {opt.label}
                      </SegmentedControlItem>
                    ))}
                  </SegmentedControl>
                }
              />

              <SettingsRow
                title="Default thread visibility"
                description="Private threads are visible only to their creator — hidden even from workspace admins."
                control={
                  <SegmentedControl aria-label="Default thread visibility">
                    {(
                      [
                        { id: "workspace" as const, label: "Workspace" },
                        { id: "private" as const, label: "Private" },
                      ] as const
                    ).map((opt) => (
                      <SegmentedControlItem
                        key={opt.id}
                        active={currentVisibility === opt.id}
                        disabled={!canAdmin || updateWorkspace.isPending}
                        onClick={() => {
                          if (currentVisibility !== opt.id) {
                            handleUpdateField(
                              { defaultThreadVisibility: opt.id },
                              `Default thread visibility set to ${opt.label}`,
                            );
                          }
                        }}
                        className="px-3"
                      >
                        {opt.label}
                      </SegmentedControlItem>
                    ))}
                  </SegmentedControl>
                }
              />

              <SettingsRow
                title="Allow private threads"
                description="Let members create threads restricted strictly to themselves."
                control={
                  <Switch
                    checked={allowPrivateThreads}
                    disabled={!canAdmin || updateWorkspace.isPending}
                    onCheckedChange={(checked) => {
                      const next = Boolean(checked);
                      handleUpdateField(
                        { allowPrivateThreads: next },
                        next
                          ? "Private threads enabled"
                          : "Private threads disabled",
                      );
                    }}
                  />
                }
              />
            </>
          )}
        </SettingsCard>
      </SettingsSection>

      {/* Members */}
      <SettingsSection
        title="Members"
        description={
          members.length > 0
            ? `${members.length} ${members.length === 1 ? "member" : "members"} in ${workspace?.name ?? "this workspace"}.`
            : "People with access to this workspace."
        }
      >
        <SettingsCard>
          {membersQuery.isLoading ? (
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
              const isSelf = member.userId === authMe.data?.userId;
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
                  <div className="flex min-w-0 items-center gap-3">
                    {member.avatarUrl ? (
                      <img
                        src={member.avatarUrl} referrerPolicy="no-referrer"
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
                        {member.email}
                        {member.githubLogin ? ` · @${member.githubLogin}` : ""}
                        {member.joinedAt ? ` · Joined ${formatDate(member.joinedAt)}` : ""}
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
                        <SelectTrigger size="sm" className="w-28 capitalize">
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
            ? "Invite teammates by email. Sending an invitation automatically enables team mode."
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

          {invitationsQuery.isLoading ? (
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

function ProfileSkeleton(): React.JSX.Element {
  return (
    <div className="divide-y-[0.5px] divide-border-1" aria-hidden="true">
      {[0, 1, 2, 3].map((idx) => (
        <div
          key={idx}
          className="flex items-center justify-between gap-4 px-4 py-3.5"
        >
          <div className="flex flex-col gap-1.5">
            <Skeleton className="h-3.5 w-32 rounded-[3px]" />
            <Skeleton className="h-3 w-56 rounded-[3px]" />
          </div>
          <Skeleton className="h-7 w-28 rounded-md" />
        </div>
      ))}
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
              <Skeleton className="h-3 w-52 rounded-[3px]" />
            </div>
          </div>
          <Skeleton className="h-7 w-24 rounded-md" />
        </div>
      ))}
    </div>
  );
}
