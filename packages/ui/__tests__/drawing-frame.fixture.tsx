import * as React from "react"
import { createRoot } from "react-dom/client"

import { DiagramBlock, DrawingFrame, SvgBlock, sanitizeSvg } from "../markdown"

/** Drawings between two buttons of the page (scripts/drawing-frame.test.mjs). */
type Shown = { kind: "svg" | "mermaid" | "file" | "raw"; source: string }

function File({ source }: { source: string }) {
  const clean = sanitizeSvg(source)
  return "svg" in clean ? <DrawingFrame svg={clean.svg} label="file" className="flex justify-center p-4 [&>svg]:h-auto [&>svg]:max-w-full" /> : <p>{clean.error}</p>
}

function Page() {
  const [shown, setShown] = React.useState<Shown[]>([])
  const [clicks, setClicks] = React.useState(0)
  Object.assign(window, { show: setShown, clicks })
  return (
    <div className="mx-auto w-[720px] p-6">
      <button type="button" id="before" className="node hot" onClick={() => setClicks((n) => n + 1)}>First</button>
      <style>{"@keyframes page-card { from { opacity: 0 } to { opacity: 1 } }"}</style>
      <p id="card" style={{ animation: "page-card 100ms both" }}>A card of the page</p>
      {shown.map(({ kind, source }, i) => (
        <div key={`${i}-${source}`} data-drawing-case={i}>
          {kind === "svg" ? <SvgBlock code={source} /> : kind === "mermaid" ? <DiagramBlock code={source} /> : kind === "raw" ? <DrawingFrame svg={source} /> : <File source={source} />}
        </div>
      ))}
      <button type="button" id="after" className="node hot" onClick={() => setClicks((n) => n + 1)}>Second</button>
    </div>
  )
}

createRoot(document.getElementById("root")!).render(<Page />)
