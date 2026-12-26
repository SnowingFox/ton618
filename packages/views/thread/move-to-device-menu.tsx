import * as React from "react";
import { Check, Cloud, Laptop, MonitorSmartphone, Server } from "lucide-react";
import { useTargets, useUpdateCaptain, useUpdateThread, type ExecutionTarget, type Thread } from "@ton618/core";
import {
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  toast,
} from "@ton618/ui";
import { openCaptainSettings } from "../captains/captain-settings-store";
import { moveToDeviceText } from "../cloud/carried-work-model";
import { useLeavingCloud } from "../cloud/use-leaving-cloud";
import { useProjectPlaces } from "../projects/use-project-places";

/** Devices a thread can move to: my devices and SSH hosts (cloud machines are not targets here). */
export function movableDevices(targets: readonly ExecutionTarget[]): ExecutionTarget[] {
  return targets.filter((t) => !t.machineId && (t.kind === "local" || t.kind === "ssh"));
}

/**
 * Move to a device ›: the caller's devices and SSH hosts, the current one checked. Picking one
 * moves the thread (PATCH targetId; a captain moves through its own update so its crew config is
 * untouched). Disabled while a turn runs (the server refuses with thread_running too).
 */
export function MoveToDeviceSub({ thread, isStreaming }: { thread: Thread; isStreaming: boolean }): React.JSX.Element {
  const targetsQuery = useTargets();
  const updateThread = useUpdateThread();
  const updateCaptain = useUpdateCaptain();
  const devices = movableDevices(targetsQuery.data ?? []);
  const { problemAt } = useProjectPlaces(thread.projectId);
  const { leaving, changes, again } = useLeavingCloud(thread);
  const stays = leaving === "stays" ? moveToDeviceText(changes, false).replace(/\.$/, "") : devices.map(problemAt).find(Boolean);
  const pending = updateThread.isPending || updateCaptain.isPending;

  const move = (t: ExecutionTarget) => {
    if (t.id === thread.targetId || pending || leaving !== "allowed") return;
    const done = {
      onSuccess: () => toast.success(`Moved to ${t.name}`),
      onError: (err: Error) => toast.error(err.message),
    };
    if (thread.isCaptain) updateCaptain.mutate({ id: thread.id, patch: { targetId: t.id } }, done);
    else updateThread.mutate({ id: thread.id, patch: { targetId: t.id } }, done);
  };

  return (
    <DropdownMenuSub>
      <DropdownMenuSubTrigger data-slot="move-to-device-item" disabled={isStreaming}>
        <MonitorSmartphone />
        <span className="flex-1">Move to a device</span>
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="w-56">
        {isStreaming ? (
          <DropdownMenuLabel>Wait for the turn to finish</DropdownMenuLabel>
        ) : targetsQuery.isLoading ? (
          <DropdownMenuLabel>Loading devices…</DropdownMenuLabel>
        ) : devices.length === 0 ? (
          <DropdownMenuLabel>No devices yet</DropdownMenuLabel>
        ) : (
          devices.map((t) => {
            const current = t.id === thread.targetId;
            const Icon = t.kind === "ssh" ? Server : Laptop;
            return (
              <DropdownMenuItem key={t.id} onClick={() => move(t)} disabled={!current && (leaving !== "allowed" || t.status !== "online" || Boolean(problemAt(t)))}>
                <Icon />
                <span className="min-w-0 flex-1 truncate">{t.name}</span>
                {current ? (
                  <Check className="size-3.5 text-foreground" />
                ) : t.status !== "online" ? (
                  <DropdownMenuShortcut>Offline</DropdownMenuShortcut>
                ) : null}
              </DropdownMenuItem>
            );
          })
        )}
        {leaving === "unknown" && !isStreaming && <DropdownMenuItem closeOnClick={false} onClick={again}>Couldn't check this thread. Try again</DropdownMenuItem>}
        {stays && !isStreaming && <DropdownMenuLabel data-slot="move-stays" className="whitespace-normal">{stays}.</DropdownMenuLabel>}
        {thread.isCaptain && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => openCaptainSettings(thread.id, "environment")}>
              <Cloud />
              <span>Cloud and crew settings</span>
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  );
}
