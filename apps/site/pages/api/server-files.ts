import { Readable } from "node:stream"
import { pipeline } from "node:stream/promises"
import type { NextApiRequest, NextApiResponse } from "next"
import { SERVER_FILE_MARK, serveServerFile, serverFileError } from "@ton618/core/downloads/server-files"

/**
 * /install.sh and /downloads/* (TON-515): proxy.ts checks the path and puts it into the mark, a rule in
 * next.config.ts leads here. Without the mark this is no address of its own.
 *
 * An API route and not a route handler: Next takes Content-Length out of a route handler's answer.
 */
export default async function serverFiles(req: NextApiRequest, res: NextApiResponse): Promise<void> {
  const path = req.headers[SERVER_FILE_MARK]
  const gone = new AbortController()
  res.once("close", () => gone.abort())
  let answer: Response
  if (typeof path !== "string") answer = serverFileError(404, "no such file")
  else if (req.method !== "GET" && req.method !== "HEAD") answer = serverFileError(405, "GET only")
  else {
    const headers = new Headers()
    for (const [name, value] of Object.entries(req.headers)) if (typeof value === "string") headers.set(name, value)
    const request = new Request("http://site.invalid/", { method: req.method, headers, signal: gone.signal })
    answer = await serveServerFile(request, path, process.env.TON618_FILES_SERVER_URL)
  }
  res.statusCode = answer.status
  answer.headers.forEach((value, name) => res.setHeader(name, value))
  if (!answer.body || req.method === "HEAD") return void res.end()
  res.setMaxListeners(20) // Next, its compression and the stream each listen for the end
  // A file that is cut off closes the connection: the caller sees that it is not whole.
  await pipeline(Readable.fromWeb(answer.body as Parameters<typeof Readable.fromWeb>[0]), res).catch(() => undefined)
}

export const config = { api: { bodyParser: false, externalResolver: true, responseLimit: false } }
