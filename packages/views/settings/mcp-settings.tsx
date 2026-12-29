import * as React from "react";
import { Download, Plus, Trash2 } from "lucide-react";
import { useCanChangeWorkspaceConfig, useDeleteMcpServer, useMcpServers } from "@ton618/core";
import { Button, SettingsCard, SettingsRow, toast } from "@ton618/ui";
import { AdminOnlyNote } from "../common/admin-only-note";
import { AddMcpServerDialog } from "./add-mcp-server-dialog";
import { ImportLocalDialog } from "./import-local-dialog";
import { SettingsPage } from "./settings-page";
import { SettingsRowsSkeleton } from "./settings-rows-skeleton";

/** Personal MCP rows run only in their owner's turns; everything else is shared config. */
function isPersonalScope(scope: string | undefined): boolean {
  return scope === "personal" || scope === "user";
}

/** Settings → MCP: the servers whose tools agents can use. */
export function McpSettings(): React.JSX.Element {
  const mcpQuery = useMcpServers();
  const deleteMcp = useDeleteMcpServer();
  // TON-126: shared servers run in every member's turns; members add personal ones.
  const { canChange: canShare } = useCanChangeWorkspaceConfig();
  const [addOpen, setAddOpen] = React.useState(false);
  const [importOpen, setImportOpen] = React.useState(false);
  const servers = mcpQuery.data ?? [];

  return (
    <SettingsPage
      title="MCP"
      actions={
        <>
          <Button variant="ghost" size="sm" onClick={() => setImportOpen(true)}>
            <Download />
            <span>Import</span>
          </Button>
          <Button variant="outline" size="sm" onClick={() => setAddOpen(true)}>
            <Plus />
            <span>Add server</span>
          </Button>
        </>
      }
    >
      <SettingsCard>
        {mcpQuery.isLoading ? (
          <SettingsRowsSkeleton count={2} />
        ) : servers.length === 0 ? (
          <p className="flex min-h-16 items-center px-4 py-3 text-label text-muted-foreground-2">No servers yet</p>
        ) : (
          servers.map((srv) => {
            const locked = !isPersonalScope(srv.scope) && !canShare;
            return (
            <SettingsRow
              key={srv.id}
              title={srv.name}
              description={
                <span className="block truncate">
                  {isPersonalScope(srv.scope) ? "Only you" : "Everyone"}
                  {" · "}
                  {srv.transport === "stdio" ? `${srv.command ?? ""} ${(srv.args ?? []).join(" ")}`.trim() : srv.url}
                </span>
              }
              control={
                locked ? undefined : (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                      className="-mr-1.5 text-muted-foreground-2"
                    aria-label={`Remove ${srv.name}`}
                    onClick={() =>
                      deleteMcp.mutate(srv.id, {
                        onSuccess: () => toast.success(`Removed "${srv.name}"`),
                        onError: (err) => toast.error(err.message),
                      })
                    }
                  >
                    <Trash2 />
                  </Button>
                )
              }
            />
            );
          })
        )}
        {!canShare && servers.some((srv) => !isPersonalScope(srv.scope)) && (
          <AdminOnlyNote className="px-4 py-2.5" />
        )}
      </SettingsCard>
      <AddMcpServerDialog open={addOpen} onOpenChange={setAddOpen} />
      <ImportLocalDialog open={importOpen} onOpenChange={setImportOpen} />
    </SettingsPage>
  );
}
