import {
  WatchStreamRequest,
  WatchStreamResponse,
} from "@/gen/paprika/stream/v1/stream_pb"
import type { PartialMessage } from "@bufbuild/protobuf"

const WATCH_STREAM_PATH = "/paprika.stream.v1.StreamService/WatchStream"
const CONNECT_FLAG_COMPRESSED = 0x01
const CONNECT_FLAG_END_STREAM = 0x02
const MAX_ENVELOPE_BYTES = 16 * 1024 * 1024

export class UnauthorizedStreamError extends Error {
  readonly rejectedBearer: string | null
  constructor(rejectedBearer: string | null) {
    super("Stream request returned 401 Unauthorized")
    this.name = "UnauthorizedStreamError"
    this.rejectedBearer = rejectedBearer
  }
}

export class ConnectStreamError extends Error {
  readonly code: string
  constructor(code: string, message: string) {
    super(message || code)
    this.name = "ConnectStreamError"
    this.code = code
  }
}

export function encodeConnectEnvelope(payload: Uint8Array, flags = 0): Uint8Array {
  const out = new Uint8Array(5 + payload.byteLength)
  out[0] = flags & 0xff
  const view = new DataView(out.buffer, out.byteOffset, 5)
  view.setUint32(1, payload.byteLength, false)
  out.set(payload, 5)
  return out
}

export async function gunzipBytes(compressed: Uint8Array): Promise<Uint8Array> {
  if (typeof DecompressionStream !== "function") {
    throw new ConnectStreamError("internal", "DecompressionStream is unavailable in this runtime")
  }
  const ds = new DecompressionStream("gzip")
  const writer = ds.writable.getWriter()
  const copy = new Uint8Array(compressed.byteLength)
  copy.set(compressed)
  const writePromise = writer.write(copy).then(() => writer.close())

  const chunks: Uint8Array[] = []
  let total = 0
  const reader = ds.readable.getReader()
  try {
    for (;;) {
      const { value, done } = await reader.read()
      if (done) break
      if (value && value.byteLength > 0) {
        chunks.push(value)
        total += value.byteLength
      }
    }
  } finally {
    reader.releaseLock()
  }
  await writePromise

  if (chunks.length === 1) return chunks[0]
  const out = new Uint8Array(total)
  let offset = 0
  for (const chunk of chunks) {
    out.set(chunk, offset)
    offset += chunk.byteLength
  }
  return out
}

interface ParsedEndStream {
  error?: { code?: string; message?: string }
}

const textDecoder = new TextDecoder()

function parseEndStreamPayload(bytes: Uint8Array): ParsedEndStream {
  try {
    const parsed = JSON.parse(textDecoder.decode(bytes)) as ParsedEndStream
    return parsed && typeof parsed === "object" ? parsed : {}
  } catch {
    return {}
  }
}

/**
 * Growable byte accumulator for streaming ConnectRPC envelopes without
 * O(N^2) allocations when chunks arrive fragmented across TCP frames.
 */
class EnvelopeByteBuffer {
  private buf = new Uint8Array(16 * 1024)
  private readPos = 0
  private writePos = 0

  get length(): number {
    return this.writePos - this.readPos
  }

  append(chunk: Uint8Array): void {
    const needed = chunk.byteLength
    if (this.buf.byteLength - this.writePos < needed) {
      const unread = this.length
      if (this.buf.byteLength - unread >= needed) {
        this.buf.copyWithin(0, this.readPos, this.writePos)
        this.readPos = 0
        this.writePos = unread
      } else {
        let nextCap = this.buf.byteLength * 2
        while (nextCap < unread + needed) nextCap *= 2
        const grown = new Uint8Array(nextCap)
        grown.set(this.buf.subarray(this.readPos, this.writePos), 0)
        this.buf = grown
        this.readPos = 0
        this.writePos = unread
      }
    }
    this.buf.set(chunk, this.writePos)
    this.writePos += needed
  }

