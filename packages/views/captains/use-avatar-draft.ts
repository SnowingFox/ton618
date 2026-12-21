import * as React from "react";
import type { CaptainAvatar } from "@ton618/core";
import { defaultCaptainAvatar } from "./captain-avatar";

/** A sky choice alone leaves the drawing linked to the name. A preset or shuffle pins it. */
export function useAvatarDraft(seed: string, initial?: CaptainAvatar | null) {
  const [fixed, setFixed] = React.useState(initial ?? null);
  const [sky, setSky] = React.useState<string>();
  const avatar = fixed ?? defaultCaptainAvatar(seed);
  return {
    avatar: !fixed && sky ? { ...avatar, background: sky } : avatar,
    onChange: setFixed,
    onBackgroundChange: fixed ? undefined : setSky,
    matchingName: !fixed,
    onMatchName() {
      if (fixed) setSky(fixed.background);
      setFixed(null);
    },
  };
}
