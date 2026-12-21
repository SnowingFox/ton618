export interface WorkstreamPreviewPerson {
  id: string;
  name: string;
  avatarUrl?: string;
}

/** The preview always draws this many people seats, mirroring the three crew slots below the node. */
export const WORKSTREAM_TEAM_SEATS = 3;

/** Horizontal distance between seat centres in the preview, equal to the crew slot pitch. */
export const WORKSTREAM_SEAT_PITCH = 46;

export type WorkstreamTeamSeat =
  | { kind: "person"; id: string; person: WorkstreamPreviewPerson }
  | { kind: "open"; id: string };

/**
 * The people seats connected to the workstream node: real editors first (the creator, then
 * the invited people in order), then open placeholder seats so the preview always reads as a
 * team space. People beyond the visible seats are counted in `overflow`.
 */
export function workstreamTeamSeats(people: readonly WorkstreamPreviewPerson[]): {
  seats: WorkstreamTeamSeat[];
  overflow: number;
} {
  const unique = [...new Map(people.map((person) => [person.id, person] as const)).values()];
  const seats: WorkstreamTeamSeat[] = unique
    .slice(0, WORKSTREAM_TEAM_SEATS)
    .map((person) => ({ kind: "person", id: person.id, person }));
  for (let i = seats.length; i < WORKSTREAM_TEAM_SEATS; i++) seats.push({ kind: "open", id: `open-${i}` });
  return { seats, overflow: Math.max(0, unique.length - WORKSTREAM_TEAM_SEATS) };
}

/** Packet offsets (px from the centre line) for each seat, matching the crew branch offsets. */
export function workstreamSeatOffsets(count = WORKSTREAM_TEAM_SEATS): number[] {
  return Array.from({ length: count }, (_, i) => (i - (count - 1) / 2) * WORKSTREAM_SEAT_PITCH);
}

/**
 * The New Workstream dialog frame. Phones (< `sm`) get the full-screen sheet; from `sm` to
 * `md` the dialog is the form alone (490px); from `md` it adds the 336px preview column, so
 * the right form keeps the same width at every size.
 */
export const NEW_WORKSTREAM_DIALOG_FRAME =
  "flex min-h-[470px] max-h-[85dvh] gap-0 overflow-hidden p-0 flat-overlay max-sm:min-h-0 max-sm:flex-col sm:max-w-[490px] sm:flex-row md:max-w-[826px]";

/** Shows the visibility label in the People header only while the preview (which carries it) is hidden. */
export const PREVIEW_VISIBILITY_FALLBACK = "md:sr-only";
