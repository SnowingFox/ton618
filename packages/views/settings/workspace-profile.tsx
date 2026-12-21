import * as React from "react";
import { useUpdateWorkspace, type Workspace } from "@ton618/core";
import {
  Button, Input, Pill, Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
  SettingsCard, SettingsRow, SettingsSection, Skeleton, Switch, toast,
} from "@ton618/ui";
import { WorkspaceBadge } from "./settings-identity";

export function WorkspaceProfile({
  workspace, canAdmin,
}: {
  workspace?: Workspace;
  canAdmin: boolean;
}): React.JSX.Element {
  const update = useUpdateWorkspace();
  const [draft, setDraft] = React.useState<string | null>(null);
  const allowPrivate = workspace?.allowPrivateThreads ?? true;
  const visibility = allowPrivate ? workspace?.defaultThreadVisibility ?? "workspace" : "workspace";
  const disabled = !canAdmin || update.isPending;

  function save(input: Parameters<typeof update.mutate>[0]["input"], message: string) {
    if (disabled || !workspace) return;
    update.mutate(
      { id: workspace.id, input },
      {
        onSuccess: () => {
          if (input.name) setDraft(null);
          toast.success(message);
        },
        onError: (error) => toast.error(error.message),
      },
    );
  }

  return (
    <>
      <SettingsSection title="Workspace profile">
        <SettingsCard>
          <div className="flex items-center gap-3 px-4 py-4">
            {!workspace ? (
              <>
                <Skeleton className="size-10 rounded-[10px]" />
                <Skeleton className="h-5 w-36" />
              </>
            ) : draft !== null && canAdmin ? (
              <form
                className="flex min-w-0 flex-1 flex-wrap items-center gap-2"
                onSubmit={(e) => {
                  e.preventDefault();
                  if (draft.trim() && draft.trim() !== workspace.name) {
                    save({ name: draft.trim() }, "Workspace renamed");
                  }
                }}
              >
                <Input
                  aria-label="Workspace name"
                  value={draft}
                  autoFocus
                  disabled={update.isPending}
                  onChange={(e) => setDraft(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Escape") setDraft(null);
                  }}
                  className="min-w-36 flex-1"
                />
                <Button size="sm" variant="ghost" type="button" onClick={() => setDraft(null)}>
                  Cancel
                </Button>
                <Button
                  size="sm" type="submit"
                  disabled={disabled || !draft.trim() || draft.trim() === workspace.name}
                >
                  Save
                </Button>
              </form>
            ) : (
              <>
                <WorkspaceBadge name={workspace.name} className="size-10 rounded-[10px] text-[17px] font-medium" />
                <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="truncate text-[14px] font-medium tracking-[-0.01em]" title={workspace.name}>{workspace.name}</span>
                  <span className="truncate font-mono text-micro text-muted-foreground-2" title={workspace.slug}>
                    {workspace.slug}
                  </span>
                </div>
                {canAdmin ? (
                  <Button
                    variant="plate" size="sm" className="md:px-3" aria-label="Edit workspace name"
                    onClick={() => setDraft(workspace.name)}
                  >
                    Edit
                  </Button>
                ) : (
                  <Pill tone="neutral">Member view</Pill>
                )}
              </>
            )}
          </div>
        </SettingsCard>
      </SettingsSection>
      <SettingsSection title="Thread privacy">
        <SettingsCard>
          <SettingsRow
            title="Default thread visibility"
            description="Who can see new threads."
            control={!workspace ? <Skeleton className="h-7 w-28" /> : (
              <Select
                value={visibility}
                disabled={disabled || !allowPrivate}
                onValueChange={(value) => {
                  if ((value === "workspace" || value === "private") && value !== visibility) {
                    save({ defaultThreadVisibility: value }, "Default thread visibility updated");
                  }
                }}
              >
                <SelectTrigger size="sm" aria-label="Default thread visibility" className="w-28">
                  <SelectValue>{visibility === "private" ? "Private" : "Workspace"}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="workspace">Workspace</SelectItem>
                  <SelectItem value="private">Private</SelectItem>
                </SelectContent>
              </Select>
            )}
          />
          <SettingsRow
            title="Allow private threads"
            description="Only the creator and invited editors can see a private thread."
            control={!workspace ? <Skeleton className="h-4 w-7" /> : (
              <Switch
                aria-label="Allow private threads"
                checked={allowPrivate}
                disabled={disabled}
                onCheckedChange={(checked) => save(
                  { allowPrivateThreads: checked },
                  checked ? "Private threads enabled" : "Private threads disabled",
                )}
                className="data-[checked]:bg-foreground data-[checked]:[--switch-thumb-on:var(--card)]"
              />
            )}
          />
        </SettingsCard>
      </SettingsSection>
    </>
  );
}
