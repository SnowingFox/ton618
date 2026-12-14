import type * as React from "react";
import { ArrowRight, Server } from "lucide-react";
import {
  useNodes,
  useTargets,
  useThemeStore,
  useUpdatePreferences,
  useUpdateTarget,
  useCanChangeWorkspaceConfig,
} from "@ton618/core";
import {
  Badge,
  Button,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  cn,
  toast,
} from "@ton618/ui";
import { useNavigation } from "../navigation";
import { AdminOnlyNote } from "../common/admin-only-note";

export function MachinesSettings(): React.JSX.Element {
  const nav = useNavigation();
  const targetsQuery = useTargets();
  const nodesQuery = useNodes();
  const updateTarget = useUpdateTarget();
  // TON-126: the default target is where everyone's new threads land.
  const { canChange: isAdmin } = useCanChangeWorkspaceConfig();

  const targets = targetsQuery.data ?? [];
  const nodes = nodesQuery.data ?? [];

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex flex-col gap-1">
          <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">
            Machines
          </h1>
          <p className="text-caption text-muted-foreground-2">
            Choose the default execution target and inspect connected daemon
            nodes. Cloud machines, devboxes and paired devices live on the
            Machines page.
          </p>
        </div>

        <Button size="sm" variant="outline" onClick={() => nav.push("/devices")}>
          <span>Manage devices</span>
          <ArrowRight className="size-3.5" />
        </Button>
      </div>

      <SettingsSection title="Targets">
        <SettingsCard>
          {targets.length === 0 ? (
            <div className="px-4 py-8 text-center text-caption text-muted-foreground-2">
              No execution targets configured.
            </div>
          ) : (
            targets.map((target) => (
              <SettingsRow
                key={target.id}
                icon={<Server className="size-4" />}
                title={
                  <span className="inline-flex items-center gap-2">
                    <span>{target.name}</span>
                    <Badge variant="outline" className="font-mono text-[10px]">
                      {target.kind}
                    </Badge>
                  </span>
                }
                description={target.defaultCwd || target.ssh?.host || "Target"}
                control={
                  target.isDefault ? (
                    <Badge variant="secondary">Default</Badge>
                  ) : !isAdmin ? undefined : (
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      onClick={() =>
                        updateTarget.mutate(
                          { id: target.id, patch: { isDefault: true } },
                          {
                            onSuccess: () =>
                              toast.success(`Set "${target.name}" as default`),
                            onError: (err) => toast.error(err.message),
                          },
                        )
                      }
                    >
                      Set default
                    </Button>
                  )
                }
              />
            ))
          )}
          {!isAdmin && targets.length > 1 && <AdminOnlyNote className="px-4 py-2.5" />}
        </SettingsCard>
      </SettingsSection>

      <SettingsSection title="Nodes">
        <SettingsCard>
          {nodes.map((node) => (
            <SettingsRow
              key={node.id}
              title={node.name}
              description={`${node.hostname} · ${node.os}/${node.arch}`}
              control={
                <Badge
                  variant="secondary"
                  className={
                    node.status === "online"
                      ? "bg-success/15 text-success"
                      : "bg-secondary text-muted-foreground-2"
                  }
                >
                  {node.status}
                </Badge>
              }
            />
          ))}
        </SettingsCard>
      </SettingsSection>
    </div>
  );
}

export function GitSettings(): React.JSX.Element {
  const diffView = useThemeStore((s) => s.diffView);
  const setDiffView = useThemeStore((s) => s.setDiffView);
  const diffColors = useThemeStore((s) => s.diffColors);
  const setDiffColors = useThemeStore((s) => s.setDiffColors);
  const updatePrefs = useUpdatePreferences();

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">
          Git & Worktrees
        </h1>
        <p className="text-caption text-muted-foreground-2">
          Diff viewer layout, color accessibility, and worktree isolation notes.
        </p>
      </div>

      <SettingsSection title="Diff Presentation">
        <SettingsCard>
          <SettingsRow
            title="Default diff layout"
            description="Choose unified or side-by-side split patch rendering."
            control={
              <div className="inline-flex rounded-md bg-secondary p-0.5">
                {(["unified", "split"] as const).map((opt) => (
                  <button
                    key={opt}
                    type="button"
                    onClick={() => {
                      setDiffView(opt);
                      updatePrefs.mutate({ diffView: opt });
                    }}
                    className={cn(
                      "h-7 cursor-pointer rounded-[calc(var(--radius-button)-2px)] px-3 text-caption font-medium capitalize transition-colors",
                      diffView === opt
                        ? "bg-card text-foreground shadow-plate"
                        : "text-muted-foreground-1 hover:text-foreground",
                    )}
                  >
                    {opt}
                  </button>
                ))}
              </div>
            }
          />

          <SettingsRow
            title="Diff color palette"
            description="Red/Green default or Blue/Orange colorblind-safe contrast."
            control={
              <div className="inline-flex rounded-md bg-secondary p-0.5">
                {(
                  [
                    { id: "red-green", label: "Red / Green" },
                    { id: "blue-orange", label: "Blue / Orange" },
                  ] as const
                ).map((opt) => (
                  <button
                    key={opt.id}
                    type="button"
                    onClick={() => {
                      setDiffColors(opt.id);
                      updatePrefs.mutate({ diffColors: opt.id });
                    }}
                    className={cn(
                      "h-7 cursor-pointer rounded-[calc(var(--radius-button)-2px)] px-2.5 text-caption font-medium transition-colors",
                      diffColors === opt.id
                        ? "bg-card text-foreground shadow-plate"
                        : "text-muted-foreground-1 hover:text-foreground",
                    )}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            }
          />
        </SettingsCard>
      </SettingsSection>

      <SettingsSection title="Worktree Isolation">
        <SettingsCard>
          <SettingsRow
            title="Per-thread git worktrees"
            description="Pick a branch or an isolated worktree from the Home branch selector (git repositories only; plain folders run in place)."
            control={<Badge variant="secondary">Per-thread</Badge>}
          />
        </SettingsCard>
      </SettingsSection>
    </div>
  );
}
