import * as React from "react";
import { rowWindow } from "./tree-rows-model";

/** What is drawn before the first measurement, so that a tree never starts as an empty box. */
const FIRST_ROWS: [number, number] = [0, 40];

/** Which rows of a list inside of a scroller are in view. Only a change of these draws the list again. */
export function useRowWindow(scroller: React.RefObject<HTMLElement | null>, list: React.RefObject<HTMLElement | null>, count: number, rowHeight: number): [number, number] {
  const [range, setRange] = React.useState(FIRST_ROWS);
  const measure = React.useCallback(() => {
    const [box, el] = [scroller.current, list.current];
    if (!box || !el || box.clientHeight === 0) return;
    const top = box.getBoundingClientRect().top - el.getBoundingClientRect().top;
    const next = rowWindow({ count, rowHeight, top, height: box.clientHeight });
    setRange((prev) => (prev[0] === next[0] && prev[1] === next[1] ? prev : next));
  }, [scroller, list, count, rowHeight]);
  React.useLayoutEffect(measure);
  React.useEffect(() => {
    const box = scroller.current;
    if (!box) return;
    box.addEventListener("scroll", measure, { passive: true });
    const size = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(measure);
    size?.observe(box);
    return () => {
      box.removeEventListener("scroll", measure);
      size?.disconnect();
    };
  }, [scroller, measure]);
  return [Math.min(range[0], count), Math.min(range[1], count)];
}
