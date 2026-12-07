/**
 * The `@dagger.io/session` entry point: everything needed to establish a Dagger
 * session and talk to it, and nothing that knows what the API looks like.
 *
 * `core` and `module` reach this through the package specifier rather than a
 * relative path, which is what lets them be published separately. Inside this
 * repo npm workspaces symlink that specifier here and `exports` points it at
 * `dist/`, so a consumer typechecks against built declarations and `tsc -b`
 * has to run first. Resolving to source instead was tried and rejected; see
 * design/package-split.md.
 */
export * from "./errors/index.js"

export { Context, BaseClient } from "./context.js"
export type { ServeSpec } from "./context.js"

export type { ConnectOpts } from "./connectOpts.js"
export { withSession } from "./connect.js"

export { setEngineVersion } from "./provisioning/engineVersion.js"

export { Connection, globalConnection } from "./graphql/connection.js"
export { withGQLClient } from "./graphql/connect.js"
export { computeQuery } from "./graphql/compute_query.js"
export type { QueryTree, Metadata } from "./graphql/compute_query.js"

export { shared } from "./shared.js"
