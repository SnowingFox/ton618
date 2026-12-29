import * as React from "react";
import { Download, Trash2 } from "lucide-react";
import {
  ADMIN_ONLY_HINT,
  useCanChangeWorkspaceConfig,
  useDeleteWorkspaceSkill,
  useUpdateWorkspaceSkill,
  useWorkspaceSkills,
} from "@ton618/core";
import { Button, SettingsCard, SettingsRow, SettingsSection, Switch, toast } from "@ton618/ui";
import { AdminOnlyNote } from "../common/admin-only-note";
import { ImportLocalDialog } from "./import-local-dialog";
import { SettingsPage } from "./settings-page";
import { SettingsRowsSkeleton } from "./settings-rows-skeleton";

function sourceLabel(source?: string): string {
  switch (source) {
    case "claude-code":
      return "claude-code";
    case "codex":
      return "codex";
    case "agents":
      return "agents";
    default:
      return source || "custom";
  }
}

/** Settings → Instructions: what agents read before they start. */
export function InstructionsSettings(): React.JSX.Element {
  const skillsQuery = useWorkspaceSkills();
  const updateSkill = useUpdateWorkspaceSkill();
  const deleteSkill = useDeleteWorkspaceSkill();
  // TON-126: shared skills run in every member's turns; members add personal ones.
  const { canChange: canShare } = useCanChangeWorkspaceConfig();
  const [importOpen, setImportOpen] = React.useState(false);
  const skills = skillsQuery.data ?? [];

  return (
    <SettingsPage title="Instructions">
      <SettingsCard>
        <SettingsRow
          title="Instruction files"
          description="CLAUDE.md and AGENTS.md of a project"
          control={<span className="text-label text-muted-foreground-2">Automatic</span>}
        />
      </SettingsCard>

      <SettingsSection
        title="Skills"
        action={
          <Button variant="outline" size="sm" onClick={() => setImportOpen(true)}>
            <Download />
            <span>Import</span>
          </Button>
        }
      >
        <SettingsCard>
          {skillsQuery.isLoading ? (
            <SettingsRowsSkeleton count={2} />
          ) : skills.length === 0 ? (
            <p className="flex min-h-16 items-center px-4 py-3 text-label text-muted-foreground-2">No skills yet</p>
          ) : (
            skills.map((skill) => {
              const locked = skill.scope === "workspace" && !canShare;
              return (
              <SettingsRow
                key={skill.id}
                title={skill.name}
                description={
                  <span className="line-clamp-1">
                    {[skill.scope === "workspace" ? "Everyone" : "Only you", skill.description || (skill.source && sourceLabel(skill.source))].filter(Boolean).join(" · ")}
                  </span>
                }
                control={
                  <div className="flex items-center gap-2">
                    <Switch
                      checked={skill.enabled}
                      aria-label={`Toggle ${skill.name}`}
                      title={locked ? ADMIN_ONLY_HINT : undefined}
                      disabled={locked || updateSkill.isPending}
                      onCheckedChange={(checked) => {
                        const next = Boolean(checked);
                        updateSkill.mutate(
                          { id: skill.id, input: { enabled: next } },
                          {
                            onSuccess: () =>
                              toast.success(
                                `${next ? "Enabled" : "Disabled"} skill "${skill.name}"`,
                              ),
                            onError: (err) => toast.error(err.message),
                          },
                        );
                      }}
                    />
                    {!locked && (
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        className="-mr-1.5 text-muted-foreground-2"
                        aria-label={`Delete ${skill.name}`}
                        disabled={deleteSkill.isPending}
                        onClick={() =>
                          deleteSkill.mutate(skill.id, {
                            onSuccess: () =>
                              toast.success(`Removed skill "${skill.name}"`),
                            onError: (err) => toast.error(err.message),
                          })
                        }
                      >
                        <Trash2 />
                      </Button>
                    )}
                  </div>
                }
              />
              );
            })
          )}
          {!canShare && skills.some((sk) => sk.scope === "workspace") && (
            <AdminOnlyNote className="px-4 py-2.5" />
          )}
        </SettingsCard>
      </SettingsSection>
      <ImportLocalDialog open={importOpen} onOpenChange={setImportOpen} />
    </SettingsPage>
  );
}
