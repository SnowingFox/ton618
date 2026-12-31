/**
 * Which CSS a drawing may use, and with which values (TON-642). It is a list of what a drawing needs: paint, strokes, text, opacity,
 * transforms, gradients, filters and simple animation. Everything else is left out.
 */
import { isSign, trimSpace, type CssToken } from "./css-tokens"

export interface DrawingNames {
  /** Stands before every id, class, animation and custom property of the drawing. */
  prefix: string
  /** Custom properties that the drawing sets itself. Others are the page's colours, and only read. */
  variables: ReadonlySet<string>
  /** Animations of the drawing, and whether they move something. */
  animations: ReadonlyMap<string, boolean>
  /** A diagram that Mermaid drew: its labels are HTML, and its ids are unique already. */
  diagram?: boolean
}

export interface CleanDeclaration {
  css: string
  /** Moves or bends what it is set on: for the parts of a drawing, never for the drawing as a whole. */
  inside: boolean
}

const words = (list: string) => new Set(list.trim().split(/\s+/))

const ANYWHERE = words(`
  fill fill-opacity fill-rule stroke stroke-width stroke-opacity stroke-linecap stroke-linejoin stroke-miterlimit stroke-dasharray
  stroke-dashoffset paint-order vector-effect opacity color background background-color border-radius
  stop-color stop-opacity flood-color flood-opacity clip-path clip-rule mask mask-type marker marker-start marker-mid marker-end
  shape-rendering text-rendering image-rendering color-interpolation color-interpolation-filters mix-blend-mode isolation
  font font-family font-size font-weight font-style font-variant font-variant-numeric font-variant-caps font-stretch font-kerning
  font-feature-settings letter-spacing word-spacing line-height white-space text-anchor dominant-baseline alignment-baseline
  baseline-shift text-decoration text-decoration-line text-decoration-color text-decoration-style text-decoration-thickness
  text-underline-offset text-transform text-shadow writing-mode direction unicode-bidi
  transition transition-property transition-duration transition-delay transition-timing-function
`)
const INSIDE = words(`
  transform transform-origin transform-box translate rotate scale filter x y cx cy r rx ry d offset-path offset-distance offset-rotate
`)
const ANIMATION = words(`
  animation animation-name animation-duration animation-delay animation-direction animation-fill-mode animation-iteration-count
  animation-timing-function animation-play-state
`)
/** Mermaid lays out the HTML of a label with these. */
const LABEL = words(`
  text-align vertical-align width height max-width padding padding-left padding-right padding-top padding-bottom margin margin-left
  margin-right margin-top margin-bottom border border-top border-right border-bottom border-left border-color border-width border-style
  box-shadow justify-content align-items word-break overflow-wrap word-wrap cursor
`)
/** Hiding is fine. Showing isn't: `visible` also shows through a part of the page that is hidden. */
const KEYWORDS: Record<string, ReadonlySet<string>> = {
  display: words("none"),
  visibility: words("hidden collapse"),
  overflow: words("hidden clip"),
  "pointer-events": words("none"),
}
const LABEL_DISPLAY = words("none inline inline-block block flex table table-cell")

const TAKES_URL = words("fill stroke filter clip-path mask marker marker-start marker-mid marker-end")
const TAKES_STRING = words("font font-family font-feature-settings d offset-path clip-path")

const FUNCTIONS = words(`
  rgb rgba hsl hsla hwb lab lch oklab oklch color color-mix light-dark var calc min max clamp
  linear-gradient radial-gradient conic-gradient repeating-linear-gradient repeating-radial-gradient
  matrix matrix3d translate translatex translatey translatez translate3d scale scalex scaley scalez scale3d rotate rotatex rotatey
  rotatez rotate3d skew skewx skewy blur brightness contrast drop-shadow grayscale hue-rotate invert opacity saturate sepia
  cubic-bezier steps linear circle ellipse inset polygon path
`)
const ANIMATION_WORDS = words(`
  none infinite normal reverse alternate alternate-reverse forwards backwards both running paused linear ease ease-in ease-out
  ease-in-out step-start step-end start end jump-start jump-end jump-none jump-both initial inherit unset revert
`)

