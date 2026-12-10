import type * as React from "react";
import { Container, Laptop, Server } from "lucide-react";
import type { DevboxKind } from "./devbox-utils";

export function DevboxKindIcon({
  kind,
  className,
}: {
  kind: DevboxKind;
  className?: string;
}): React.JSX.Element {
  switch (kind) {
    case "ssh":
      return <Server className={className} />;
    case "docker":
      return <Container className={className} />;
    default:
      return <Laptop className={className} />;
  }
}
