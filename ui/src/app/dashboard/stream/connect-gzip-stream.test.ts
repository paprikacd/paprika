import { describe, expect, it, vi } from "vitest"

import {
  StreamEntity,
  StreamHandshake,
  StreamRecord,
  StreamRecordBatch,
  StreamSeverity,
  StreamSignalKind,
  WatchStreamResponse,
} from "@/gen/paprika/stream/v1/stream_pb"
import {
  ConnectStreamError,
  encodeConnectEnvelope,
  openConnectGzipWatchStream,
  UnauthorizedStreamError,
} from "./connect-gzip-stream"

async function gzipBytes(raw: Uint8Array): Promise<Uint8Array> {
  const cs = new CompressionStream("gzip")
  const writer = cs.writable.getWriter()
  const copy = new Uint8Array(raw.byteLength)
  copy.set(raw)
  const writeP = writer.write(copy).then(() => writer.close())
  const chunks: Uint8Array[] = []
  let total = 0
  const reader = cs.readable.getReader()
  for (;;) {
    const { value, done } = await reader.read()
    if (done) break
    if (value) {
      chunks.push(value)
      total += value.byteLength
    }
  }
  await writeP
  const out = new Uint8Array(total)
  let off = 0
  for (const c of chunks) {
    out.set(c, off)
    off += c.byteLength
  }
  return out
}

function concatBytes(parts: Uint8Array[]): Uint8Array {
  const total = parts.reduce((sum, p) => sum + p.byteLength, 0)
  const out = new Uint8Array(total)
  let off = 0
  for (const p of parts) {
    out.set(p, off)
    off += p.byteLength
  }
  return out
}

function chunkedReadableStream(bytes: Uint8Array, chunkSize: number): ReadableStream<Uint8Array> {
  let offset = 0
  return new ReadableStream<Uint8Array>({
    pull(controller) {
      if (offset >= bytes.byteLength) {
        controller.close()
        return
      }
      const next = bytes.slice(offset, Math.min(bytes.byteLength, offset + chunkSize))
      offset += next.byteLength
      controller.enqueue(next)
    },
  })
}

describe("openConnectGzipWatchStream", () => {
  it("decodes fragmented gzip-compressed binary protobuf envelopes and EndStream trailers", async () => {
    const hsMsg = new WatchStreamResponse({
      payload: {
        case: "handshake",
        value: new StreamHandshake({
          currentSequence: 42n,
          snapshotRecords: Array.from({ length: 12 }, (_, i) =>
            new StreamRecord({
              sequence: BigInt(31 + i),
              id: `rec-${i}`,
              signal: StreamSignalKind.LOG,
              severity: StreamSeverity.WARNING,
              entity: new StreamEntity({ cluster: "prod-eu", namespace: "commerce", application: "checkout-api" }),
              summary: `Repeated log payload for gzip compression check #${i}`,
            }),
          ),
        }),
      },
    })
    const batchMsg = new WatchStreamResponse({
      payload: {
        case: "batch",
        value: new StreamRecordBatch({
          latestSequence: 43n,
          records: [
            new StreamRecord({
              sequence: 43n,
              id: "rec-live-43",
              signal: StreamSignalKind.K8S_EVENT,
              severity: StreamSeverity.ERROR,
              summary: "OOMKilled container checkout",
            }),
          ],
        }),
      },
    })

    const hsRaw = hsMsg.toBinary()
    const hsGz = await gzipBytes(hsRaw)
    expect(hsGz.byteLength).toBeLessThan(hsRaw.byteLength)

    const endJson = new TextEncoder().encode("{}")
    const wire = concatBytes([
      encodeConnectEnvelope(hsGz, 0x01), // compressed handshake
      encodeConnectEnvelope(batchMsg.toBinary(), 0x00), // uncompressed small batch
      encodeConnectEnvelope(await gzipBytes(endJson), 0x03), // compressed EndStream
    ])

    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
      new Response(chunkedReadableStream(wire, 11), {
        status: 200,
        headers: {
          "Content-Type": "application/connect+proto",
          "Connect-Content-Encoding": "gzip",
        },
      }),
    )

    const frames = []
    for await (const frame of openConnectGzipWatchStream({
      baseUrl: "http://127.0.0.1:3100",
      request: { includeSnapshot: true, snapshotLimit: 200 },
      bearer: "tok-123",
      fetchImpl: fetchMock,
    })) {
      frames.push(frame)
    }

    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe("http://127.0.0.1:3100/paprika.stream.v1.StreamService/WatchStream")
    const reqHeaders = init?.headers as Record<string, string>
    expect(reqHeaders["Content-Type"]).toBe("application/connect+proto")
    expect(reqHeaders["Connect-Accept-Encoding"]).toBe("gzip")
    expect(reqHeaders["Authorization"]).toBe("Bearer tok-123")

    expect(frames).toHaveLength(2)
    expect(frames[0].compressed).toBe(true)
    expect(frames[0].encodedBytes).toBeLessThan(frames[0].decodedBytes)
    expect(frames[0].message.payload.case).toBe("handshake")
    if (frames[0].message.payload.case === "handshake") {
      expect(frames[0].message.payload.value.snapshotRecords).toHaveLength(12)
    }
    expect(frames[1].compressed).toBe(false)
    expect(frames[1].message.payload.case).toBe("batch")
  })

  it("throws UnauthorizedStreamError on HTTP 401", async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(new Response(null, { status: 401 }))
    await expect(async () => {
      for await (const frame of openConnectGzipWatchStream({
        request: {},
        bearer: "expired-tok",
        fetchImpl: fetchMock,
      })) {
        expect(frame).toBeUndefined()
      }
    }).rejects.toThrow(UnauthorizedStreamError)
  })

  it("propagates structured Connect errors from EndStream trailers", async () => {
    const errTrailer = new TextEncoder().encode(
      JSON.stringify({ error: { code: "resource_exhausted", message: "too many live streams" } }),
    )
    const wire = encodeConnectEnvelope(errTrailer, 0x02)
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
      new Response(chunkedReadableStream(wire, 64), { status: 200 }),
    )
    await expect(async () => {
      for await (const frame of openConnectGzipWatchStream({
        request: {},
        fetchImpl: fetchMock,
      })) {
        expect(frame).toBeUndefined()
      }
    }).rejects.toThrow(ConnectStreamError)
  })
})
