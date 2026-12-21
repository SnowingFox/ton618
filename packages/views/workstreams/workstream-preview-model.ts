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

/** Dialog height: 470px, but never taller than 85% of a short (landscape phone) viewport. */
const FRAME_HEIGHT = "min-h-[min(470px,85dvh)] max-h-[85dvh] max-sm:min-h-0";

/**
 * The New Workstream dialog frame. Phones (< `sm`) get the full-screen sheet; from `sm` to
 * `md` the dialog is the form alone (490px); from `md` it adds the preview column (up to
 * 336px), so the right form keeps the same width at every size.
 */
export const NEW_WORKSTREAM_DIALOG_FRAME = `flex ${FRAME_HEIGHT} gap-0 overflow-hidden p-0 flat-overlay max-sm:flex-col sm:max-w-[490px] sm:flex-row md:max-w-[826px]`;

/** The form element inside the frame: preview and form column side by side. */
export const NEW_WORKSTREAM_FORM_LAYOUT = `flex ${FRAME_HEIGHT} min-w-0 flex-1 max-sm:h-full max-sm:max-h-none max-sm:flex-col`;

/**
 * The right-hand form column. From `md` it starts at 488px and never shrinks (the 490px form
 * minus the dialog's hairline borders), so between 768px and 826px the preview gives up the
 * width, not the form. A `min-width` would not do: with a 0% flex basis the row is in grow
 * mode and the preview would keep its full 336px.
 */
export const NEW_WORKSTREAM_FORM_COLUMN = "flex min-h-0 min-w-0 flex-1 flex-col md:shrink-0 md:basis-[488px]";

/** The preview's width: 336px when the dialog has room, shrinking first when it does not. */
export const PREVIEW_COLUMN_WIDTH = "w-[336px] min-w-0";

/** Shows the visibility label in the People header only while the preview (which carries it) is hidden. */
export const PREVIEW_VISIBILITY_FALLBACK = "md:sr-only";
