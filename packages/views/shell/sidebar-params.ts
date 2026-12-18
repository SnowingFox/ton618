/** Captains and crew live status: every thread I can see. */
export const SIDEBAR_ALL_THREADS_PARAMS = { archived: false, limit: 60 } as const;
/** The project groups: only threads I created (TON-161); shared-to-me threads are on /threads. */
export const SIDEBAR_MY_THREADS_PARAMS = {
  archived: false,
  participant: "me",
  participantRole: "creator",
  limit: 60,
} as const;
