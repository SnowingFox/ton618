import * as React from "react";
import { createRoot } from "react-dom/client";
import { Notice, NoticeAction } from "../notice";

function App(): React.JSX.Element {
  const [clicked, setClicked] = React.useState<string[]>([]);
  const hit = (name: string) => setClicked((prev) => [...prev, name]);

  return (
    <div className="min-h-screen bg-bg text-foreground">
      <div className="mx-auto flex w-full max-w-[740px] flex-col gap-5 px-4 py-6 sm:px-6">
        {/* Realistic chat message context */}
        <div className="flex justify-end">
          <div className="max-w-[80%] rounded-[14px] bg-secondary px-3.5 py-2 text-label text-foreground">
            Run the test suite on the branch and summarize any failures.
          </div>
        </div>
        <div className="text-label leading-[20px] text-foreground/90">
          I started checking the repository and ran into a few environment issues:
        </div>

        {/* 1. Single-line error notice with Retry */}
        <div data-case="single-line">
          <Notice
            tone="error"
            action={<NoticeAction onClick={() => hit("retry")}>Retry</NoticeAction>}
          >
            demo-mac went offline
          </Notice>
        </div>

        {/* 2. Multi-sentence error notice with Pick another model */}
        <div data-case="multi-sentence">
          <Notice
            tone="error"
            action={<NoticeAction onClick={() => hit("pick-model")}>Pick another model</NoticeAction>}
          >
            Not all of this came from the web or desktop app. Write a new message there.
          </Notice>
        </div>

        {/* 3. Long neutral notice with Save */}
        <div data-case="long-neutral">
          <Notice
            tone="neutral"
            action={<NoticeAction onClick={() => hit("save")}>Save</NoticeAction>}
          >
            Work in this sandbox isn&apos;t pushed. Their next message pushes what is committed, and Save pushes the rest too. From Jan 4, 15:59 the sandbox can be deleted, with everything in it that isn&apos;t pushed. Send a message or save it to keep the work.
          </Notice>
        </div>

        {/* 4. Notice with Open project + Details expanded */}
        <div data-case="details-expanded">
          <Notice
            tone="error"
            defaultOpen
            action={<NoticeAction onClick={() => hit("open-project")}>Open project</NoticeAction>}
            details={[
              { label: "Step", value: "Clone repository" },
              { label: "Code", value: "git_remote_missing" },
              { label: "Request ID", value: "req_9a4c2e1f8b" },
            ]}
          >
            This project has no Git remote configured for Cloud runs.
          </Notice>
        </div>

        {/* 5. Block notice (panel load failure) */}
        <div data-case="block-form" className="mt-2 rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-background py-6">
          <Notice
            form="block"
            tone="error"
            action={<NoticeAction onClick={() => hit("block-retry")}>Try again</NoticeAction>}
            details={[{ label: "Message", value: "Request timed out after 15s" }]}
          >
            This panel could not load.
          </Notice>
        </div>

        <output data-slot="fixture-clicks" className="sr-only">
          {clicked.join(",")}
        </output>
      </div>
    </div>
  );
}

createRoot(document.getElementById("root")!).render(<App />);
