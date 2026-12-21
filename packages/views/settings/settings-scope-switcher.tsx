import * as React from "react";
import { Check, ChevronDown, CircleUser, Plus } from "lucide-react";
import { useSwitchWorkspace } from "@ton618/core";
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel,
  DropdownMenuSeparator, DropdownMenuTrigger, Pressable, Skeleton, cn, toast,
} from "@ton618/ui";
import { AppLink, useNavigation } from "../navigation";
import { CreateWorkspaceDialog } from "../shell/create-workspace-dialog";
import { settingsIndex, type SettingsScope } from "./settings-registry";
import type { useSettingsWorkspace } from "./settings-workspace";

export function WorkspaceBadge({ name, className }: { name: string; className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "inline-flex size-5 shrink-0 items-center justify-center rounded-[5px] bg-foreground/[0.07] text-micro font-semibold text-foreground",
        className,
      )}
    >
      {Array.from(name.trim())[0]?.toUpperCase()}
    </span>
  );
}

export function SettingsScopeSwitcher({
  scope, index, workspace,
}: {
  scope: SettingsScope;
  index: boolean;
  workspace: ReturnType<typeof useSettingsWorkspace>;
}): React.JSX.Element {
  const nav = useNavigation();
  const [createOpen, setCreateOpen] = React.useState(false);
  const switchWorkspace = useSwitchWorkspace();
  const { current, workspaces, loading } = workspace;
  const isWorkspace = scope === "workspace";
  const workspacePath = index ? settingsIndex("workspace") : "/settings/workspace";
  const showWorkspace = () => {
    if (!isWorkspace) nav.push(workspacePath);
  };
  const segment = "flex h-9 min-w-0 items-center justify-center gap-1.5 rounded-md px-2 transition-colors md:h-8 md:px-3";
  const selected = "bg-card text-foreground shadow-plate";

  return (
    <nav
      aria-label="Settings scope"
      className="desktop-no-drag flex min-w-0 max-w-full items-center gap-0.5 rounded-lg bg-secondary p-[3px] text-caption font-medium text-muted-foreground-1"
    >
      <AppLink
        to={index ? settingsIndex("account") : "/settings/account"}
        aria-current={!isWorkspace ? "true" : undefined}
        className={cn(segment, "shrink-0 hover:text-foreground", !isWorkspace && selected)}
      >
        <CircleUser className="size-4" />
        Account
      </AppLink>
      <div className={cn("flex min-w-0 items-center rounded-md", isWorkspace && selected)}>
        {!isWorkspace && (
          <AppLink
            to={workspacePath}
            className={cn(segment, "shrink-0 pr-0 hover:text-foreground md:pr-2")}
          >
            Workspace
          </AppLink>
        )}
        <DropdownMenu>
          <DropdownMenuTrigger
            disabled={switchWorkspace.isPending}
            render={
              <Pressable
                type="button"
                aria-label={current ? `Switch workspace, ${current.name}` : "Switch workspace"}
                aria-current={isWorkspace ? "true" : undefined}
                title={current?.name}
                className={cn(
                  segment,
                  "px-2 hover:bg-foreground/5 hover:text-foreground aria-expanded:bg-foreground/5 md:px-2",
                  isWorkspace && "md:pl-3",
                )}
              />
            }
          >
            {isWorkspace && <span className="mr-0.5 max-[380px]:hidden md:mr-2.5">Workspace</span>}
            <span aria-hidden="true" className="mr-0.5 h-4 w-px shrink-0 bg-border-2 max-md:hidden" />
            {loading ? (
              <Skeleton className="h-5 w-20" />
            ) : current ? (
              <>
                <WorkspaceBadge name={current.name} />
                <span className={cn("max-w-36 truncate", !isWorkspace && "max-[380px]:hidden")}>{current.name}</span>
              </>
            ) : (
              <span className="truncate">Select</span>
            )}
            <ChevronDown className="size-3.5 shrink-0 text-muted-foreground-2" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" sideOffset={8} className="w-60 max-w-[calc(100vw-2rem)]">
            <DropdownMenuLabel>Workspaces</DropdownMenuLabel>
            {workspaces.map((ws) => {
              const active = ws.id === workspace.id;
              const duplicate = workspaces.some((other) => other.id !== ws.id && other.name === ws.name);
              return (
                <DropdownMenuItem
                  key={ws.id}
                  className="min-h-10 md:min-h-9"
                  onClick={() => {
                    if (active) return showWorkspace();
                    switchWorkspace.mutate(ws.id, {
                      onSuccess: showWorkspace,
                      onError: (err) => toast.error(err.message),
                    });
                  }}
                >
                  <WorkspaceBadge name={ws.name} />
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="truncate" title={ws.name}>{ws.name}</span>
                    {duplicate && <span className="truncate text-micro text-muted-foreground-2">{ws.slug}</span>}
                  </span>
                  {active && <Check aria-label="Current workspace" className="size-3.5 text-foreground" />}
                </DropdownMenuItem>
              );
            })}
            <DropdownMenuSeparator />
            <DropdownMenuItem className="min-h-10 md:min-h-9" onClick={() => setCreateOpen(true)}>
              <Plus className="mx-0.5 size-4" />
              Create workspace
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <CreateWorkspaceDialog open={createOpen} onOpenChange={setCreateOpen} onCreated={showWorkspace} />
    </nav>
  );
}