  tryPopEnvelope(): { flags: number; data: Uint8Array } | null {
    if (this.length < 5) return null
    const view = new DataView(this.buf.buffer, this.buf.byteOffset + this.readPos, 5)
    const flags = view.getUint8(0)
    const frameLen = view.getUint32(1, false)
    if (frameLen > MAX_ENVELOPE_BYTES) {
      throw new ConnectStreamError("resource_exhausted", `Connect envelope exceeds max size (${frameLen} bytes)`)
    }
    if (this.length < 5 + frameLen) return null

    const data = this.buf.slice(this.readPos + 5, this.readPos + 5 + frameLen)
    this.readPos += 5 + frameLen
    if (this.readPos === this.writePos) {
      this.readPos = 0
      this.writePos = 0
    }
    return { flags, data }
  }
}

export interface ConnectGzipWatchFrame {
  message: WatchStreamResponse
  encodedBytes: number
  decodedBytes: number
  compressed: boolean
}

export interface ConnectGzipWatchOptions {
  baseUrl?: string
  request: PartialMessage<WatchStreamRequest>
  bearer?: string | null
  signal?: AbortSignal
  fetchImpl?: typeof fetch
  allowGzip?: boolean
}

/**
 * Opens WatchStream directly over Connect binary protobuf with per-envelope
 * gzip compression (`Connect-Accept-Encoding: gzip`), decoded natively via
 * the browser's C++ `DecompressionStream("gzip")`.
 */
export async function* openConnectGzipWatchStream(
  opts: ConnectGzipWatchOptions,
): AsyncGenerator<ConnectGzipWatchFrame, void, void> {
  const fetchFn = opts.fetchImpl ?? fetch
  const canGzip = (opts.allowGzip ?? true) && typeof DecompressionStream === "function"
  const reqMsg = new WatchStreamRequest(opts.request)
  const reqBody = encodeConnectEnvelope(reqMsg.toBinary(), 0)

  const headers: Record<string, string> = {
    "Content-Type": "application/connect+proto",
    "Connect-Protocol-Version": "1",
  }
  if (canGzip) {
    headers["Connect-Accept-Encoding"] = "gzip"
  }
  if (opts.bearer) {
    headers["Authorization"] = `Bearer ${opts.bearer}`
  }

  const bodyBuf = new Uint8Array(reqBody.byteLength)
  bodyBuf.set(reqBody)

  const resp = await fetchFn(`${opts.baseUrl ?? ""}${WATCH_STREAM_PATH}`, {
    method: "POST",
    credentials: "same-origin",
    headers,
    body: bodyBuf,
    signal: opts.signal,
  })

  if (resp.status === 401) {
    throw new UnauthorizedStreamError(opts.bearer ?? null)
  }
  if (!resp.ok) {
    throw new ConnectStreamError(
      resp.status === 429 || resp.status === 503 ? "unavailable" : "unknown",
      `WatchStream HTTP ${resp.status}`,
    )
  }
  if (!resp.body) {
    throw new ConnectStreamError("internal", "WatchStream response has no body")
  }

  const reader = resp.body.getReader()
  const buffer = new EnvelopeByteBuffer()
  let sawEndStream = false

  try {
    for (;;) {
      const { value, done } = await reader.read()
      if (done) break
      if (value && value.byteLength > 0) {
        buffer.append(value)
      }

      for (;;) {
        const env = buffer.tryPopEnvelope()
        if (!env) break

        const isCompressed = (env.flags & CONNECT_FLAG_COMPRESSED) === CONNECT_FLAG_COMPRESSED
        const isEndStream = (env.flags & CONNECT_FLAG_END_STREAM) === CONNECT_FLAG_END_STREAM
        const encodedBytes = env.data.byteLength + 5
        const payload = isCompressed ? await gunzipBytes(env.data) : env.data

        if (isEndStream) {
          sawEndStream = true
          const end = parseEndStreamPayload(payload)
          if (end.error) {
            throw new ConnectStreamError(
              end.error.code ?? "unknown",
              end.error.message ?? "WatchStream ended with error",
            )
          }
          continue
        }

        const message = WatchStreamResponse.fromBinary(payload)
        yield {
          message,
          encodedBytes,
          decodedBytes: payload.byteLength,
          compressed: isCompressed,
        }
      }
    }
  } finally {
    try {
      await reader.cancel()
    } catch {
      // Ignore cancel errors on aborted/closed readers.
    }
    reader.releaseLock()
  }

  if (opts.signal?.aborted) return
  if (!sawEndStream) {
    throw new ConnectStreamError("unavailable", "WatchStream closed before EndStream envelope")
  }
}
