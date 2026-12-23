import * as React from "react";
import { absorbHeight, type RowOrigin } from "@ton618/ui";
import { RowIsLive } from "./chat-arrival";
import { setupEnvironmentView } from "./setup-environment-model";
import { TurnView, type TurnViewProps } from "./turn-view";

/**
 * One turn of the transcript as plain DOM: once rendered it stays mounted and painted.
 *
 * No `content-visibility` here: Chrome paints a skipped turn one frame after a scroll lands on
 * it, so a scrollbar drag, Home or End showed empty frames (measured, TON-152). Long outputs
 * and diffs inside a turn keep their own chunked containment (TON-147).
 *
 * `contain: layout` keeps a growing (streaming) turn from invalidating every other loaded turn:
 * with 190 turns loaded, pre-paint per streamed delta went from 90 ms to 6 ms per 1,500 deltas.
 * It clips nothing (unlike paint containment) and does not establish a scroll container, so
 * `position: sticky` bubble action rails still stick against `transcript-scroll` (verified in Chrome, TON-315).
 */
const TURN_ROW_STYLE: React.CSSProperties = { contain: "layout" };

/** The turn's row. It opens when the turn arrives and smooths what appears in it later (TON-389). */
export const TranscriptTurnRow = React.memo(function TranscriptTurnRow({ origin, ...props }: TurnViewProps & { origin: RowOrigin }): React.JSX.Element {
  // A cloud turn keeps its own Setup environment block (TON-209): earlier turns show what their
  // sandbox did after a reload, even though the thread's status is only the newest one.
  const ownSetup = props.turn.setupStatus;
  const persistedView = React.useMemo(
    () => (ownSetup && !props.setupView ? setupEnvironmentView(ownSetup, { isCloud: true }) : null),
    [ownSetup, props.setupView],
  );
  const row = React.useRef<HTMLDivElement>(null);
  const content = React.useRef<HTMLDivElement>(null);
  const [came] = React.useState(origin);
  React.useLayoutEffect(() => absorbHeight(row.current!, content.current!, came), [came]);
  return (
    <div ref={row} data-slot="transcript-turn" data-transcript-turn={props.turn.id} style={TURN_ROW_STYLE}>
      <div ref={content} className={came === "arrived" ? "ton-arrive" : undefined}>
        <RowIsLive origin={came}>
          <TurnView {...props} setupView={props.setupView ?? persistedView} />
        </RowIsLive>
      </div>
    </div>
  );
});
