import type * as React from "react";
import { ArrowRight, Server } from "lucide-react";
import {
  useNodes,
  useTargets,
  useUpdateTarget,
  useCanChangeWorkspaceConfig,
} from "@ton618/core";
import {
  Button,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  cn,
  toast,
} from "@ton618/ui";
import { useNavigation } from "../navigation";
import { AdminOnlyNote } from "../common/admin-only-note";
import { SettingsPage } from "./settings-page";

/** Settings → Devices: where new threads run. Adding and managing devices is the Devices page. */
export function DevicesSettings(): React.JSX.Element {
  const nav = useNavigation();
  const targetsQuery = useTargets();
  const nodesQuery = useNodes();
  const updateTarget = useUpdateTarget();
  // TON-126: the default target is where everyone's new threads land.
  const { canChange: isAdmin } = useCanChangeWorkspaceConfig();

  const targets = targetsQuery.data ?? [];
  const nodes = nodesQuery.data ?? [];

  return (
    <SettingsPage
      title="Devices"
      actions={
        <Button size="sm" variant="ghost" onClick={() => nav.push("/devices")}>
          <span>Manage</span>
          <ArrowRight />
        </Button>
      }
    >
        <SettingsCard>
          {targets.length === 0 ? (
            <p className="flex min-h-16 items-center px-4 py-3 text-label text-muted-foreground-2">No devices yet</p>
          ) : (
            targets.map((target) => (
              <SettingsRow
                key={target.id}
                icon={<Server className="size-4" />}
                title={target.name}
                description={target.ssh?.host || target.defaultCwd || undefined}
                control={
                  target.isDefault ? (
                    <span className="text-label text-muted-foreground-2">Default</span>
                  ) : !isAdmin ? undefined : (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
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
                      Make default
                    </Button>
                  )
                }
              />
            ))
          )}
          {!isAdmin && targets.length > 1 && <AdminOnlyNote className="px-4 py-2.5" />}
        </SettingsCard>

      {nodes.length > 0 && <SettingsSection title="Connected">
        <SettingsCard>
          {nodes.map((node) => (
            <SettingsRow
              key={node.id}
              title={node.name}
              description={node.hostname !== node.name ? node.hostname : undefined}
              control={
                <span className={cn("text-label capitalize", node.status === "online" ? "text-success" : "text-muted-foreground-2")}>{node.status}</span>
              }
            />
          ))}
        </SettingsCard>
      </SettingsSection>}
    </SettingsPage>
  );
}

