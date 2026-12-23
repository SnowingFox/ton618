import * as React from "react";
import { usePlatform, usePreferences, useUpdatePreferences } from "@ton618/core";
import { Button, SettingsCard, SettingsRow, SettingsSection, Skeleton, Switch, toast } from "@ton618/ui";

/** The person's switch for ads (TON-409). Only on a site that has ads, so nowhere else is there a row. */
export function AnswerAdsSetting(): React.JSX.Element | null {
  const { answerAds } = usePlatform();
  return answerAds?.live || answerAds?.sample ? <AnswerAdsSection /> : null;
}

function AnswerAdsSection(): React.JSX.Element {
  const prefs = usePreferences();
  const save = useUpdatePreferences();
  const saved = prefs.data?.answerAds;

  return (
    <SettingsSection title="Ads">
      <SettingsCard>
        <SettingsRow
          title="Ads above the message box"
          description="Off hides every ad on this site, sample ads too, on all your devices."
          control={
            saved !== undefined ? (
              <Switch
                aria-label="Ads above the message box"
                checked={save.isPending ? (save.variables.answerAds ?? saved) : saved}
                readOnly={save.isPending}
                onCheckedChange={(next) => {
                  // Caught here and not in mutate's onError, which stays silent once this page is left.
                  save.mutateAsync({ answerAds: next }).catch(() => toast.error(`Couldn't turn ads ${next ? "on" : "off"}. Try again.`));
                }}
              />
            ) : prefs.isError ? (
              <Button type="button" variant="outline" size="xs" onClick={() => void prefs.refetch()}>
                Retry
              </Button>
            ) : (
              <Skeleton className="h-4 w-7 rounded-full" />
            )
          }
        />
      </SettingsCard>
    </SettingsSection>
  );
}
