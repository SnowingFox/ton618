import * as React from "react";
import type { CaptainAvatar } from "@ton618/core";
import { defaultCaptainAvatar } from "./captain-avatar";

/**
 * A sky choice alone leaves the drawing linked to the name. A preset or shuffle pins it.
 * `picked` is true only after the user changes the avatar here: edit forms send it only
 * then, so opening and saving never rewrites a stored value the editor merely previews.
 */
export function useAvatarDraft(seed: string, initial?: CaptainAvatar | null) {
  const [fixed, setFixed] = React.useState(initial ?? null);
  const [sky, setSky] = React.useState<string>();
  const [picked, setPicked] = React.useState(false);
  const avatar = fixed ?? defaultCaptainAvatar(seed);
  return {
    avatar: !fixed && sky ? { ...avatar, background: sky } : avatar,
    picked,
    onChange(next: CaptainAvatar) {
      setFixed(next);
      setPicked(true);
    },
    /** Show a loaded value without counting it as the user's choice. */
    hydrate(next: CaptainAvatar | null) {
      setFixed(next);
      setSky(undefined);
      setPicked(false);
    },
    onBackgroundChange: fixed
      ? undefined
      : (color: string) => {
          setSky(color);
          setPicked(true);
        },
    matchingName: !fixed,
    onMatchName() {
      if (fixed) setSky(fixed.background);
      setFixed(null);
      setPicked(true);
    },
  };
}
