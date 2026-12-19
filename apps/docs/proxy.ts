import { NextResponse, type NextRequest } from "next/server"
import { badPathResponse, isDecodablePath } from "@galaxia/ui/lib/bad-path"

/**
 * Answers 400 for a path with a malformed percent-escape (review INF-7), which Next's router
 * would otherwise turn into a 500 (Cloudflare shows 520). Runs on every path.
 */
export function proxy(request: NextRequest) {
  if (!isDecodablePath(request.nextUrl.pathname)) return badPathResponse()
  return NextResponse.next()
}
