import * as React from "react";
import type { CaptainAvatar } from "@ton618/core";
import { defaultCaptainAvatar, resolveCaptainAvatar, shownSky, withSky } from "./captain-avatar-model";

/** The record an edit form changes: its saved avatar (raw, possibly a legacy id) and seed. */
export interface StoredAvatar {
  stored: CaptainAvatar | null | undefined;
  seed: string;
}

const sameAvatar = (a: CaptainAvatar | undefined, b: CaptainAvatar | null | undefined) =>
  a?.kind === b?.kind && a?.value === b?.value && (a?.background ?? "") === (b?.background ?? "");

/**
 * Avatar draft for the New and Edit forms. New drafts (no `base`) follow the name until a
 * face or shuffle pins them. Edit drafts keep the stored value apart from what the editor
 * shows: a legacy id previews as a seeded body, yet only the user's own changes are sent
 * (`changes`), and a sky-only change keeps the stored body (TON-337). Choices made before
 * the record loads survive `hydrate`, which only swaps the base underneath them.
 */
export function useAvatarDraft(seed: string, base?: StoredAvatar | null) {
  const [loaded, setLoaded] = React.useState(base ?? null);
  const [body, setBody] = React.useState<CaptainAvatar | null>(null);
  const [sky, setSky] = React.useState<string>();
  const [followName, setFollowName] = React.useState(!base);
  const [matched, setMatched] = React.useState(false);

  const shownBody = body
    ?? (followName || !loaded ? defaultCaptainAvatar(seed) : resolveCaptainAvatar(loaded.stored, loaded.seed));
  const avatar = sky ? { ...shownBody, background: sky } : shownBody;

  let changes: CaptainAvatar | undefined;
  if (loaded && (body || matched)) changes = avatar;
  else if (loaded && sky) changes = withSky(loaded.stored, loaded.seed, sky);
  if (loaded && sameAvatar(changes, loaded.stored)) changes = undefined;

  return {
    avatar,
    /** What an edit should send; undefined when the user changed nothing. */
    changes,
    /** Show the loaded record without dropping any choice the user already made. */
    hydrate: setLoaded,
    onChange(next: CaptainAvatar) {
      setBody(next);
      setSky(undefined);
      setFollowName(false);
      setMatched(false);
    },
    onBackgroundChange(color: string) {
      if (color !== shownSky(avatar)) setSky(color);
    },
    matchingName: followName && !body,
    onMatchName() {
      setSky(shownSky(avatar));
      setBody(null);
      setFollowName(true);
      setMatched(Boolean(loaded));
    },
  };
}
