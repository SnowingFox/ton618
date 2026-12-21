import * as React from "react";
import { queryKeys, useCore, useUpdateCaptain, type CaptainAvatar, type CaptainCard } from "@ton618/core";
import { toast } from "@ton618/ui";
import { resolveCaptainAvatar, withSky } from "./captain-avatar-model";
import {
  avatarWritePending,
  avatarWriter,
  chooseAvatar,
  subscribeAvatarWriters,
} from "./captain-avatar-writer";

type Raw = CaptainAvatar | null | undefined;

/** For tests: whether this captain still has an unacknowledged avatar choice. */
export const headerAvatarPending = avatarWritePending;

/**
 * The Settings header picture saves each pick at once. It shows the resolved drawing but
 * patches only what the person changed: a face pick sends that face, a sky pick keeps the
 * stored body (a legacy id stays that id), and a click on the current sky sends nothing
 * (TON-337).
 *
 * Writes go through one shared writer per captain (`captain-avatar-writer.ts`): one write in
 * flight, the latest pick wins, and a remounted header (another pane, Settings reopened)
 * picks up the pending choice instead of starting a second writer. Once the server
 * acknowledges the last write, the cached card takes over again.
 */
export function useHeaderAvatar(captain: CaptainCard) {
  const update = useUpdateCaptain();
  const { queryClient } = useCore();
  const writer = React.useSyncExternalStore(
    subscribeAvatarWriters,
    () => avatarWriter(captain.id),
    () => avatarWriter(captain.id),
  );
  const stored = captain.captainAvatar;

  const current: Raw = writer.choice ?? stored;
  const save = (avatar: CaptainAvatar) =>
    chooseAvatar(
      captain.id,
      avatar,
      // mutateAsync settles even after this header unmounts, so the shared loop keeps going.
      (next) => update.mutateAsync({ id: captain.id, patch: { avatar: next } }),
      (err) => toast.error(err.message || "Couldn’t change the picture"),
      // Put the acknowledged value in the cached card now, so releasing the pick never
      // flashes back to the old card while the list refetch is on its way.
      (savedAvatar) =>
        queryClient.setQueryData<CaptainCard[]>(queryKeys.captains.all, (list) =>
          list?.map((c) => (c.id === captain.id ? { ...c, captainAvatar: savedAvatar } : c))),
    );

  return {
    saved: resolveCaptainAvatar(stored, captain.id),
    shown: resolveCaptainAvatar(current, captain.id),
    onChange: save,
    onBackgroundChange(color: string) {
      // Build on what is on screen, so a second click on the same sky sends nothing.
      const next = withSky(current, captain.id, color);
      if (next) save(next);
    },
  };
}
