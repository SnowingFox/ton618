"use client"

import * as React from "react"

import { cn } from "../lib/utils"
import { DRAWING_MARK, cleanClasses, cleanStyleAttribute, cleanStyleSheet, namesOfDrawing } from "./drawing-css"
import { DRAWING_FRAME_CLASS } from "./DrawingFrame"

const HTML_NS = "http://www.w3.org/1999/xhtml"
/** What the HTML of a label may have. */
const LABEL_ATTRS = new Set(["class", "style", "xmlns", "src", "alt", "href", "target", "rel", "title", "width", "height", "dir", "lang", "colspan", "rowspan"])

/**
 * The picture that Mermaid drew, with its styles kept inside it like those of any other drawing. `id` is the one that Mermaid gave the
 * picture.
 */
export function cleanDiagram(markup: string, id: string): Element | null {
  // As the browser reads it in the page, and read only once: what is written out again could be read in another way.
  const root = new DOMParser().parseFromString(markup, "text/html").querySelector("svg")
  if (!root) return null
  const all = [root, ...root.querySelectorAll("*")]
  const css = all.map((el) => (el.localName === "style" ? el.textContent : el.getAttribute("style")) ?? "")
  const names = namesOfDrawing(`${id}-`, css, true)
  all.forEach((el, i) => {
    for (const { name } of [...el.attributes]) {
      // `data-look` picks the look of a diagram in its own styles. Others could be picked by the page's.
      if (/^(?:on|data-(?!look$))/i.test(name) || (el.namespaceURI === HTML_NS && !LABEL_ATTRS.has(name.toLowerCase()))) el.removeAttribute(name)
    }
    if (el.localName === "style") {
      el.removeAttribute("style")
      el.textContent = cleanStyleSheet(css[i]!, names)
      return
    }
    if (css[i]) el.setAttribute("style", cleanStyleAttribute(css[i]!, names, el === root))
    const classes = el.getAttribute("class")
    if (classes) el.setAttribute("class", cleanClasses(classes, names))
  })
  root.setAttribute(DRAWING_MARK, names.prefix)
  return root
}

export function DiagramPicture({ svg, id, label, className }: { svg: string; id: string; label: string; className?: string }): React.JSX.Element {
  const ref = React.useRef<HTMLDivElement>(null)
  React.useLayoutEffect(() => {
    const picture = cleanDiagram(svg, id)
    ref.current?.replaceChildren(...(picture ? [document.importNode(picture, true)] : []))
  }, [svg, id])
  return <div ref={ref} data-slot="drawing-frame" role="img" aria-label={label} className={cn(className, DRAWING_FRAME_CLASS)} />
}
