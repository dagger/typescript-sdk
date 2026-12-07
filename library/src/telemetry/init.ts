import { getBooleanFromEnv } from "@opentelemetry/core"
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-proto"
import {
  defaultResource,
  detectResources,
  envDetector,
  hostDetector,
  processDetector,
  resourceFromAttributes,
} from "@opentelemetry/resources"
import {
  BatchSpanProcessor,
  type SpanProcessor,
} from "@opentelemetry/sdk-trace-base"
import { NodeTracerProvider } from "@opentelemetry/sdk-trace-node"

import { LiveProcessor } from "./live_processor.js"

const SERVICE_NAME = "dagger-typescript-sdk"

/*
 * Look for variables prefixed with OTel to see if OpenTelemetry is configured.
 */
function otelConfigured(): boolean {
  return Object.keys(process.env).some((key) => key.startsWith("OTEL_"))
}
/**
 * Batch span processor scheduler delays.
 * We set to 100ms so it's almost live.
 */
const NEARLY_IMMEDIATE = 100

/**
 * A wrapper around the OpenTelemetry SDK to configure it for Dagger.
 */
export class DaggerOtelConfigurator {
  private is_configured = false

  private sdk?: NodeTracerProvider

  /**
   * Initialize the Open Telemetry SDK if enabled or not already configured.
   */
  initialize() {
    if (this.is_configured) {
      return
    }
    this.configure()
    this.is_configured = true
  }

  configure() {
    if (!otelConfigured()) {
      return
    }

    if (getBooleanFromEnv("OTEL_SDK_DISABLED") ?? true) {
      return
    }

    this.setupEnv()

    const exporter = new OTLPTraceExporter()

    let processor: SpanProcessor
    if (process.env.OTEL_EXPORTER_OTLP_TRACES_LIVE !== undefined) {
      processor = new LiveProcessor(exporter, {
        scheduledDelayMillis: NEARLY_IMMEDIATE,
      })
    } else {
      processor = new BatchSpanProcessor(exporter, {
        scheduledDelayMillis: NEARLY_IMMEDIATE,
      })
    }

    // The provider NodeSDK would have built for traces, built directly.
    // NodeSDK is where the OpenTelemetry install gets its size: it wires a
    // metrics and a logs pipeline this SDK never emits to, and reaches every
    // exporter and propagator it could be asked for — gRPC, protobuf, the
    // config validator. @dagger.io/connect imports this layer, so every module
    // call parses all of it: 2.7 MB of a 5.8 MB dispatcher bundle, 41ms of its
    // load, and 53 MB of what the layer installs. The resource is the one
    // NodeSDK composes, detectors included, so spans keep the attributes they
    // had.
    this.sdk = new NodeTracerProvider({
      resource: defaultResource()
        .merge(
          detectResources({
            detectors: [envDetector, processDetector, hostDetector],
          }),
        )
        // The attribute name rather than semantic-conventions' constant for it:
        // one string is not worth the dependency.
        .merge(resourceFromAttributes({ "service.name": SERVICE_NAME })),
      spanProcessors: [processor],
    })

    // register, not start: it registers the provider *and* the context manager
    // and W3C propagator, which is what getContext() reads TRACEPARENT through.
    // Only OTEL_PROPAGATORS is left behind — NodeSDK honoured it, and nothing
    // reaching a Dagger engine sets it.
    this.sdk.register()
  }

  /**
   * Shutdown the Open Telemetry SDK to flush traces and metrics and close the connection.
   */
  async close() {
    if (this.sdk) {
      await this.sdk.shutdown()
    }
  }

  /**
   * Setup environment for auto-configuring the SDK.
   */
  setupEnv() {
    // TODO: The insecure flag should be set by the shim instead of the SDK.
    Object.entries(process.env).forEach(([key, value]) => {
      if (
        key.startsWith("OTEL_") &&
        key.endsWith("_ENDPOINT") &&
        value?.startsWith("http://")
      ) {
        const insecure = key.replace(/_ENDPOINT$/, "_INSECURE")
        if (process.env[insecure] === undefined) {
          process.env[insecure] = "true"
        }
      }
    })
  }
}
