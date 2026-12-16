import type * as React from "react";
import { CardEmpty, SectionLabel, SettingsCard } from "@ton618/ui";

/**
 * Captain settings › Automations. PLACEHOLDER owned by TON-168 (TH-2084), which ships the real
 * pane at this path with the same props; on merge, take TON-168's file.
 */
export function CaptainAutomationsPane(_props: { captainId: string; canEdit?: boolean }): React.JSX.Element {
  return (
    <section className="flex flex-col gap-2" data-slot="captain-automations-pane">
      <SectionLabel>Automations</SectionLabel>
      <SettingsCard>
        <CardEmpty>No automations yet</CardEmpty>
      </SettingsCard>
    </section>
  );
}
