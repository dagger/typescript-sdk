# Vendoring record

`library/` is a copy of `sdk/typescript` from [dagger/dagger][upstream], not a
fork with an upstream remote. There is no merge base git can compute for you, so
this file is it: what was copied, from where, what was changed on the way in, and
how to do it again.

Keeping it accurate is the whole point. A re-vendor without a recorded delta list
is a blind overwrite, and the deltas below are small enough to lose without
noticing.

[upstream]: https://github.com/dagger/dagger/tree/main/sdk/typescript

## Current source

| | |
|---|---|
| Repository | `github.com/dagger/dagger` |
| Path | `sdk/typescript` |
| Tag | `v1.0.0-beta.11` |
| Commit | `a4e1e4ff663e5e51c2b96c2c0772f3d2f00cfb94` |

The tag is not incidental. This repo ships a library *built* for one engine
release, so the vendored sources, the bindings generated from them, the
committed `bundle/`, and the Go generator all move together or not at all.

## The target release has moved ahead of the tag

`typescript-sdk.dang`'s `bundleEngineVersion` is `v1.0.0`, and the tag
above is still beta.11. That is a deliberate separation of two facts the rule
above had treated as one: where the sources were copied *from*, and which engine
release the bundle is paired *with*.

The pairing first moved to beta.15, because a module now generates an
`[entrypoint]` by default and beta.15 is the first release that reads one
(dagger/dagger#14038). It then moved on to beta.16 with the engine the nested
check suite runs in — `engine-e2e`'s `engine-dev` pin — which went to the
oldest release carrying `dagger check --parallel` (dagger/dagger#14459), the
only way to stop ~70 nested checks starting at once. beta.17, beta.18, beta.20,
beta.23, beta.24, beta.25, beta.28, beta.33, beta.34 and now v1.0.0 each moved for the same plain reason: that was
the current release, and a pairing one release behind puts
`packager:library-bindings/stale` red on whatever engine people actually run.
beta.19, beta.21, beta.22, beta.26, beta.27 and beta.29 to beta.32 were never paired with; the current release
supersedes them and each step is taken in one go.

Those two are not free to move apart: `packager:library-bindings/stale`
regenerates `src/core/client.gen.ts` from the *running* engine's core schema, so
the pinned engine is what decides whether the committed bindings are current.

This file lagged one release behind that rule. The beta.18 step rode along in a
feature change (#86) rather than a pairing chore of its own, and nothing here
was updated with it, so the paragraphs above read beta.17 while the SDK was
already on beta.18. The beta.20 numbers below are therefore measured against
beta.18, the release actually superseded, not against beta.17.

The sources did not move either time, because nothing required them to:

- `src/core/client.gen.ts` is regenerated here, not vendored, and
  `packager:library-bindings/stale` is green inside the pinned engine, in
  v1.0.0's view — so the bindings half of the pairing is already v1.0.0's.
- `runtimes:{node,bun,deno}-runs-check` load and run modules built from the
  committed `bundle/` in that same engine.

So this is vendoring lag, not a broken pairing: upstream's beta.12–v1.0.0
changes to the runtime sources (introspector, decorators, registry,
`compute_query`) are improvements
this repo has not taken, and several of those files carry local work that a
re-vendor has to merge against rather than overwrite. Taking them is its own
change, and it is what moves the tag.

None of the pairing steps so far has added much to that lag. Across beta.15 → beta.16 upstream's `sdk/typescript` changed four
files, three of them outside what is vendored: `runtime/dagger.json` became
`runtime/dagger-module.toml` (the Go runtime module stays upstream),
`src/api/client.gen.ts` is regenerated here rather than copied, and
`src/api/test/api.spec.ts` is test tooling. The fourth is the one generated line
in `src/provisioning/default.ts` that records `CLI_VERSION`. That file is gone
here: the CLI a client downloads follows the pairing core announces, so it is the
same release as the bindings rather than a separately generated number. Nothing
regenerated it once this repo split off upstream's release pipeline — that
generator writes `sdk/typescript/src/provisioning/default.ts`, the path upstream
still has — so it sat at `1.0.0-beta.11`. It only matters when connecting from
outside an engine.

beta.17 added three core fields to the regenerated bindings
(`Module.contextDirectory`, `Module.sourceSubpath`, and a `private` argument) —
34 lines, purely additive, so a module built against the previous bundle still
ran on beta.17. The rebuilt bundle grew by under 1.5 KB in total.

beta.18 → beta.20 is a larger step but the same shape: `src/core/client.gen.ts`
moves +835/−101, and the export set only grows, 118 types to 124. The six new
ones are a core naming API — `AcronymStyle`, `Casing`, `Identifier`,
`IdentifierWord`, `IdentifierWordKind` and `NamingTerm`. **Nothing is removed**,
which is what the 101 deleted lines could have meant and do not: they are
in-place rewrites of existing declarations, the largest being
`InterfaceTypeDef`'s constructor dropping `_description`, `_name` and
`_sourceModuleName`. Those are internals of the generated client, not surface a
module calls, so a module built against the previous bundle still runs on
beta.20. The rebuilt bundle grew ~25.4 KB in total (core.js +8.6 KB, core.d.ts
+10.0 KB, introspector.js +6.8 KB).

beta.20 → beta.23 is the first step that **removes** surface. beta.21's schema
is beta.20's, byte for byte; beta.22's and beta.23's are each other's. So the
whole move is beta.22's identifier-casing cut, taken in one go:
`src/core/client.gen.ts` moves +102/−150, and the export count stays at 336
because two go and two arrive. Gone are `Artifacts.values()` and the
`ArtifactResult` it returned, with `ArtifactsValuesOpts`; `Artifacts.items()`
stays and only its docstring changes. Arriving are
`Container.withMountedFiles()` and `File.extract()`. A module built against the
previous bundle and calling `values()` does **not** run on beta.23 — the first
pairing step where that is true, so it is the one to name in a release note. The
rebuilt bundle is roughly flat: core.js −1.2 KB, introspector.js −1.2 KB,
core.d.ts +4.1 KB.

beta.23 → beta.24 goes back to the additive shape, and is the smallest step yet:
`src/core/client.gen.ts` moves +34/−0 and the export set does not move at all,
because what arrives are three arguments on opts types that already existed —
`ContainerWithExecOpts.transparentHugePages`, and `include`/`exclude` on
`FileExtractOpts`. Nothing is removed, so a module built against the beta.23
bundle still runs on beta.24. `core.js` and `introspector.js` come out byte for
byte identical and only `core.d.ts` grows, by 2.7 KB — the whole step is types.

beta.24 → beta.25 is the first pairing step with no API delta at all. beta.25's
core schema is beta.24's, byte for byte: `src/core/client.gen.ts` regenerates
unchanged inside a beta.25 engine, and `core.d.ts` does not move either. The only
thing that moves is `ENGINE_VERSION`, which the bundle build copies into
`engine-version.txt` and compiles into `core.js` and `introspector.js` — one
embedded string each, net zero bytes. Nothing is removed, so a module built
against the beta.24 bundle still runs on beta.25. Same shape as beta.20 →
beta.21, which was never paired with; this one is, because it is the current
release.

beta.25 → beta.28 is the first pairing step since beta.20 with a real API
delta, and the largest naming one so far. beta.26 reworked how the schema spells
identifiers: `src/core/client.gen.ts` moves by 746 lines and `core.d.ts` by 345,
and **53** of those are case-only renames — `insecureSkipTLSVerify` →
`insecureSkipTlsVerify`, `expectedRemoteSHA` → `expectedRemoteSha`, and enum
wire values from `"Default"` to `"DEFAULT"`, `"EStarGZ"` to `"ESTARGZ"`.
`Client.formatIdentifiers` is gone, onto a new `Naming` object
(`ClientNamingOpts`, `NamingFormatIdentifiersOpts`, `NamingModuleOpts`,
`ModuleNaming`). The additions are ordinary: `resolveBrokenSymlinks` on
directory selection, `FileSyncOpts.keyByContent`, `DirectoryDirectoryOpts`,
`ModuleSourceClientSchemaIntrospectionJSONOpts` (named by the engine's styling,
see `client.gen.ts` below). beta.26 and beta.27 are skipped as pairings of their
own: the current release supersedes them.

The floor still does not move, and that is measured rather than assumed. A
module generated by this branch loads *and runs* on beta.26 and beta.25,
including a call that uses one of the renamed wire values
(`withMountedCache(..., { sharing: CacheSharingMode.Default })`, which sends
`"DEFAULT"`): the library tells the session it starts to serve this release's view
and the engine answers in that view's names. So the rename reaches what this
SDK generates, not what that output can run against.

What it does reach is this repo's own module. `typescript-sdk` no longer loads
on beta.25, because the same rework renamed the types a dependency contributes:
`sdk-helpers` now prefixes them `SDKHelpers`, treating SDK as an initialism,
where it was `SdkHelpers`. The three signatures in `typescript-sdk.dang` naming
`SdkHelpersDangConfig` moved with it. That one is a hard switch in both
directions — the new name is unresolved on beta.25, the old one on beta.26+ —
and it is why this pairing cannot be a version string alone.

beta.27 → beta.28 adds nothing to any of that: the bindings move by 14 lines and
every one of them is a doc comment — abbreviated SHAs now expand by fetching the
refs a remote advertises, and a workspace mount is editable rather than
read-only, with `withoutMount` to remove it. No signature, symbol or enum value
moves, and `SDKHelpers` still holds, so beta.26's hard switch is not re-crossed
here. beta.27 was never paired with: it released before the core package landed,
so nothing was ever published against it.

beta.28 → beta.33 is the largest step so far: `src/core/client.gen.ts` moves
+2292/−944 and the export set grows from 400 to 420. Removed are
`Service.endpoint()` with its `ServiceEndpointOpts`, replaced by
`endpointByPort()`, `endpointByName()` and `endpointByPath()`, which return the
new `ServiceEndpoint`; `Artifacts.pathDefinitions()`,
`Artifacts.dimensionItems()` and the `ArtifactPath` they returned, replaced by
`Artifacts.matrices()`; and `LLM.withoutDefaultSystemPrompt()`. The additions
include sockets (`Client.socketListener()`, `SocketListener`, `SocketServer`,
`Container.asStdioServer()`), `Host.tunnel()` returning a `HostTunnel`, the
credential providers `GitHTTPAuthProvider` and `ContainerRegistryAuthProvider`,
`Client.prompt()` and the `ForwardLevel` enum. The regenerated file is byte for
byte the `packages/core/client.gen.ts` that dagger/dagger publishes as
`@dagger.io/core@1.0.0-beta.33`. The rebuilt bundle grows: core.js +12.2 KB,
core.d.ts +31.1 KB, introspector.js +11.0 KB.

The engine only drops `Service.endpoint` and `LLM.withoutDefaultSystemPrompt`
from views before beta.33's. A module that declares an earlier release keeps
them. Regenerated against this bundle, a module that calls one no longer
compiles. dagger/dagger's changelog says the Artifacts change reaches clients
requesting beta.31 or beta.32 too.

The `engine-dev` pin is not the beta.33 tag. A fresh build of the tag installs
the latest TypeScript for dagger/dagger's own SDK, and 7.1.2 breaks its
declaration bundle. So the pin is the merge of dagger/dagger#15587, which fixes
that. That build reports v1.0.0-beta.34 and serves one field gated to beta.34's
view, `AgentMessage.edit`. So `library-bindings` now introspects in the view of
core's `ENGINE_VERSION`, by setting `DAGGER_CLIENT_VERSION` on its execs,
instead of the engine's own. On an engine at the paired release that changes
nothing.

The bindings do not bring beta.33's new hand-written core. Upstream's
`packages/core` now exports `socket`, `gitHTTPAuth` and `registryAuth`, built on
`reverse.ts`, `streams.ts` and `stream.gen.ts`, with three more dependencies:
`@grpc/grpc-js`, `@grpc/proto-loader` and `@opentelemetry/api`. The published
`@dagger.io/core@1.0.0-beta.33` carries them, so a registry scope pinned to it
has them. `src/core` here does not, and neither does `bundle/core.js`.

beta.33 → beta.34 is small: `src/core/client.gen.ts` moves +29/−1. It adds
`AgentMessage.edit()`, the field the beta.33 pairing kept out of the bindings,
and rewords the caching note of `Client.prompt()`. No symbol is removed. The
regenerated file is byte for byte the `packages/core/client.gen.ts` at the
dagger/dagger v1.0.0-beta.34 tag. The bundle grows by under 1 KB. The
`engine-dev` pin is the tag's commit again, because the tag builds.

beta.34 → v1.0.0 moves no binding. `packages/core/client.gen.ts` is byte for
byte the same at the dagger/dagger v1.0.0 and v1.0.0-beta.34 tags, and so is
`src/core/client.gen.ts` here. `dagger generate` on a v1.0.0 engine changes
nothing beyond the release the bundle announces, `v1.0.0`. Upstream's
TypeScript sources change only the CLI release `provisioning/default.ts`
downloads. The `engine-dev` pin is the v1.0.0 tag's commit, `fdc58037`.

## What was left behind

Deliberately not copied, and not to be copied by a future import:

- **The Go runtime module** (`runtime/`) — stays upstream; the engine owns it.
- **`dagger.json`** — a stray module config here would be discovered as a
  workspace module.
- **`src/core/client.gen.ts`** (upstream `src/api/client.gen.ts`) — regenerated
  by `.dagger/modules/packager`'s `library-bindings`, not vendored. It no longer
  reproduces upstream's file byte-for-byte: it sits at a different path and
  imports the runtime from `../session/context.js`, and the identifiers it
  derives from schema names (enum member keys, enum converters, `Opts` types)
  are styled by the engine's `formatIdentifiers` with acronyms in capitals:
  `NetworkProtocol.TCP`, `ClientHTTPOpts`, where upstream writes `Tcp` and
  `ClientHttpOpts`. What still has to hold is that regenerating it here is a
  no-op.
- **Test and lint tooling, and the upstream changelog** — not part of the
  library.

## Local deltas

Everything else tracks upstream verbatim. These are the exceptions, and this
list is exhaustive — if an import produces a diff outside it, that diff is
either a new upstream change (fine) or a delta being dropped (not fine).

| File | Delta | Why |
|---|---|---|
| `package.json` | `scripts` removed | All pointed at things this repo does not have (mocha/eslint/tsx wiring, `../../docs/current_docs`). The packager owns how the bundle is built; see `.dagger/modules/packager/main.dang`. |
| `package.json` | `devDependencies` and `resolutions` trimmed | Kept to what the bundle build and the vendored test suite actually use: `rollup`, `rollup-plugin-dts`, the `@types` the declaration build needs, and `mocha`/`ts-node`/`@types/mocha` for `library-tests`. |
| `src/index.ts` | `entrypoint` no longer re-exported | It is the *dynamic* dispatcher, and re-exporting it drags the introspector — and so the TypeScript compiler — into `bundle/core.js`, which every module loads on every call. Importing the compiler costs about twice what the rest of the bundle costs, for something a generated module never calls: it carries a static `__dagger.entrypoint.ts` instead. `bundle/index.ts` drops the matching re-export. `packager:module-bundle-check` fails if the compiler reappears. |
| `package.json` | `version`, `author`, `license`, package metadata | **Tracks upstream.** Nothing here is published, so a local value is a delta that buys nothing and costs an import. Leave them alone. |
| `package.json` | `graphql` moved from `^17.0.1` to `^16.14.2` | `graphql-request@7.4.0` — the latest, and there is no v8 — peers on `graphql "14 - 16"`, so upstream's `^17.0.1` is a tree npm refuses outright with `ERESOLVE`. bun and yarn install it without a word, which is why it went unnoticed on both sides. Our own use of `graphql` is two `import type`s, so the range only has to satisfy the runtime dependency. Costs 182 KB off `bundle/core.js`. `packager:manifest-installs-check` holds it, and upstream has the same conflict — this is a fix waiting to go the other way. |
| `package.json` | `dependencies` made honest: 7 removed, 2 added | Computed, not read: `packager:manifest-is-honest-check` walks the compiled package's imports and compares them with what it declares. `@grpc/grpc-js`, `@lifeomic/axios-fetch`, `graphql-tag`, `@opentelemetry/exporter-jaeger`, `@opentelemetry/exporter-trace-otlp-http`, `@opentelemetry/sdk-metrics` and `@opentelemetry/semantic-conventions` are imported nowhere — 44 MB and 41 packages a consumer installed for nothing. `@opentelemetry/exporter-trace-otlp-proto` and `sdk-trace-base` are imported by `telemetry/` and were not declared, resolving only because `sdk-node` happens to pull them. `bundle/core.js` is unchanged by all of it, which is what says the seven were really unused. Upstream has the same manifest. |
| `yarn.lock` | Deliberately *not* updated for that | `bun install --yarn` rewrites the whole file in bun's style, moving transitives the change has nothing to do with. `bun.lock` is what pins these, and `bun install --frozen-lockfile` was verified to resolve correctly against the untouched `yarn.lock` — the stale top-level ranges it leaves behind are inert, because nothing requests them. |
| `src/{session,core,module,telemetry}/package.json`, `…/tsconfig.json`, `tsconfig.base.json` | Added (not upstream) | The layers are npm workspace members: a committed manifest each, pinning siblings at the version last released, and a composite tsconfig each so `tsc -b` builds them into their own `dist/` in dependency order. `tsconfig.base.json` is the root options the four extend. `design/package-split.md`, "Local development". |
| `package.json` | `workspaces` declared | Over `src/<layer>`, so one install symlinks `node_modules/@dagger.io/*` to the layers. The one resolution story the bundle, the tests and a publish all use — resolving some imports to source and others to `dist/` put two copies of every layer in the bundle, measured. |
| `src/index.ts`, `src/connection.ts` | Import the layers as packages | `@dagger.io/{session,core,module,telemetry}` rather than relative paths, so the facade is a dependant of the four rather than a copy of them. `BaseClient`/`Context` are re-exported explicitly because `core` and `session` both star-export `BaseClient`. |
| `src/module/introspector/test/testdata/collections/index.ts` | Imports `decorators.js` and `core/client.gen.js` by source path instead of the facade | The scan discards declaration files, and through the facade the layers resolve to `dist/*.d.ts` — so this fixture, the one that needs resolvable *types*, lost `CollectionDelta`. The other six fixtures only use decorator names and are unchanged. |
| `bun.lock` | Added (not upstream) | `yarn.lock` is a yarn v1 file that does not pin everything bun resolves; without `bun.lock` a rebuild days later drifts. Both are load-bearing — see `libraryBundle`'s doc comment. |
| `.mocharc.json` | Added (not upstream) | Runs the vendored introspector suite against `src/`. |
| `src/module/introspector/typescript_module/ast.ts` | `sdkPathAliases` feeds `paths` to `ts.createProgram` | Upstream scans a module from inside its own installed tree, where node_modules and a tsconfig already say what `@dagger.io/dagger` is. This SDK scans it in a bare container that has neither, and an unresolved SDK import does not fail the scan — the error type it yields still *prints* the written name, so the scan half-works and falls over only on signatures a name cannot carry (dagger/typescript-sdk#69). |
| `src/module/introspector/test/testdata/coreEnumDefault/index.ts` | `NetworkProtocol.UDP` instead of `NetworkProtocol.Udp` | Follows the engine-styled enum keys of this repo's `client.gen.ts` (see above). |
| `src/module/introspector/test/scan.spec.ts`, `test/testdata/sdkAlias/` | `sdkAlias` fixture and the case driving it | Guards the row above: the only fixture laid out as a module's source *beside* its generated SDK rather than as a flat directory, which is the layout the aliases exist for. |
| `bundle/` | Built here, committed | Not upstream at all. Produced by `packager:library-bundle`. |
| `src/core/core.ts` | **Local.** The runtime indirection `client.gen.ts` reaches through `./core.js`, re-exporting from `@dagger.io/session` | Added by #119 so one specifier works in both places: beside a module's copy it is the library bundle, inside the library's own source it is this file. By *package name* rather than `../session/context.js`, because `core` is its own npm package here — a relative path out of it emits verbatim into `core/dist/core.js` and resolves to `core/session/context.js`, nothing at all, and the tarball is broken while the build stays clean. `e2e:registry:published-layers-check` installs `core` and imports it, which is what would catch that. |
| `src/core/engineVersion.ts`, `src/session/provisioning/engineVersion.ts`, `bin.ts` | **Local.** The engine release the library targets, `--version` on the `dagger session` it starts, and the CLI release it downloads | Upstream's library and CLI share one release, so its session announces the right version by itself and `provisioning/default.ts` records the CLI's. Here the two are one number, and it lives in `core`: core is published per engine release, so its npm version *is* the pairing, and bindings cannot resolve one release while their view is another. Core announces it to the session layer on import, because `connection` lives in `connect`, which depends on session and not on core — session holds the setter and a fallback for a session started with no bindings. The bundle build copies the constant to `bundle/engine-version.txt`, which the SDK reads as its pairing, and `e2e:version/library-announces-version-check` holds all of it in the bundle. |
| `src/` | **Relaid out into layers** | `common/` + `connect.ts` + `connectOpts.ts` + `provisioning/` became `session/`; `api/` became `core/`. The layering — session ← core ← module, telemetry to one side — is what lets these ship as separate packages later, and `packager:layering-check` holds it. See `design/package-split.md`. This is the largest delta in this table and the one an import is most likely to fight. |
| `src/core/connect.ts` | `connect` split out of `connection` | Upstream keeps both in `src/connect.ts`, but `connect` constructs a `Client` and so belongs with the bindings, while `connection` only establishes a session. Same split as the Go SDK's `dagger.Connect` vs `core.NewQuery`. |
| `src/session/shared.ts` | Added (not upstream) | `globalConnection` and `registry` are held on `globalThis` under `Symbol.for`, so two copies of the session package in one tree still share one instance. Measured: without it the decorator writes one registry and the dispatcher reads another, on npm, bun and deno alike. |
| `src/connection.ts` | Added; `connection` moved out of `src/connect.ts` | `connection` composes a session with the tracer's lifetime, so it belongs to neither layer — upstream has it in `src/connect.ts`, which makes `session` depend on `telemetry` and puts ~2.4 MB of OpenTelemetry SDK in every consumer's closure. What stays in `src/session/connect.ts` is `withSession`, the session half. `packager:layering-check` asserts that no layer reaches `telemetry`. |
| `src/module/entrypoint/`, `src/module/executor.ts` | **Deleted** | The dynamic dispatcher and everything only it reached — ~820 lines unreachable from both bundle entry points once `src/index.ts` stopped exporting `entrypoint`. `load()` survives as `src/module/introspector/load.ts`; `register.ts` and `introspection_entrypoint.ts` moved beside it. Still live upstream, so an import will keep offering them back — the collections feature arrived that way, adding `__daggerCollectionBase` threading to `loadParentState`/`loadResult` and a `collection_state.spec.ts` covering it. Both are dispatcher-only: the field appears nowhere else upstream, and the static entrypoint registers collections through the typedef (`entrypoint_typedef.go`) without it. The spec goes with the code it tests; `collection_validation.spec.ts`, which covers the introspector, stays. |

## What has to move with upstream

Two things here are duplicated outside `library/`, so an import that changes one
has to change the other:

- **Function registration.** `src/module/introspector/register.ts`'s
  `Register.addFunction` builds engine registration calls at runtime;
  `helpers/codegen/generator/typescript/templates/entrypoint_functions.go`'s
  `renderFunctionExpr` emits the same calls as static text for the generated
  entrypoint. Both are live. Nothing enforces that they agree, so a new
  decorator needs teaching to both, plus regenerated goldens.
- **The generator itself.** `helpers/codegen` is a port of upstream's TypeScript
  generator, not vendored, and moves on the same bumps. A three-way merge
  against the new tag is part of the import, not a follow-up.

## Re-vendoring

1. Pick the target tag. It must be the engine release this SDK is bumping to.
2. Check out `dagger/dagger` at that tag and copy `sdk/typescript` over
   `library/`, honoring **What was left behind** above.
3. Three-way merge the deltas in the table back in. Diffing the new upstream
   tree against the old one — not against `library/` — is what tells you whether
   upstream touched a file you had changed.
4. Regenerate, bindings first and bundle second, as **two separate runs**:

   ```shell
   dagger generate packager:library-bindings
   dagger generate packager:library-bundle
   ```

   `dagger generate packager` runs both against the same input snapshot, so the
   bundle gets built from the pre-regeneration bindings and comes out stale on
   the very change that moved them. Both are `@generate` functions, so the
   engine surfaces them as checks that fail when the committed output is stale —
   run the bundle again until it reports no changes.
5. Run `packager:library-tests` and the runtime checks. The runtimes group is the
   only thing that executes a generated module end to end.
6. Update the **Current source** table and any row of the delta table that moved.

Yarn-style scoped `resolutions` (`mocha/minimatch`, `mocha/serialize-javascript`)
were dropped on this import and are *not* restored: bun does not honor that
spelling — only the flat keys reach `bun.lock`'s `overrides` — and the lock
already resolves the versions they were reaching for.
