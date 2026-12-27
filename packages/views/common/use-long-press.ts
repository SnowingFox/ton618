import * as React from "react";

const LONG_PRESS_MS = 450;
const FINGER_ROOM = 10; // px a resting finger may move

export interface LongPress {
  /** For the element that is pressed. */
  props: Pick<React.HTMLAttributes<HTMLElement>, "onPointerDown" | "onPointerMove" | "onPointerUp" | "onPointerCancel" | "onContextMenu">;
  /** True for the click that ends a long press: it was no tap. */
  endedByClick: () => boolean;
}

/** What hovering shows, on a touch screen: runs onLongPress once a finger has rested for a moment. A mouse is ignored. */
export function useLongPress(onLongPress: () => void): LongPress {
  const press = React.useRef({ timer: 0, x: 0, y: 0, long: false, touch: false });
  const act = React.useRef(onLongPress);
  React.useEffect(() => {
    act.current = onLongPress;
  });
  React.useEffect(() => () => window.clearTimeout(press.current.timer), []);
  return React.useMemo<LongPress>(() => {
    const stop = () => window.clearTimeout(press.current.timer);
    return {
      props: {
        onPointerDown: (event) => {
          stop();
          const touch = event.pointerType === "touch";
          press.current = { timer: 0, x: event.clientX, y: event.clientY, long: false, touch };
          if (!touch) return;
          press.current.timer = window.setTimeout(() => {
            press.current.long = true;
            act.current();
          }, LONG_PRESS_MS);
        },
        onPointerMove: (event) => {
          if (Math.hypot(event.clientX - press.current.x, event.clientY - press.current.y) > FINGER_ROOM) stop();
        },
        onPointerUp: stop,
        onPointerCancel: stop,
        onContextMenu: (event) => {
          if (press.current.touch) event.preventDefault(); // the system's own menu for a long press
        },
      },
      endedByClick: () => {
        const { long } = press.current;
        press.current.long = false;
        return long;
      },
    };
  }, []);
}
