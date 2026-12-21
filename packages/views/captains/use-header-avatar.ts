import * as React from "react";
import { useUpdateCaptain, type CaptainAvatar, type CaptainCard } from "@ton618/core";
import { toast } from "@ton618/ui";
import { resolveCaptainAvatar, withSky } from "./captain-avatar-model";

type Raw = CaptainAvatar | null | undefined;

const sameAvatar = (a: Raw, b: Raw) =>
  (a?.kind ?? "") === (b?.kind ?? "") && (a?.value ?? "") === (b?.value ?? "")
  && (a?.background ?? "") === (b?.background ?? "");

/**
 * The Settings header picture saves each pick at once. It shows the resolved drawing but
 * patches only what the person changed: a face pick sends that face, a sky pick keeps the
 * stored body (a legacy id stays that id), and a click on the current sky sends nothing
 * (TON-337).
 *
 * Quick picks are serialized: one write is in flight, and only the latest choice waits
 * behind it. The latest choice keeps showing until the refreshed card carries exactly it,
 * so a captain-list refresh from an earlier write can never replace a newer pick, and the
 * tile never flashes back while the last refresh is on its way.
 */
export function useHeaderAvatar(captain: CaptainCard) {
  const update = useUpdateCaptain();
  const stored = captain.captainAvatar;
  // The person's latest choice, raw, held until the refreshed card shows exactly it.
  const [choice, setChoice] = React.useState<CaptainAvatar | null>(null);
  const queue = React.useRef({ inFlight: false, next: null as CaptainAvatar | null });
  const [writing, setWriting] = React.useState(false);
  const caughtUp = choice !== null && !writing && sameAvatar(stored, choice);
  React.useEffect(() => {
    if (caughtUp) setChoice(null);
  }, [caughtUp]);

  const current: Raw = choice ?? stored;
  const saved = resolveCaptainAvatar(stored, captain.id);
  const shown = resolveCaptainAvatar(current, captain.id);

  // One loop drains the queue. It awaits mutateAsync, whose promise settles even after the
  // header unmounts (callbacks passed to mutate() would be dropped), so closing Settings
  // mid-write still saves the last pick.
  const drain = async (first: CaptainAvatar) => {
    const q = queue.current;
    q.inFlight = true;
    setWriting(true);
    let avatar: CaptainAvatar | null = first;
    try {
      while (avatar) {
        await update.mutateAsync({ id: captain.id, patch: { avatar } });
        avatar = q.next;
        q.next = null;
      }
    } catch (err) {
      // Drop anything still queued: it was built on top of the choice that failed.
      q.next = null;
      setChoice(null);
      toast.error((err as Error).message || "Couldn’t change the picture");
    } finally {
      q.inFlight = false;
      setWriting(false);
    }
  };

  const save = (avatar: CaptainAvatar) => {
    setChoice(avatar);
    if (queue.current.inFlight) queue.current.next = avatar;
    else void drain(avatar);
  };

  return {
    saved,
    shown,
    onChange: save,
    onBackgroundChange(color: string) {
      // Build on what is on screen, so a second click on the same sky sends nothing.
      const next = withSky(current, captain.id, color);
      if (next) save(next);
    },
  };
}
