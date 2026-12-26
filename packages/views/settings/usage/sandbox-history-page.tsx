import * as React from "react";
import { Info } from "lucide-react";
import { Navigate } from "react-router-dom";
import { useCloudConfig } from "@ton618/core";
import { COPIES_NOTICE } from "@ton618/core/cloud/copies-notice";
import { Button, Popover, PopoverContent, PopoverTrigger } from "@ton618/ui";
import { SandboxDrawer } from "../../cloud/sandbox-drawer";
import { SandboxHistory, SandboxStateFilter, type SandboxFilterId } from "../../cloud/sandbox-history";
import { useNavigation } from "../../navigation";
import { SettingsPageHeader } from "../settings-page-header";
import { useCloudHere, useUsageRange } from "./use-usage-page";
import { USAGE_PATH, usageAddress } from "./usage-address";

/** Behind the Sandboxes tab: every sandbox the person had in this workspace, the newest first. */
export function SandboxHistoryPage(): React.JSX.Element | null {
  const nav = useNavigation();
  const here = useCloudHere();
  const [range] = useUsageRange({ page: "history" }); // for the way back
  const [filter, setFilter] = React.useState<SandboxFilterId>("all");
  const copies = useCloudConfig().data?.copies;
  const opened = nav.searchParams.get("sandbox");
  if (here === false) return <Navigate to={USAGE_PATH} replace />;
  if (!here) return null;
  return (
    <div data-slot="sandbox-history-page" className="@container flex min-w-0 flex-col gap-3">
      <SettingsPageHeader
        title="History"
        actions={
          <>
            {copies && (
              <Popover>
                <PopoverTrigger render={<Button variant="ghost" size="icon-xs" aria-label="Copies of your files" className="text-muted-foreground-2" />}><Info /></PopoverTrigger>
                <PopoverContent align="end" aria-label="Copies of your files" data-slot="cloud-copies-notice" className="max-h-(--available-height) w-80 max-w-[calc(100vw-2rem)] overflow-y-auto p-3.5 text-caption text-pretty text-muted-foreground-1">{COPIES_NOTICE.en}</PopoverContent>
              </Popover>
            )}
            <SandboxStateFilter value={filter} onChange={setFilter} />
          </>
        }
      />
      <SandboxHistory filter={filter} onOpen={(id) => nav.push(usageAddress({ range, page: "history", sandbox: id }))} />
      {opened && <SandboxDrawer sandboxId={opened} onClose={() => nav.replace(usageAddress({ range, page: "history" }))} />}
    </div>
  );
}
