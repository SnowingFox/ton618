import * as React from "react";
import { sameScope, type Project } from "@ton618/core";
import type { ProjectSource, SourceTabProps } from "./project-sources";
import { useLeaveQuestion, type Leave } from "./use-leave-question";

interface SourceVisitProps extends Omit<SourceTabProps, "setPending" | "askBeforeLeaving"> {
  Tab: ProjectSource["Tab"];
  /** The source works on a project itself. */
  onWorking: (working: boolean) => void;
  /** The project is there, but its tab was left meanwhile. */
  createdLate: (project: Project) => void;
  leaveRef: React.Ref<Leave>;
}

/**
 * One visit of a source's tab. What the tab still does after it was left (a slow creation that ends, a late answer) must not
 * reach the dialog that is open by then, not even another visit of the same tab.
 */
export function SourceVisit({ Tab, pending, onWorking, created, createdLate, leaveRef, create, close, ...rest }: SourceVisitProps): React.JSX.Element {
  const here = React.useRef(true);
  const report = React.useRef(onWorking);
  report.current = onWorking;
  React.useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
      report.current(false);
    };
  }, []);
  const [sameReader] = React.useState(sameScope);
  const [working, setWorking] = React.useState(false);
  const { askBeforeLeaving, leave } = useLeaveQuestion();
  React.useImperativeHandle(leaveRef, () => leave, [leave]);
  const ifHere =
    <A extends unknown[]>(run: (...args: A) => void) =>
    (...args: A) => {
      if (here.current && sameReader()) run(...args);
    };
  return (
    <Tab
      {...rest}
      pending={pending || working}
      setPending={ifHere((next: boolean) => {
        setWorking(next);
        onWorking(next);
      })}
      askBeforeLeaving={askBeforeLeaving}
      created={(project) => {
        if (sameReader()) (here.current ? created : createdLate)(project);
      }}
      create={ifHere(create)}
      close={ifHere(close)}
    />
  );
}
