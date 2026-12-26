import * as React from "react";
import { sameScope, type Project } from "@ton618/core";
import type { ProjectSource, SourceStepProps } from "./project-sources";
import { useLeaveQuestion, type Leave } from "./use-leave-question";

interface SourceVisitProps extends Omit<SourceStepProps, "scope" | "setPending" | "askBeforeLeaving"> {
  Step: NonNullable<ProjectSource["Step"]>;
  scope: (frozen: boolean) => React.ReactNode;
  /** The project is there, but its step was left meanwhile. */
  createdLate: (project: Project) => void;
  leaveRef: React.Ref<Leave>;
}

/**
 * One visit of a source's own step. What the step still does after it was left (a slow creation that ends, a late answer)
 * must not reach the step, the draft or the dialog that is open by then, not even another visit of the same source.
 */
export function SourceVisit({ Step, scope, pending, created, createdLate, leaveRef, back, patch, go, pickRepo, createFromGitUrl, ...rest }: SourceVisitProps): React.JSX.Element {
  const here = React.useRef(true);
  React.useEffect(() => {
    here.current = true;
    return () => void (here.current = false);
  }, []);
  const [sameReader] = React.useState(sameScope);
  const [working, setWorking] = React.useState(false);
  const { askBeforeLeaving, leave } = useLeaveQuestion();
  React.useImperativeHandle(leaveRef, () => leave, [leave]);
  const frozen = pending || working;
  const ifHere =
    <A extends unknown[]>(run: (...args: A) => void) =>
    (...args: A) => {
      if (here.current && sameReader()) run(...args);
    };
  return (
    <Step
      {...rest}
      pending={frozen}
      scope={scope(frozen)}
      setPending={setWorking}
      askBeforeLeaving={askBeforeLeaving}
      created={(project) => {
        if (sameReader()) (here.current ? created : createdLate)(project);
      }}
      back={ifHere(() => leave(back))}
      patch={ifHere(patch)}
      go={ifHere(go)}
      pickRepo={ifHere(pickRepo)}
      createFromGitUrl={async (input) => {
        if (here.current && sameReader()) await createFromGitUrl(input);
      }}
    />
  );
}
