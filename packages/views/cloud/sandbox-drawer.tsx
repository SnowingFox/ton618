import type * as React from "react";
import { useCloudSandbox } from "@ton618/core";
import { Notice, NoticeAction, SideSheetBack, SideSheetBody, SideSheetClose, SideSheetHeader } from "@ton618/ui";
import { SettingsDrawerFrame } from "../common/settings-drawer";
import { useNow } from "../machines/use-live-ui";
import { CloudSandboxDetailSkeleton, CloudSandboxDetailView } from "./cloud-sandbox-detail";

/** One sandbox, over the page it was opened from. */
export function SandboxDrawer({ sandboxId, onClose }: { sandboxId: string; onClose: () => void }): React.JSX.Element {
  return (
    <SettingsDrawerFrame label="Sandbox details" onClose={onClose}>
      <SandboxDetails key={sandboxId} id={sandboxId} />
    </SettingsDrawerFrame>
  );
}

function SandboxDetails({ id }: { id: string }): React.JSX.Element {
  const query = useCloudSandbox(id);
  const now = useNow(1000, true);
  if (query.data) return <CloudSandboxDetailView detail={query.data} now={now} />;
  if (!query.isError) return <CloudSandboxDetailSkeleton />;
  return (
    <>
      <SideSheetHeader className="items-center">
        <SideSheetBack />
        <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground">Sandbox</span>
        <SideSheetClose />
      </SideSheetHeader>
      <SideSheetBody>
        <Notice form="block" className="py-10" details={[{ label: "Message", value: query.error.message }]} action={<NoticeAction onClick={() => void query.refetch()}>Try again</NoticeAction>}>
          This sandbox couldn't load, or it isn't yours to see.
        </Notice>
      </SideSheetBody>
    </>
  );
}