const FRAGMENT = /^#([A-Za-z_][\w.-]*)$/
const VARIABLE = /^--[A-Za-z0-9_-]+$/
/** Characters that end a string, an element or an escape stay out of the output. */
const PLAIN_TEXT = /^[^"\\<>&\u0000-\u001f\u007f]*$/

export function cleanString(value: string): string | null {
  return PLAIN_TEXT.test(value) ? `"${value}"` : null
}

const isWord = (token: CssToken | undefined) => token !== undefined && token.type !== "space" && token.type !== "sign" && token.type !== "bad"

/**
 * A value, written out from its tokens. null: something in it isn't on the list. `important` is what to do with `!important`: a drawing
 * loses it, and Mermaid keeps it, because the colours of a diagram's own classes depend on it.
 */
export function cleanValue(tokens: readonly CssToken[], property: string, names: DrawingNames): string | null {
  let value = trimSpace(tokens)
  let important = ""
  const last = value.at(-1)
  if (last?.type === "ident" && last.value.toLowerCase() === "important") {
    const before = trimSpace(value.slice(0, -1))
    if (!isSign(before.at(-1), "!")) return null
    value = trimSpace(before.slice(0, -1))
    if (names.diagram) important = " !important"
  }
  if (value.length === 0) return null

  const custom = property.startsWith("--")
  const open: string[] = []
  let out = ""
  for (let i = 0; i < value.length; i++) {
    const token = value[i]!
    if (isWord(token) && isWord(value[i - 1]) && value[i - 1]!.type !== "function") out += " " // a comment stood between them
    switch (token.type) {
      case "space":
        out += " "
        break
      case "ident":
        if (token.value.startsWith("--")) {
          if (open.at(-1) !== "var" || !VARIABLE.test(token.value)) return null
          out += names.variables.has(token.value) ? variableName(token.value, names) : token.value
        } else out += token.value
        break
      case "number":
        out += token.value
        break
      case "hash":
        if (!/^[0-9a-fA-F]{3,8}$/.test(token.value)) return null
        out += `#${token.value}`
        break
      case "string": {
        const text = custom || TAKES_STRING.has(property) ? cleanString(token.value) : null
        if (text === null) return null
        out += text
        break
      }
      case "url": {
        const id = custom || TAKES_URL.has(property) ? FRAGMENT.exec(token.value) : null
        if (!id) return null
        out += `url(#${names.diagram ? "" : names.prefix}${id[1]})`
        break
      }
      case "function": {
        const name = token.value.toLowerCase()
        if (!FUNCTIONS.has(name)) return null
        open.push(name)
        out += `${token.value}(`
        break
      }
      case "sign":
        if (token.value === "(") open.push("(")
        else if (token.value === ")") {
          if (open.pop() === undefined) return null
        } else if (!",/+-*".includes(token.value)) return null
        out += token.value
        break
      default:
        return null
    }
  }
  return open.length === 0 ? out.trim() + important : null
}

export function variableName(name: string, names: DrawingNames): string {
  return `--${names.prefix}${name.slice(2)}`
}

/** `animation: pulse 2s`: the name has to be one of the drawing's own. The page's animations are not for it. */
function cleanAnimation(property: string, tokens: readonly CssToken[], names: DrawingNames): CleanDeclaration | null {
  let inside = false
  const renamed: CssToken[] = []
  for (const token of tokens) {
    if (token.type !== "ident" || token.value.toLowerCase() === "important") {
      renamed.push(token)
      continue
    }
    const moves = names.animations.get(token.value)
    if (moves === undefined && !ANIMATION_WORDS.has(token.value.toLowerCase())) return null
    inside ||= moves === true
    renamed.push(moves === undefined ? token : { type: "ident", value: names.prefix + token.value })
  }
  const value = cleanValue(renamed, property, names)
  return value === null ? null : { css: `${property}: ${value}`, inside }
}

/** Animations with these names could not be told from the words of the property. */
export const isAnimationWord = (name: string) => ANIMATION_WORDS.has(name.toLowerCase())

export function cleanDeclaration(rawName: string, tokens: readonly CssToken[], names: DrawingNames): CleanDeclaration | null {
  if (rawName.startsWith("--")) {
    if (!VARIABLE.test(rawName)) return null
    const value = cleanValue(tokens, rawName, names)
    return value === null ? null : { css: `${variableName(rawName, names)}: ${value}`, inside: false }
  }
  const property = rawName.toLowerCase()
  if (ANIMATION.has(property)) return cleanAnimation(property, tokens, names)
  const keywords = property === "display" && names.diagram ? LABEL_DISPLAY : Object.hasOwn(KEYWORDS, property) ? KEYWORDS[property] : undefined
  const inside = INSIDE.has(property)
  if (!keywords && !inside && !ANYWHERE.has(property) && !(names.diagram && LABEL.has(property))) return null
  const value = cleanValue(tokens, property, names)
  if (value === null) return null
  if (keywords) {
    const word = value.replace(/ !important$/, "").toLowerCase()
    // The parts of a drawing may be drawn over their edge, an arrow head for example. The drawing itself still ends at its own.
    if (property === "overflow" && word === "visible") return { css: `${property}: ${value}`, inside: true }
    if (!keywords.has(word)) return null
  }
  return { css: `${property}: ${value}`, inside }
}

/** Attributes such as `fill` and `transform` take the same values as the property of that name. */
export function isStyleAttribute(name: string): boolean {
  return ANYWHERE.has(name) || name === "transform" || name === "transform-origin" || name === "filter" || Object.hasOwn(KEYWORDS, name)
}
