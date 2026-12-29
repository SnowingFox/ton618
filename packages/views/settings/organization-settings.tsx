import * as React from "react";
import { Check, Copy } from "lucide-react";
import { useSetWorkspaceLogo, useUpdateWorkspace, type Workspace } from "@ton618/core";
import {
  Button, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SettingsCard, SettingsRow, SettingsSection,
  Skeleton, Switch, copyText, toast,
} from "@ton618/ui";
import { DeleteOrganizationRow } from "./delete-organization";
import { PictureControl } from "./picture-control";
import { SavedTextField } from "./saved-text-field";
import { WorkspaceBadge } from "./settings-identity";
import { SettingsLinkRow } from "./settings-link-row";
import { SettingsPage } from "./settings-page";
import { settingsRole, useSettingsWorkspace } from "./settings-workspace";

/** Settings → Organization → General (TON-622). Everything saves by itself. */
export function OrganizationSettings(): React.JSX.Element {
  const selection = useSettingsWorkspace();
  const { current: workspace, loading } = selection;
  const { canAdmin, isOwner } = settingsRole(selection);
  if (!workspace && !loading) {
    return (
      <SettingsPage title="Organization">
        <p role="alert" className="text-label text-muted-foreground-1">This organization couldn’t be loaded. Choose one at the bottom of the list.</p>
      </SettingsPage>
    );
  }
  return (
    <SettingsPage title="Organization">
      <Identity workspace={workspace} canAdmin={canAdmin} />
      <Sharing workspace={workspace} canAdmin={canAdmin} />
      {canAdmin && <SettingsCard><SettingsLinkRow to="/settings/organization/audit" title="Audit log" description="What was allowed and denied" /></SettingsCard>}
      {workspace && isOwner && <DeleteOrganizationRow workspace={workspace} workspaces={selection.workspaces} />}
    </SettingsPage>
  );
}

function Identity({ workspace, canAdmin }: { workspace?: Workspace; canAdmin: boolean }): React.JSX.Element {
  const update = useUpdateWorkspace();
  const setLogo = useSetWorkspaceLogo();
  const [copied, setCopied] = React.useState(false);
  const save = (input: Parameters<typeof update.mutateAsync>[0]["input"]) => update.mutateAsync({ id: workspace!.id, input });

  return (
    <SettingsCard>
      <SettingsRow
        title="Logo"
        control={workspace ? (
          <PictureControl
            label="logo"
            busy={setLogo.isPending}
            hasPicture={Boolean(workspace.logoUrl)}
            canChange={canAdmin}
            onChange={(picture) => setLogo.mutate({ id: workspace.id, picture }, { onError: (err) => toast.error(err.message) })}
          >
            <WorkspaceBadge workspace={workspace} className="size-8 rounded-[6px] text-label" />
          </PictureControl>
        ) : <Skeleton className="size-8 rounded-[6px]" />}
      />
      <SettingsRow
        title="Name"
        description="Shown on threads and invitations"
        control={workspace ? (
          <SavedTextField
            aria-label="Name of the organization"
            value={workspace.name}
            required
            maxLength={80}
            disabled={!canAdmin}
            onSave={(name) => save({ name })}
            className="w-40 sm:w-56"
          />
        ) : <Skeleton className="h-7 w-40 rounded-md sm:w-56" />}
      />
      <SettingsRow
        title="Organization ID"
        description="For support and the API"
        control={workspace ? (
          <>
            <span className="max-w-32 truncate text-label text-muted-foreground-1 sm:max-w-56" title={workspace.id}>{workspace.id}</span>
            <Button
              size="icon-sm" variant="ghost" className="-mr-1.5" aria-label="Copy the organization ID"
              onClick={() => void copyText(workspace.id).then((ok) => {
                if (!ok) return;
                setCopied(true);
                window.setTimeout(() => setCopied(false), 1500);
              })}
            >
              {copied ? <Check /> : <Copy />}
            </Button>
          </>
        ) : <Skeleton className="h-4 w-32 sm:w-56" />}
      />
      <SettingsRow
        title="Issue prefix"
        description="For issues without a project"
        control={workspace ? (
          <SavedTextField
            aria-label="Issue prefix"
            value={workspace.issuePrefix ?? ""}
            placeholder="ISS"
            maxLength={8}
            autoCapitalize="characters"
            disabled={!canAdmin}
            normalize={(text) => text.trim().toUpperCase()}
            onSave={(issuePrefix) => save({ issuePrefix })}
            className="w-24 uppercase sm:w-32"
          />
        ) : <Skeleton className="h-7 w-24 rounded-md sm:w-32" />}
      />
    </SettingsCard>
  );
}

function Sharing({ workspace, canAdmin }: { workspace?: Workspace; canAdmin: boolean }): React.JSX.Element {
  const update = useUpdateWorkspace();
  const allowPrivate = workspace?.allowPrivateThreads ?? true;
  const visibility = allowPrivate ? workspace?.defaultThreadVisibility ?? "workspace" : "workspace";
  const everyone = workspace ? `Everyone at ${workspace.name}` : "Everyone";
  const disabled = !canAdmin || update.isPending;
  const save = (input: Parameters<typeof update.mutate>[0]["input"]) => {
    if (workspace) update.mutate({ id: workspace.id, input }, { onError: (err) => toast.error(err.message) });
  };

  return (
    <SettingsSection title="Sharing">
      <SettingsCard>
        <SettingsRow
          title="New work starts as"
          description="New threads and captains"
          control={workspace ? (
            <Select
              value={visibility}
              disabled={disabled || !allowPrivate}
              onValueChange={(value) => {
                if ((value === "workspace" || value === "private") && value !== visibility) save({ defaultThreadVisibility: value });
              }}
            >
              <SelectTrigger size="sm" variant="quiet" aria-label="New work starts as" className="-mr-2 max-w-44 sm:max-w-72">
                <SelectValue><span className="truncate">{visibility === "private" ? "Private" : everyone}</span></SelectValue>
              </SelectTrigger>
              <SelectContent align="end" alignItemWithTrigger={false}>
                <SelectItem value="workspace">{everyone}</SelectItem>
                <SelectItem value="private">Private</SelectItem>
              </SelectContent>
            </Select>
          ) : <Skeleton className="h-7 w-32 rounded-md" />}
        />
        <SettingsRow
          title="Private work"
          description="Only the people named can see it"
          control={workspace ? (
            <Switch
              aria-label="Private work"
              checked={allowPrivate}
              disabled={disabled}
              onCheckedChange={(checked) => save({ allowPrivateThreads: checked })}
            />
          ) : <Skeleton className="h-4 w-7 rounded-full" />}
        />
      </SettingsCard>
    </SettingsSection>
  );
}
