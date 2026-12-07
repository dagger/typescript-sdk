// The engine release a session is told to serve, and the CLI release it
// downloads when it has to provision one.
//
// Announced rather than declared here, because the layer that owns the pairing
// cannot be imported from this one: the bindings decide which release their view
// is (@dagger.io/core, whose npm version *is* that release), but `connection`
// lives in @dagger.io/connect, which depends on session and not on core. So core
// announces its pairing on import and a session serves whatever was announced.
// That keeps the view and the bindings asking for it the same release without
// session depending on either, and makes a pairing bump a core release alone.
//
// The fallback is for a session started with no bindings loaded, which has no
// pairing to honour.
const FALLBACK_ENGINE_VERSION = "v1.0.0-beta.28"

let announced: string | undefined

export function setEngineVersion(version: string) {
  announced = version
}

export function engineVersion(): string {
  return announced ?? FALLBACK_ENGINE_VERSION
}
