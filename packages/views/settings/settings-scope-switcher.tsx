import * as React from "react";
import { Check, ChevronDown, Plus } from "lucide-react";
import { useSwitchWorkspace } from "@ton618/core";
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel,
  DropdownMenuSeparator, DropdownMenuTrigger, Pressable, Skeleton, cn, toast,
} from "@ton618/ui";
import { AppLink, useNavigation } from "../navigation";
import { CreateWorkspaceDialog } from "../shell/create-workspace-dialog";
import { SettingsAvatar, WorkspaceBadge } from "./settings-identity";
import { settingsIndex, type SettingsScope } from "./settings-registry";
import type { useSettingsWorkspace } from "./settings-workspace";

const segment = "flex h-full min-w-0 items-center justify-center gap-1.5 rounded-[6px] border-[0.5px] border-transparent transition-[background-color,border-color,box-shadow,color] duration-fast ease-out-quint motion-reduce:transition-none";
const selected = "border-border-1 bg-card text-foreground shadow-plate dark:shadow-[var(--sh-plate),inset_0_1px_0_rgb(255_255_255/0.04)]";
const menuRow = "h-9 min-h-0 rounded-[5px] py-0 text-[13px] font-normal md:h-8 pointer-coarse:h-9";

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
  const { current, workspaces, loading, me } = workspace;
  const isWorkspace = scope === "workspace";
  const workspacePath = index ? settingsIndex("workspace") : "/settings/workspace";
  const showWorkspace = () => {
    if (!isWorkspace) nav.push(workspacePath);
  };
  const identity = loading ? (
    <Skeleton className="h-4 w-20" />
  ) : current ? (
    <>
      <WorkspaceBadge name={current.name} />
      <span className="max-w-40 truncate">{current.name}</span>
    </>
  ) : (
    <span className="truncate">Select workspace</span>
  );

  return (
    <nav
      aria-label="Settings scope"
      className="desktop-no-drag flex h-11 min-w-0 max-w-full items-center gap-0.5 rounded-[8px] border-[0.5px] border-border-1 bg-secondary/75 p-[2px] text-[12.5px] font-medium tracking-[-0.01em] text-muted-foreground-1 md:h-8"
    >
      <AppLink
        to={index ? settingsIndex("account") : "/settings/account"}
        aria-current={!isWorkspace ? "true" : undefined}
        className={cn(segment, "shrink-0 px-2.5 hover:text-foreground", !isWorkspace && selected)}
      >
        <SettingsAvatar person={me} size={16} />
        Account
      </AppLink>
      <div className={cn(segment, "gap-0", isWorkspace && selected)}>
        {!isWorkspace && (
          <AppLink
            to={workspacePath}
            aria-label={current ? `Workspace settings, ${current.name}` : "Workspace settings"}
            title={current?.name}
            className="flex h-full min-w-0 items-center gap-1.5 rounded-[5px] pl-2.5 hover:text-foreground"
          >
            {identity}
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
                title="Switch workspace"
                className={cn(
                  "flex h-full items-center rounded-[5px] transition-colors motion-reduce:transition-none",
                  isWorkspace ? "min-w-0 pl-2.5 text-foreground" : "shrink-0 hover:bg-row-hover",
                )}
              />
            }
          >
            {isWorkspace && <span className="flex min-w-0 items-center gap-1.5">{identity}</span>}
            <span className="grid h-full w-10 shrink-0 place-items-center md:w-[26px]">
              <ChevronDown className="size-3 text-muted-foreground-2" />
            </span>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" sideOffset={10} className="w-[232px] max-w-[calc(100vw-2rem)] rounded-[8px]">
            <DropdownMenuLabel className="h-6 text-[11px] font-normal">Workspaces</DropdownMenuLabel>
            {workspaces.map((ws) => {
              const active = ws.id === workspace.id;
              const duplicate = workspaces.some((other) => other.id !== ws.id && other.name === ws.name);
              return (
                <DropdownMenuItem
                  key={ws.id}
                  className={cn(menuRow, active && "font-medium")}
                  onClick={() => {
                    if (active) return showWorkspace();
                    switchWorkspace.mutate(ws.id, {
                      onSuccess: showWorkspace,
                      onError: (err) => toast.error(err.message),
                    });
                  }}
                >
                  <WorkspaceBadge name={ws.name} />
                  <span className="truncate" title={ws.name}>{ws.name}</span>
                  {duplicate && (
                    <span className="truncate text-[11px] font-normal text-muted-foreground-2" title={ws.slug}>{ws.slug}</span>
                  )}
                  {active && <Check aria-label="Current workspace" className="ml-auto size-[13px] text-foreground" />}
                </DropdownMenuItem>
              );
            })}
            <DropdownMenuSeparator />
            <DropdownMenuItem className={menuRow} onClick={() => setCreateOpen(true)}>
              <Plus className="mx-0.5 size-3.5" />
              Create workspace
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <CreateWorkspaceDialog open={createOpen} onOpenChange={setCreateOpen} onCreated={showWorkspace} />
    </nav>
  );
}
