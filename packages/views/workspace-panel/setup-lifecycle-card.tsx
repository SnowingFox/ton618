import * as React from "react";
import { Archive, ArrowDownLeft, Trash2 } from "lucide-react";
import { useThreadAccess, useUpdateCaptain, type Thread } from "@ton618/core";
import { Button, toast } from "@ton618/ui";
import { askToDeleteCaptain } from "../captains/delete-captain-question";
import { undelivered } from "../common/undelivered-messages";
import { useNavigation } from "../navigation";
import { useAfterAnswer } from "../navigation/page-at-click";

export interface SetupLifecycleCardProps {
  botId: string;
  /** Undefined until it has loaded. */
  bot?: Thread;
  onDemoted?: () => void;
}

export function SetupLifecycleCard({
  botId,
  bot,
  onDemoted,
}: SetupLifecycleCardProps): React.JSX.Element {
  const nav = useNavigation();
  const afterAnswer = useAfterAnswer();
  const updateCaptain = useUpdateCaptain();
  const access = useThreadAccess(bot);

  const [confirmDemote, setConfirmDemote] = React.useState(false);

  return (
    <section
      data-slot="setup-lifecycle-card"
      className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/55 p-3"
    >
      <span className="text-micro font-medium text-muted-foreground-2">
        Lifecycle
      </span>
      <div className="flex flex-wrap items-center gap-1.5">
        {confirmDemote ? (
          <div className="flex items-center gap-1">
            <Button
              type="button"
              variant="outline"
              size="xs"
              disabled={updateCaptain.isPending}
              onClick={() =>
                updateCaptain.mutate(
                  { id: botId, patch: { isCaptain: false } },
                  {
                    onSuccess: (card) => {
                      toast.success("Demoted to thread", undelivered(card));
                      setConfirmDemote(false);
                      if (onDemoted) onDemoted();
                      else nav.push(`/threads/${botId}`);
                    },
                    onError: (err) =>
                      toast.error(err.message || "Couldn't demote bot"),
                  },
                )
              }
            >
              Confirm demote
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => setConfirmDemote(false)}
            >
              Cancel
            </Button>
          </div>
        ) : (
          <Button
            type="button"
            variant="outline"
            size="xs"
            onClick={() => setConfirmDemote(true)}
          >
            <ArrowDownLeft className="size-3" />
            <span>Demote to thread</span>
          </Button>
        )}

        <Button
          type="button"
          variant="outline"
          size="xs"
          disabled={updateCaptain.isPending}
          onClick={() =>
            afterAnswer(updateCaptain.mutateAsync({ id: botId, patch: { archived: true } }), {
              done: (onPage, card) => {
                toast.success("Captain archived", undelivered(card));
                if (onPage) nav.push("/fleet");
              },
              failed: (err) => toast.error(err.message || "Couldn't archive captain"),
            })
          }
        >
          <Archive className="size-3" />
          <span>Archive</span>
        </Button>

        {access.canDelete && (
          <Button
            type="button"
            variant="destructiveGhost"
            size="xs"
            className="ml-auto"
            disabled={!bot}
            onClick={() => bot && askToDeleteCaptain(bot)}
          >
            <Trash2 className="size-3" />
            <span>Delete captain</span>
          </Button>
        )}
      </div>
    </section>
  );
}
