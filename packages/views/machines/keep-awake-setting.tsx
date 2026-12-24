import * as React from "react";
import { useNodes, useSetKeepAwake } from "@ton618/core";
import { SettingsRow, Switch, toast } from "@ton618/ui";
import { SettingsGroup } from "../common/settings-drawer";

/** The owner's switch for a Mac (TON-473). The server sends `keepAwake` to nobody else and for no other device. */
export function KeepAwakeSetting({ nodeId }: { nodeId: string }): React.JSX.Element | null {
  const saved = useNodes().data?.find((n) => n.id === nodeId)?.keepAwake;
  const save = useSetKeepAwake();
  if (saved === undefined) return null;
  return (
    <SettingsGroup label="Power">
      <SettingsRow
        title="Keep awake while agents work"
        description="Only on the charger. On battery the Mac sleeps as usual."
        control={
          <Switch
            aria-label="Keep awake while agents work"
            checked={save.isPending ? save.variables.on : saved}
            readOnly={save.isPending}
            onCheckedChange={(on) => {
              // Caught here and not in mutate's onError, which stays silent once the drawer is closed.
              save.mutateAsync({ nodeId, on }).catch(() => toast.error(`Couldn't turn it ${on ? "on" : "off"}. Try again.`));
            }}
          />
        }
      />
    </SettingsGroup>
  );
}
