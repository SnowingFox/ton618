# ton618 project conventions

## UI

- **No layout shift on load.** Any UI whose data loads asynchronously (thread detail, targets, git status, lists, footers, headers) renders a skeleton with the same footprint as the final content while loading. It never renders nothing and then pops in. Use `Skeleton` from `@ton618/ui`, sized to match the real element (height, rough width, gaps). Switching threads must not move the composer, the footer strip or the header. Example: `TargetFooterSkeleton` in `packages/views/thread/target-footer-popover.tsx`.
- **No jitter from live numbers.** Live durations, token counts and counters use fixed-width slots with tabular digits (`formatDuration`, `DurationRoll`, `NumberRoll`). Durations always include seconds (`1m 0s`, `1h 0m 5s`, `2d 3h 4m 5s`).
- **Stable ordering.** Projects and the branch groups inside them keep a user-defined or creation order. They never reorder because a thread became active.
- **Keep the established look.** Loading states use the pixel `DotGridLoader` and text shimmer, not ring spinners. Before restyling an existing component, compare it with its previous version and keep sizes and motion unless the change was asked for.
- **Optimistic sends.** A message appears in the transcript the moment it is sent. Sending never cancels or interrupts the running turn; while a turn is live, a send is a steer.
