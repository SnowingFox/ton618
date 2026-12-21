import * as React from "react";
import { useUpdateCaptain, type CaptainAvatar, type CaptainCard } from "@ton618/core";
import { toast } from "@ton618/ui";
import { resolveCaptainAvatar, withSky } from "./captain-avatar-model";

/**
 * The Settings header picture saves each pick at once. It shows the resolved drawing but
 * patches only what the person changed: a face pick sends that face, a sky pick keeps the
 * stored body (a legacy id stays that id), and a click on the current sky sends nothing
 * (TON-337).
 */
export function useHeaderAvatar(captain: CaptainCard) {
  const update = useUpdateCaptain();
  const stored = captain.captainAvatar;
  const storedKey = JSON.stringify(stored ?? null);
  // The last value sent, raw (a legacy id stays that id), until the refetched card has it.
  const [pending, setPending] = React.useState<CaptainAvatar | null | undefined>(stored);
  React.useEffect(() => setPending(JSON.parse(storedKey) as CaptainAvatar | null), [storedKey]);
  const saved = resolveCaptainAvatar(stored, captain.id);
  const shown = resolveCaptainAvatar(pending, captain.id);

  const save = (avatar: CaptainAvatar) => {
    setPending(avatar);
    update.mutate(
      { id: captain.id, patch: { avatar } },
      {
        onError: (err) => {
          setPending(stored);
          toast.error(err.message || "Couldn’t change the picture");
        },
      },
    );
  };

  return {
    saved,
    shown,
    onChange: save,
    onBackgroundChange(color: string) {
      // Compare with what is on screen, so a second click on the same sky sends nothing.
      const next = withSky(pending, captain.id, color);
      if (next) save(next);
    },
  };
}
