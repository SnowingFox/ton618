import * as React from "react";
import {
  isCloudSandboxTerminal,
  useCloudConfig,
  useCloudSandbox,
  useNodes,
  useThreadSandbox,
  type ExecutionTarget,
  type Thread,
} from "@ton618/core";
import { isDesktopMenuAvailable } from "./desktop-tab-model";
import { canOpenCloudShell, canOpenDeviceShell } from "./shell-model";
import { askForScreen } from "./screen-asks";
import { isShellTabId, type ShellTabId } from "./shell-tab-ids";
import {
  useWorkspacePanelStore,
  type WorkspacePanelDefaults,
  type WorkspacePanelTabId,
} from "./workspace-panel-store";

export interface UsePanelShellInput {
  mounted: boolean;
  threadId: string;
  thread?: Thread;
  isCloudThread: boolean;
  canEdit: boolean;
  shellReadOnly: boolean;
  activeTab: WorkspacePanelTabId;
  defaults: WorkspacePanelDefaults;
  targets?: readonly ExecutionTarget[];
}

export function usePanelShell({
  mounted,
  threadId,
  thread,
  isCloudThread,
  canEdit,
  shellReadOnly,
  activeTab,
  defaults,
  targets,
}: UsePanelShellInput) {
  const openShellTab = useWorkspacePanelStore((s) => s.openShellTab);
  const openDeviceShellTab = useWorkspacePanelStore((s) => s.openDeviceShellTab);
  const openDesktopTab = useWorkspacePanelStore((s) => s.openDesktopTab);
  const replaceShellTab = useWorkspacePanelStore((s) => s.replaceShellTab);
  const closeShellTab = useWorkspacePanelStore((s) => s.closeShellTab);

  /** Live cwd tooltips reported by Shell tabs ("Shell · /workspace"), keyed by `${threadId}:${tabId}`. */
  const [shellTooltips, setShellTooltips] = React.useState<Record<string, string>>({});
  /** Shell tabs activated at least once (`${threadId}:${tabId}`): inactive persisted tabs never connect in the background. */
  const [activatedShellKeys, setActivatedShellKeys] = React.useState<Record<string, true>>({});
  /** Explicit terminate hooks invoked only when the user closes a Shell tab with X, keyed by `${threadId}:${tabId}`. */
  const shellTerminateRef = React.useRef<Map<string, () => void>>(new Map());

  // Cloud sandbox + provider capabilities for Shell (TON-224) and Desktop (TON-225).
  const cloudConfigQuery = useCloudConfig({ enabled: mounted && isCloudThread });
  const threadSandboxQuery = useThreadSandbox(isCloudThread ? threadId : undefined, {
    enabled: mounted && isCloudThread,
  });
  const liveSandbox = threadSandboxQuery.data ?? null;
  const sandboxDetailQuery = useCloudSandbox(liveSandbox?.id, {
    enabled: mounted && isCloudThread && Boolean(liveSandbox?.id),
  });

  // Paired device / local node capabilities for Device Shell (TON-246).
  const nodesQuery = useNodes({
    enabled: mounted && !isCloudThread && Boolean(thread?.targetId),
  });
  const threadTarget = React.useMemo(
    () => (thread?.targetId ? targets?.find((t) => t.id === thread.targetId) : undefined),
    [thread?.targetId, targets],
  );
  const deviceNode = React.useMemo(() => {
    const nodeId = threadTarget?.nodeId?.trim();
    if (!nodeId || !nodesQuery.data?.length) return undefined;
    return nodesQuery.data.find((n) => n.id === nodeId);
  }, [threadTarget?.nodeId, nodesQuery.data]);

  const cloudShellAvailable = canOpenCloudShell({
    isCloud: isCloudThread,
    cloudConfig: cloudConfigQuery.data,
    sandboxProvider: sandboxDetailQuery.data?.provider,
    liveSandbox,
  });
  const deviceShellAvailable = canOpenDeviceShell({
    isCloud: isCloudThread,
    canEdit: !shellReadOnly,
    target: threadTarget,
    nodes: nodesQuery.data,
  });
  const shellAvailable = cloudShellAvailable || deviceShellAvailable;

  // Desktop stays strictly Cloud-only (TON-246: no remote desktop of paired devices).
  const desktopAvailable = isDesktopMenuAvailable({
    isCloud: isCloudThread,
    cloudConfig: cloudConfigQuery.data,
    sandboxProvider: sandboxDetailQuery.data?.provider,
    canEdit,
  });

  const handleOpenShell = React.useCallback(() => {
    if (isCloudThread) {
      const live = threadSandboxQuery.data;
      const liveId = live && !isCloudSandboxTerminal(live.state) ? live.id : null;
      askForScreen(threadId, "shell", liveId);
      openShellTab(threadId, liveId, defaults);
      return;
    }
    if (deviceNode?.id) {
      openDeviceShellTab(threadId, deviceNode.id, defaults);
    }
  }, [isCloudThread, threadSandboxQuery.data, openShellTab, deviceNode?.id, openDeviceShellTab, threadId, defaults]);

  const liveId = liveSandbox?.id ?? null;
  const handleOpenDesktop = React.useCallback(() => {
    askForScreen(threadId, "desktop", liveId);
    openDesktopTab(threadId, liveId, defaults);
  }, [openDesktopTab, threadId, liveId, defaults]);

  const handleShellSandboxResolved = React.useCallback(
    (fromTab: ShellTabId, sandboxId: string) => {
      replaceShellTab(threadId, fromTab, sandboxId, defaults);
    },
    [replaceShellTab, threadId, defaults],
  );

  const handleShellTooltipChange = React.useCallback(
    (tabId: ShellTabId, tooltip: string) => {
      const k = `${threadId}:${tabId}`;
      setShellTooltips((prev) => (prev[k] === tooltip ? prev : { ...prev, [k]: tooltip }));
    },
    [threadId],
  );

  const handleRegisterShellTerminate = React.useCallback(
    (tabId: ShellTabId, fn: (() => void) | null) => {
      const k = `${threadId}:${tabId}`;
      if (fn) shellTerminateRef.current.set(k, fn);
      else shellTerminateRef.current.delete(k);
    },
    [threadId],
  );

  const handleCloseShellTab = React.useCallback(
    (tab: ShellTabId) => {
      const k = `${threadId}:${tab}`;
      shellTerminateRef.current.get(k)?.();
      shellTerminateRef.current.delete(k);
      setShellTooltips((prev) => {
        if (!(k in prev)) return prev;
        const { [k]: _removed, ...rest } = prev;
        return rest;
      });
      setActivatedShellKeys((prev) => {
        if (!(k in prev)) return prev;
        const { [k]: _removed, ...rest } = prev;
        return rest;
      });
      closeShellTab(threadId, tab, defaults);
    },
    [threadId, closeShellTab, defaults],
  );

  // Mark a shell tab as activated only once the user selects it.
  React.useEffect(() => {
    if (!mounted || !isShellTabId(activeTab)) return;
    const k = `${threadId}:${activeTab}`;
    setActivatedShellKeys((prev) => (prev[k] ? prev : { ...prev, [k]: true }));
  }, [mounted, threadId, activeTab]);

  return {
    liveSandbox,
    sandboxLoaded: !threadSandboxQuery.isLoading,
    deviceNode,
    deviceOnline: deviceNode?.status === "online",
    deviceLoaded: !nodesQuery.isLoading,
    shellAvailable,
    desktopAvailable,
    shellTooltips,
    activatedShellKeys,
    handleOpenShell,
    handleOpenDesktop,
    handleShellSandboxResolved,
    handleShellTooltipChange,
    handleRegisterShellTerminate,
    handleCloseShellTab,
  };
}
