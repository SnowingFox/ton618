import * as React from "react";
import { useUpdateCaptain, type CaptainAvatar, type CaptainCard } from "@ton618/core";
import { toast } from "@ton618/ui";
import { resolveCaptainAvatar, withSky } from "./captain-avatar-model";
import {
  avatarWritePending,
  avatarWriter,
  chooseAvatar,
  releaseAvatarChoice,
  subscribeAvatarWriters,
} from "./captain-avatar-writer";

type Raw = CaptainAvatar | null | undefined;

const sameAvatar = (a: Raw, b: Raw) =>
  (a?.kind ?? "") === (b?.kind ?? "") && (a?.value ?? "") === (b?.value ?? "")
  && (a?.background ?? "") === (b?.background ?? "");

/** For tests: whether this captain still has an unsaved or unconfirmed avatar choice. */
export const headerAvatarPending = avatarWritePending;

/**
 * The Settings header picture saves each pick at once. It shows the resolved drawing but
 * patches only what the person changed: a face pick sends that face, a sky pick keeps the
 * stored body (a legacy id stays that id), and a click on the current sky sends nothing
 * (TON-337).
 *
 * Writes go through one shared writer per captain (`captain-avatar-writer.ts`): one write in
 * flight, the latest pick wins, and a remounted header (another pane, Settings reopened)
 * picks up the pending choice instead of starting a second writer. The choice keeps showing
 * until the refreshed card carries exactly it.
 */
export function useHeaderAvatar(captain: CaptainCard) {
  const update = useUpdateCaptain();
  const writer = React.useSyncExternalStore(
    subscribeAvatarWriters,
    () => avatarWriter(captain.id),
    () => avatarWriter(captain.id),
  );
  const stored = captain.captainAvatar;
  const caughtUp = writer.choice !== null && !writer.writing && !writer.next && sameAvatar(stored, writer.choice);
  React.useEffect(() => {
    if (caughtUp) releaseAvatarChoice(captain.id);
  }, [caughtUp, captain.id]);

  const current: Raw = writer.choice ?? stored;
  const save = (avatar: CaptainAvatar) =>
    chooseAvatar(
      captain.id,
      avatar,
      // mutateAsync settles even after this header unmounts, so the shared loop keeps going.
      (next) => update.mutateAsync({ id: captain.id, patch: { avatar: next } }),
      (err) => toast.error(err.message || "Couldn’t change the picture"),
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
