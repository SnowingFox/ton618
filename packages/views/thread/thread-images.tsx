import * as React from "react";
import { useApi, useWorkspaceWsStatus, type Thread } from "@ton618/core";
import { MarkdownImageResolverProvider, threadImageUrl } from "@ton618/ui";

/** The captain whose Drive a thread's `drive://` images come from. */
export function driveCaptainId(thread: Pick<Thread, "id" | "isCaptain" | "integrationBotId" | "captainId"> | undefined): string | undefined {
  return thread?.isCaptain ? thread.id : thread?.integrationBotId || thread?.captainId;
}

/**
 * Images in one thread's messages: local paths (`![shot](/tmp/shot.png)`) load through that thread's
 * image endpoint, Drive URLs (`/api/drive/...`, `drive://...`) straight from Drive.
 */
export function ThreadImages({ threadId, captainId, children }: {
  threadId: string | undefined;
  captainId: string | undefined;
  children: React.ReactNode;
}): React.JSX.Element {
  const api = useApi();
  const resolve = React.useCallback(
    (src: string) => (threadId ? threadImageUrl(api.baseUrl, threadId, src, captainId) : null),
    [api.baseUrl, threadId, captainId],
  );
  // Images that failed while the server was down reload once the workspace socket reconnects
  const wsStatus = useWorkspaceWsStatus();
  const [retryKey, setRetryKey] = React.useState(0);
  const lastWsStatusRef = React.useRef(wsStatus);
  React.useEffect(() => {
    const prev = lastWsStatusRef.current;
    lastWsStatusRef.current = wsStatus;
    if (wsStatus === "connected" && prev !== "connected" && prev !== "idle") {
      setRetryKey((n) => n + 1);
    }
  }, [wsStatus]);
  return (
    <MarkdownImageResolverProvider resolve={resolve} retryKey={retryKey}>
      {children}
    </MarkdownImageResolverProvider>
  );
}
