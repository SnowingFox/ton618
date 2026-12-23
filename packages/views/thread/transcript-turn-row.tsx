import * as React from "react";
import { MOTION_MS, MOTION_SIZE_MS, MOTION_TEXT_EASE_CSS, absorbHeight, absorbRowsBelow, prefersReducedMotion, type RowOrigin } from "@ton618/ui";
import { RowIsLive } from "./chat-arrival";
import { setupEnvironmentView } from "./setup-environment-model";
import { TurnView, type TurnViewProps } from "./turn-view";
import type { WaitingTurn } from "./use-waiting-messages";
import { MessageRowContext, SENT_ROW, type MessageRowState } from "./waiting-row";

const NO_BLOCKS: TurnViewProps["blocks"] = [];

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
export const TranscriptTurnRow = React.memo(function TranscriptTurnRow({ origin, row: state = SENT_ROW, ...props }: TurnViewProps & {
  origin: RowOrigin;
  /** What the row of a message that waits, or waited, for its turn shows (TON-433). */
  row?: MessageRowState;
}): React.JSX.Element {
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
  useFadeOut(row, state.onGone);
  return (
    <div ref={row} data-slot="transcript-turn" data-transcript-turn={props.turn.id} data-leaving={state.onGone ? "true" : undefined} aria-hidden={state.onGone ? true : undefined} style={TURN_ROW_STYLE} className="group/row">
      <JoinedRows joined={state.joined} content={content} />
      <div ref={content} className={came === "arrived" ? "ton-arrive" : undefined}>
        <MessageRowContext.Provider value={state}>
          <RowIsLive origin={came}>
            <TurnView {...props} setupView={props.setupView ?? persistedView} />
          </RowIsLive>
        </MessageRowContext.Provider>
      </div>
    </div>
  );
});

/**
 * The rows of waiting messages below turn `prev`. For one that fades out nothing changes around it; the
 * others close up at once.
 */
export function waitingTurnRows(rows: readonly WaitingTurn[], prev: string | undefined, props: Omit<TurnViewProps, "turn" | "blocks">): React.JSX.Element[] {
  const beside = (from: number, step: 1 | -1, leaving: boolean) => {
    let i = from + step;
    while (rows[i]?.leaving && !leaving) i += step;
    return rows[i]?.turn.id;
  };
  return rows.map(({ key, origin, turn, row, leaving }, i) => (
    <TranscriptTurnRow
      key={key}
      {...props}
      turn={turn}
      row={row}
      origin={origin}
      blocks={NO_BLOCKS}
      prevTurnId={beside(i, -1, leaving) ?? prev}
      nextTurnId={beside(i, 1, leaving)}
    />
  ));
}

/** A message that goes: it fades while its room closes, so what stands below glides up. */
function useFadeOut(row: React.RefObject<HTMLDivElement | null>, onGone: (() => void) | undefined): void {
  const gone = React.useRef(onGone);
  gone.current = onGone;
  const leaving = Boolean(onGone);
  React.useLayoutEffect(() => {
    const el = row.current;
    if (!leaving || !el) return;
    if (typeof el.animate !== "function" || prefersReducedMotion()) {
      gone.current?.();
      return;
    }
    el.style.overflow = "hidden";
    el.style.pointerEvents = "none";
    // Both from the first frame: a turn that opens above would push the rows below down first.
    const fade = el.animate([{ opacity: 1 }, { opacity: 0 }], { duration: MOTION_MS.fast, easing: MOTION_TEXT_EASE_CSS, fill: "forwards" });
    const close = el.animate([{ height: `${el.offsetHeight}px` }, { height: "0px" }], { duration: MOTION_SIZE_MS, easing: MOTION_TEXT_EASE_CSS, fill: "forwards" });
    close.onfinish = () => gone.current?.();
    return () => {
      close.onfinish = null;
      fade.cancel();
      close.cancel();
      el.style.overflow = "";
      el.style.pointerEvents = "";
    };
  }, [leaving, row]);
}

/**
 * One sender's waiting messages become one turn: the first row takes the text of the others, which go in the
 * same frame. Their height is read before that, so the row starts as tall as all of them were.
 */
class JoinedRows extends React.Component<{ joined?: readonly string[]; content: React.RefObject<HTMLDivElement | null> }> {
  override getSnapshotBeforeUpdate(prev: { joined?: readonly string[] }): number | null {
    const { joined, content } = this.props;
    const list = content.current?.closest('[data-slot="transcript-turns"]');
    if (!list || !joined?.length || joined === prev.joined) return null;
    return [...list.querySelectorAll<HTMLElement>("[data-transcript-turn]")]
      .filter((el) => joined.includes(el.dataset.transcriptTurn!))
      .reduce((sum, el) => sum + el.offsetHeight, 0);
  }

  override componentDidUpdate(_prev: unknown, _state: unknown, height: number | null): void {
    if (height) absorbRowsBelow(this.props.content.current!, height);
  }

  override render(): React.ReactNode {
    return null;
  }
}
