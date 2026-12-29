import * as React from "react";
import { Check, ChevronsUpDown, Plus } from "lucide-react";
import { useSwitchWorkspace } from "@ton618/core";
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger,
  Pressable, Skeleton, cn, toast,
} from "@ton618/ui";
import { CreateWorkspaceDialog } from "../shell/create-workspace-dialog";
import { SettingsAvatar, WorkspaceBadge } from "./settings-identity";
import { useSettingsWorkspace } from "./settings-workspace";

/** Who is signed in and which organization is open. Another one can be chosen without leaving the page. */
export function SettingsAccountRow({ touch = false }: { touch?: boolean }): React.JSX.Element {
  const [createOpen, setCreateOpen] = React.useState(false);
  const switchWorkspace = useSwitchWorkspace();
  const { id, current, workspaces, loading, me } = useSettingsWorkspace();
  const name = me?.name || me?.githubLogin || me?.email || "You";

  return (
    <div className={cn("shrink-0 border-t-[0.5px] border-border-1 p-2", touch && "pb-[max(0.5rem,env(safe-area-inset-bottom))]")}>
      <DropdownMenu>
        <DropdownMenuTrigger
          disabled={switchWorkspace.isPending}
          render={
            <Pressable
              type="button"
              aria-label={current ? `Switch organization, ${current.name}` : "Switch organization"}
              className="flex h-10 w-full min-w-0 items-center gap-2 rounded-[6px] px-1.5 text-left outline-none transition-colors duration-100 hover:bg-row-hover focus-visible:ring-2 focus-visible:ring-ring/25 focus-visible:ring-inset aria-expanded:bg-row-active motion-reduce:transition-none"
            />
          }
        >
          <SettingsAvatar person={me} size={28} />
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="truncate text-caption font-medium text-foreground">{name}</span>
            {loading ? (
              <Skeleton className="my-0.5 h-2.5 w-20 rounded-[3px]" />
            ) : (
              <span className="truncate text-micro text-muted-foreground-2">{current?.name ?? "No organization"}</span>
            )}
          </span>
          <ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground-3" strokeWidth={1.75} />
        </DropdownMenuTrigger>
        <DropdownMenuContent side="top" align="start" sideOffset={6} className="w-60 max-w-[calc(100vw-1rem)]">
          <DropdownMenuLabel>Organizations</DropdownMenuLabel>
          {workspaces.map((ws) => {
            const active = ws.id === id;
            const duplicate = workspaces.some((other) => other.id !== ws.id && other.name === ws.name);
            return (
              <DropdownMenuItem
                key={ws.id}
                onClick={() => {
                  if (!active) switchWorkspace.mutate(ws.id, { onError: (err) => toast.error(err.message) });
                }}
              >
                <WorkspaceBadge workspace={ws} />
                <span className="truncate" title={ws.name}>{ws.name}</span>
                {duplicate && <span className="truncate text-micro text-muted-foreground-2" title={ws.slug}>{ws.slug}</span>}
                {active && <Check aria-label="Current organization" className="ml-auto size-3.5 text-foreground" />}
              </DropdownMenuItem>
            );
          })}
          <DropdownMenuSeparator />
          <DropdownMenuItem onClick={() => setCreateOpen(true)}>
            <Plus />
            <span>New organization</span>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <CreateWorkspaceDialog open={createOpen} onOpenChange={setCreateOpen} onCreated={() => undefined} />
    </div>
  );
}
