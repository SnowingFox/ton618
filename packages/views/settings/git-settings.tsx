import type * as React from "react";
import { SettingsCard, SettingsRow, buttonVariants } from "@ton618/ui";
import { AppLink } from "../navigation";
import { SettingsPage } from "./settings-page";

/** Settings → Git. */
export function GitSettings(): React.JSX.Element {
  return (
    <SettingsPage title="Git">
      <SettingsCard>
        <SettingsRow
          title="Worktrees"
          description="Chosen per thread, next to the branch"
          control={<AppLink to="/new" className={buttonVariants({ size: "sm", variant: "outline" })}>New thread</AppLink>}
        />
        <SettingsRow
          title="Diffs"
          description="Layout and colors"
          control={<AppLink to="/settings/appearance" className={buttonVariants({ size: "sm", variant: "outline" })}>Appearance</AppLink>}
        />
        <SettingsRow
          title="Accounts"
          description="Who agents push as"
          control={<AppLink to="/settings/account/integrations" className={buttonVariants({ size: "sm", variant: "outline" })}>Integrations</AppLink>}
        />
      </SettingsCard>
    </SettingsPage>
  );
}
