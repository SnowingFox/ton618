import * as React from "react";

/** Whether the place that asked for something is still on the page when the answer comes. */
export function useStillMounted(): () => boolean {
  const mounted = React.useRef(false);
  React.useEffect(() => {
    mounted.current = true;
    return () => void (mounted.current = false);
  }, []);
  return React.useCallback(() => mounted.current, []);
}
