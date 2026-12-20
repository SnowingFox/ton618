import * as React from "react";
import { Archive, ArrowDownLeft, Trash2 } from "lucide-react";
import { useDeleteBot, useUpdateCaptain } from "@ton618/core";
import { Button, toast } from "@ton618/ui";
import { useNavigation } from "../navigation";

export interface SetupLifecycleCardProps {
  botId: string;
  onDeleted?: () => void;
  onDemoted?: () => void;
}

export function SetupLifecycleCard({
  botId,
  onDeleted,
  onDemoted,
}: SetupLifecycleCardProps): React.JSX.Element {
  const nav = useNavigation();
  const updateCaptain = useUpdateCaptain();
  const deleteBot = useDeleteBot();

  const [confirmDemote, setConfirmDemote] = React.useState(false);
  const [confirmDelete, setConfirmDelete] = React.useState(false);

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
                    onSuccess: () => {
                      toast.success("Demoted to thread");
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
            onClick={() => {
              setConfirmDelete(false);
              setConfirmDemote(true);
            }}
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
            updateCaptain.mutate(
              { id: botId, patch: { archived: true } },
              {
                onSuccess: () => {
                  toast.success("Captain archived");
                  if (onDeleted) onDeleted();
                  else nav.push("/fleet");
                },
                onError: (err) => toast.error(err.message || "Couldn't archive captain"),
              },
            )
          }
        >
          <Archive className="size-3" />
          <span>Archive</span>
        </Button>

        {confirmDelete ? (
          <div className="ml-auto flex items-center gap-1">
            <Button
              type="button"
              variant="destructive"
              size="xs"
              disabled={deleteBot.isPending}
              onClick={() =>
                deleteBot.mutate(botId, {
                  onSuccess: () => {
                    toast.success("Captain deleted");
                    if (onDeleted) onDeleted();
                    else nav.push("/fleet");
                  },
                  onError: (err) =>
                    toast.error(err.message || "Couldn't delete bot"),
                })
              }
            >
              {deleteBot.isPending ? "Deleting…" : "Confirm delete"}
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => setConfirmDelete(false)}
            >
              Cancel
            </Button>
          </div>
        ) : (
          <Button
            type="button"
            variant="destructiveGhost"
            size="xs"
            className="ml-auto"
            onClick={() => {
              setConfirmDemote(false);
              setConfirmDelete(true);
            }}
          >
            <Trash2 className="size-3" />
            <span>Delete bot</span>
          </Button>
        )}
      </div>
    </section>
  );
}
