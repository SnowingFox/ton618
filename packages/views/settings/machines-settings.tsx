import type * as React from "react";
import { ArrowRight, Server } from "lucide-react";
import {
  useNodes,
  useTargets,
  useUpdateTarget,
  useCanChangeWorkspaceConfig,
} from "@ton618/core";
import {
  Badge,
  Button,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  toast,
} from "@ton618/ui";
import { useNavigation } from "../navigation";
import { AdminOnlyNote } from "../common/admin-only-note";
import { SettingsPageHeader } from "./settings-page-header";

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
      <SettingsPageHeader
        title="Machines"
        actions={
          <Button size="sm" variant="ghost" onClick={() => nav.push("/devices")}>
            <span>Manage devices</span>
            <ArrowRight />
          </Button>
        }
      />

      {targets.length > 0 && (
        <SettingsSection title="Targets">
          <SettingsCard>
            {targets.map((target) => (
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
            ))}
            {!isAdmin && targets.length > 1 && <AdminOnlyNote className="px-4 py-2.5" />}
          </SettingsCard>
        </SettingsSection>
      )}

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
