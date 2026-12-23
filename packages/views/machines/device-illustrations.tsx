/**
 * Light line illustrations for the ways to add a device (TON-196): a laptop (Desktop app), a
 * terminal window (Command line) and a server rack (SSH host). One family: monochrome
 * `currentColor` strokes at our icon weight, flat, no fills or colour blocks, drawn on a quiet
 * dotted ground line. They sit at the top of each method, at 72×48 by default.
 */
import * as React from "react";
import { cn } from "@ton618/ui";

export type DeviceIllustrationKind = "desktop" | "cli" | "ssh" | "empty" | "projects";

const STROKE = {
  fill: "none",
  stroke: "currentColor",
  strokeWidth: 1.25,
  strokeLinecap: "round" as const,
  strokeLinejoin: "round" as const,
  vectorEffect: "non-scaling-stroke" as const,
};

/** The dotted ground every drawing stands on. */
function Ground(): React.JSX.Element {
  return <path {...STROKE} d="M6 44.5h60" strokeDasharray="0.01 3" className="text-muted-foreground-3" />;
}

function Laptop(): React.JSX.Element {
  return (
    <>
      <rect {...STROKE} x="17" y="9" width="38" height="25" rx="2.5" />
      <rect {...STROKE} x="21" y="13" width="30" height="17" rx="1" className="text-muted-foreground-3" />
      <path {...STROKE} d="M11 38.5h50l-3 3.5H14z" />
      <path {...STROKE} d="M32 38.5h8" className="text-muted-foreground-3" />
      {/* The mark on the screen: a small ring, like the app icon, never a logo. */}
      <circle {...STROKE} cx="36" cy="21.5" r="3.5" />
      <path {...STROKE} d="M30.5 21.5h11" className="text-muted-foreground-3" />
    </>
  );
}

function Terminal(): React.JSX.Element {
  return (
    <>
      <rect {...STROKE} x="12" y="7" width="48" height="33" rx="3" />
      <path {...STROKE} d="M12 13h48" className="text-muted-foreground-3" />
      <circle cx="16.5" cy="10" r="0.9" fill="currentColor" className="text-muted-foreground-3" />
      <circle cx="19.8" cy="10" r="0.9" fill="currentColor" className="text-muted-foreground-3" />
      <circle cx="23.1" cy="10" r="0.9" fill="currentColor" className="text-muted-foreground-3" />
      <path {...STROKE} d="M18 20l4 3.5-4 3.5" />
      <path {...STROKE} d="M25.5 27h9" />
      <path {...STROKE} d="M18 33.5h22" className="text-muted-foreground-3" />
    </>
  );
}

function ServerRack(): React.JSX.Element {
  return (
    <>
      <rect {...STROKE} x="20" y="6" width="32" height="10.5" rx="2" />
      <rect {...STROKE} x="20" y="18.5" width="32" height="10.5" rx="2" />
      <rect {...STROKE} x="20" y="31" width="32" height="10.5" rx="2" />
      {[11.25, 23.75, 36.25].map((y) => (
        <React.Fragment key={y}>
          <circle cx="25" cy={y} r="1" fill="currentColor" />
          <path {...STROKE} d={`M38 ${y}h9`} className="text-muted-foreground-3" />
        </React.Fragment>
      ))}
    </>
  );
}

/** A laptop with a small cloud behind it for the empty Devices page. */
function EmptyDevices(): React.JSX.Element {
  return (
    <>
      <g className="text-muted-foreground-3">
        <path {...STROKE} d="M31 10a5 5 0 0 1 6-4 8 8 0 0 1 14.5 2.5 5 5 0 0 1 .5 10H46" />
        <path {...STROKE} d="M57 25v6m-3-3h6M12 15v4m-2-2h4" />
      </g>
      <rect {...STROKE} x="15.5" y="14.5" width="35" height="21.5" rx="2" className="fill-panel" />
      <path {...STROKE} d="M10 39h46l-2.5 3h-41zM29.5 39h7" />
      <circle {...STROKE} cx="33" cy="25.5" r="3.5" />
      <path {...STROKE} d="M27 25.5h12" className="text-muted-foreground-3" />
    </>
  );
}

/** An open folder with a branch in it for the empty Projects page. */
function EmptyProjects(): React.JSX.Element {
  return (
    <>
      <g className="text-muted-foreground-3">
        <path {...STROKE} d="M58 12v6m-3-3h6M11 20v4m-2-2h4" />
        <path {...STROKE} d="M21 12.5V9.500a2 2 0 0 1 2-2h25a2 2 0 0 1 2 2v7" />
      </g>
      <path {...STROKE} d="M16.500 39.500v-25a2 2 0 0 1 2-2h9l3.500 4h22a2 2 0 0 1 2 2v21a2 2 0 0 1-2 2h-34.500a2 2 0 0 1-2-2z" className="fill-panel" />
      <circle {...STROKE} cx="31" cy="23.500" r="2" />
      <circle {...STROKE} cx="31" cy="34" r="2" />
      <circle {...STROKE} cx="41" cy="26" r="2" />
      <path {...STROKE} d="M31 25.500v6.500M41 28c0 3-4 3.500-8 4.500" />
    </>
  );
}

const DRAWINGS: Record<DeviceIllustrationKind, () => React.JSX.Element> = {
  empty: EmptyDevices,
  projects: EmptyProjects,
  desktop: Laptop,
  cli: Terminal,
  ssh: ServerRack,
};

const LABELS: Record<DeviceIllustrationKind, string> = {
  empty: "A laptop and a cloud",
  projects: "A folder with a branch",
  desktop: "A laptop",
  cli: "A terminal window",
  ssh: "A server",
};

export function DeviceIllustration({
  kind,
  className,
}: {
  kind: DeviceIllustrationKind;
  className?: string;
}): React.JSX.Element {
  const Drawing = DRAWINGS[kind];
  return (
    <svg
      data-slot="device-illustration"
      data-kind={kind}
      viewBox="0 0 72 48"
      role="img"
      aria-label={LABELS[kind]}
      className={cn("h-12 w-[72px] shrink-0 text-muted-foreground-1", className)}
    >
      <Ground />
      <Drawing />
    </svg>
  );
}

/**
 * The Magpie guide's drawing: a device on the left, a dashed line, and the relay on the right
 * (a small rounded square, the shape of the Magpie app). Same strokes as the device drawings.
 */
export function RelayIllustration({ className }: { className?: string }): React.JSX.Element {
  return (
    <svg
      data-slot="relay-illustration"
      viewBox="0 0 120 48"
      role="img"
      aria-label="Your computer relays your subscription"
      className={cn("h-12 w-[120px] shrink-0 text-muted-foreground-1", className)}
    >
      <path {...STROKE} d="M6 44.5h108" strokeDasharray="0.01 3" className="text-muted-foreground-3" />
      <rect {...STROKE} x="10" y="13" width="34" height="22" rx="2.5" />
      <path {...STROKE} d="M6 39h42" />
      <path {...STROKE} d="M50 24h22" strokeDasharray="2 3" className="text-muted-foreground-3" />
      <path {...STROKE} d="M69 21l3 3-3 3" className="text-muted-foreground-3" />
      <rect {...STROKE} x="78" y="10" width="28" height="28" rx="7" />
      <path {...STROKE} d="M86 27c3-6 9-8 13-5" />
      <circle cx="97" cy="20" r="0.9" fill="currentColor" />
    </svg>
  );
}
