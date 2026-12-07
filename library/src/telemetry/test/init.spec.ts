import assert from "assert"
import { createServer } from "http"
import type { AddressInfo } from "net"

import { getTracer, withTracing } from "../index.js"

describe("telemetry init", function () {
  // The bootstrap is a provider, a processor and an exporter wired by hand, and
  // every part of it is silent when it is wrong: a span that reaches no
  // exporter, or a resource that loses service.name, looks exactly like a
  // module that was never traced. So this stands up an OTLP endpoint and reads
  // what actually arrives on it.
  it("exports a span to the OTLP endpoint", async function () {
    const received: Buffer[] = []
    const paths: string[] = []
    const server = createServer((req, res) => {
      paths.push(req.url ?? "")
      const chunks: Buffer[] = []
      req.on("data", (chunk) => chunks.push(chunk))
      req.on("end", () => {
        received.push(Buffer.concat(chunks))
        res.writeHead(200, { "content-type": "application/x-protobuf" })
        res.end()
      })
    })
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve))
    const { port } = server.address() as AddressInfo

    // Telemetry stays off until something turns it on explicitly, and the
    // configurator is a per-process singleton — so this has to be the only
    // spec in the suite that traces anything.
    process.env.OTEL_SDK_DISABLED = "false"
    process.env.OTEL_EXPORTER_OTLP_TRACES_ENDPOINT = `http://127.0.0.1:${port}/v1/traces`

    try {
      await withTracing(async () => {
        await getTracer().startActiveSpan("spec span", async () => {})
      })
    } finally {
      await new Promise<void>((resolve) => server.close(() => resolve()))
    }

    assert.ok(received.length > 0, "the exporter posted nothing")
    assert.match(paths.join(" "), /\/v1\/traces/)

    // Protobuf leaves strings as their bytes, so both ends of the pipeline are
    // readable in the payload without decoding it.
    const payload = Buffer.concat(received).toString("latin1")
    assert.ok(payload.includes("spec span"), "the span never reached the exporter")
    assert.ok(
      payload.includes("dagger-typescript-sdk"),
      "service.name is missing from the resource",
    )
  })
})
