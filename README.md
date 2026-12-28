# typescript-sdk

A Dagger SDK for authoring Dagger modules and generating typed clients in
TypeScript.

This module implements the Dagger CLI 1.0 SDK provider interface. The engine
records SDK scopes in `dagger.toml`, sets the workspace cwd to one, and asks
this module for that scope's complete desired state through `findClientRoot` and
`generateScope`. The module writes the files it owns; the engine owns the
workspace bookkeeping, and its builtin TypeScript runtime executes what we
write.

Workspace state, module discovery and codegen go through the engine's native
`Workspace` and `ModuleSource` APIs. Generating a module's entrypoint asks the
engine how it names the module's own declarations (`ModuleSource.naming`,
dagger/dagger#14996, v1.0.0-beta.26). This module declares `engineVersion`
`v1.0.0`: install, init and generation all need an engine at that release or
newer. Module manifests are built with
[`dagger/sdk-helpers`](https://github.com/dagger/sdk-helpers), the one module
dependency.

## Install

Install the TypeScript SDK into your workspace:

```sh
dagger module install github.com/dagger/typescript-sdk
```

The engine inspects the installed module. Because it implements the complete
SDK-module interface, the engine also records it as an SDK, so `dagger module
init typescript` and `dagger module client add typescript` dispatch to it. List
what is registered with `dagger sdk list`.

Commands that write to the workspace print the diff and prompt for confirmation.
Pass `--auto-apply` to skip the prompt.

## Create a new module

Create a TypeScript SDK module under the default `.dagger/modules/<name>/`:

```sh
dagger module init typescript --name my-module
```

Pick a different location with `--path`:

```sh
dagger module init typescript --name my-module --path some/dir/my-module
```

Init writes the module's `dagger-module.toml`, seeds `src/index.ts` from a
template, and generates the module's own bindings, dispatch entrypoint and
runtime config in one step — there is no separate `dagger generate` afterwards.

The runtime decides which config files a module gets:

- `node` / `bun` → `package.json`, `tsconfig.json`
- `deno` → `deno.json`

Init never removes what is already at the target path. If `package.json`,
`tsconfig.json`, or `deno.json` are there, it merges Dagger-required keys into
them rather than overwriting — your scripts, path aliases, unstable flags, and
other custom settings are preserved — and any other file is left untouched.

A new module declares `typescript` 7 as a devDependency. Nothing compiles with
it at call time: it is your `tsc`'s and your editor's. A module keeps whatever
version it already declares, and under `legacyRuntime` the default stays
`5.9.3`, the engine's own TypeScript runtime default. So does a module on Yarn
Berry: its install brings devDependencies into every call, and before yarn
4.19 it cannot install TypeScript 7 at all — declare 7 there only with a newer
yarn.
For a module declaring TypeScript 6 or later, generation names `node` in
`compilerOptions.types`, which those versions no longer load on their own; for
7, it moves a `moduleResolution` of `node`, `node10` or `classic` — removed in
7 — to `Bundler`, the resolver a new module gets.

A scope whose module is still configured by a pre-1.0 `dagger.json` is migrated
on its first generation: the manifest is rewritten as `dagger-module.toml`, with
`source`, `include` and `[[dependencies]]` carried over, and the `dagger.json` is
removed. The module's own source is generated, never scaffolded over. Its
`engineVersion` is not carried over: a module is served the core API of the
release it pins, and a pre-1.0 pin yields bindings without `serveModule`, which
the generated clients call — so the migrated manifest is pinned to the release
this SDK's bundle is built for, and a `dagger-module.toml` still pinned to a
pre-1.0 release (`dagger setup` keeps the old pin) is raised the same way on its
next generation. The `/sdk` and `/__dagger.entrypoint.ts` lines the pre-1.0
engine put in the module's `.gitignore` go the same way — a 1.0 module commits
those files, and a stale line hides them from the engine — while every other
line stays.

### Settings

The SDK's settings become flags on `dagger module init` and `dagger module
client add`, and are persisted per scope in `dagger.toml`:

| Setting | Flag | Default |
| --- | --- | --- |
| `runtime` | `--runtime` | detected from the scope's config files, else `node` |
| `template` | `--template` | `default` (a small working module; `empty` is a bare `@object` class) |
| `packageManager` | `--package-manager` | unset |
| `baseImage` | `--base-image` | unset |
| `legacyRuntime` | `--legacy-runtime` | `false` (the module declares an `[entrypoint]`) |
| `noRemoteCoreLib` | `--no-remote-core-lib` | `false` (the layers resolve from npm); set it to carry the bundle in the scope. Implied by `legacyRuntime` |
| `globalClient` | `--global-client` | `false`, and implied wherever the library is carried — `noRemoteCoreLib`, or `legacyRuntime` |
| `targetVersion` | `--target-version` | unset (the release this SDK targets, the only one it accepts) |

```sh
dagger module init typescript --name my-module --runtime bun
dagger module init typescript --name my-module --template empty
dagger module init typescript --name my-module \
    --package-manager pnpm@8.15.4 \
    --base-image node:23.2.0-alpine
```

`runtime` is detected rather than defaulted, so adopting an existing project, or
regenerating a module created before the setting existed, does not silently move
a Bun or Deno project onto Node. Setting it moves the scope to that runtime on
the next generation. A switch adds the new runtime's config files and leaves the
old ones in place — a Node module moved to Deno gains a `deno.json` and keeps
its `package.json` and `tsconfig.json` until you remove them — because
generation never removes what it did not write.

`--package-manager` accepts the Node-standard `name@version` syntax (e.g.
`npm@10.7.0`, `pnpm@8.15.4`, `yarn@4.9.1`). It is only valid with the Node
runtime; Bun and Deno bundle their own. A yarn other than the 1.x the base
image ships is installed through corepack, and installs the module's
devDependencies along with the rest — Yarn Berry has no `--prod` of its own.

`--base-image` writes to `deno.json` for Deno modules and to `package.json`
otherwise — matching where the engine reads it from.

`--legacy-runtime` picks the loading path, and a module is on one of them: by
default it declares an `[entrypoint]` and carries an `entrypoint/` directory
holding `main.dang` plus the `__dagger.dispatch.ts` that program runs, which
needs an engine carrying
[dagger/dagger#14038][manifest-v2] — `v1.0.0-beta.15` or newer to load. Pass
the flag and the module declares a `[runtime]` with the
`__dagger.entrypoint.ts` that runtime execs instead. Generating either needs
`v1.0.0` or newer.

An existing module moves between the two on its next generation: set
`legacyRuntime` in the scope's settings in `dagger.toml` and run `dagger
generate`. Onto an entrypoint, the manifest drops `engineVersion`, `source`,
`include` and `[[dependencies]]` with the `[runtime]` they hang off. Back onto a
runtime, the manifest is written fresh — `engineVersion` pinned to the release
this SDK ships for, `[[dependencies]]` rebuilt from the scope's clients — and
`entrypoint/` and the `clients/` packages are removed. A `source` or `include`
the original manifest carried is not restored.

Pass it on a current engine too, for now: #14038 gates the entrypoint path on a
`manifestVersion` that the manifest builder has no field for, so an
`[entrypoint]` manifest written here reads as a runtime-less module and does not
load anywhere yet. The default is what the generated tree *should* be; the flag
is what runs today.

[manifest-v2]: https://github.com/dagger/dagger/pull/14038

### The engine release a module targets

Each release of this SDK targets one engine release: the one its library bundle
is built for, `v1.0.0` today. A module's core bindings, the
`client.gen.ts` in its `sdk/` or `clients/dagger/`, are the library's own copy,
generated for that release, and the library tells the session it starts to serve
that release. So the core follows the SDK release, not the engine: updating the
engine and running `dagger generate` writes nothing, and updating the SDK is
what changes the generated core.

A module that resolves the library from npm, the default, has no core copy of
its own. It installs `@dagger.io/core`, and its process declares the release it
installed, so that release decides the API the module gets. The engine serves a
module the API of the release it declares, however new the engine is. `module
init` pins core at the release of the engine running it, as
`>=1.0.0-beta.32 <1.0.0-beta.33` on a beta.32 engine (`~1.0.0-beta.32` under
Deno). From then on the pin is the module's own: `dagger generate` writes one
only where there is none, so updating the engine leaves the committed manifest
as it is.

What stays is the manifest's range. Which release an install resolves inside it
is up to the package manager. Under node and bun the range takes that release
and its republishes. Under Deno it is `~`, because Deno's npm specifiers accept
no `>=` form, and `~1.0.0-beta.32` also admits later betas. A fresh install can
resolve one of them with no manifest edit, and the module then declares the
newer release and gets its API. To hold one release under Deno, pin it exactly.

A new pin only uses a release that has a core on registry.npmjs.org.
dagger/dagger publishes one per release only as of `v1.0.0-beta.31`, and a dev
engine reports the release it will become. Where there is none, or npm cannot be
reached, init pins the SDK's own release.

To take a newer core, change the pin where the module keeps it and run `dagger
generate`:

- Edit the `@dagger.io/core` entry to the release you want, in `package.json`
  or under Deno in `deno.json`'s `imports`. Any form stays as written, so a
  module that wants to hold its core writes `"@dagger.io/core": "1.0.0-beta.31"`
  in `package.json`, and `"@dagger.io/core": "npm:@dagger.io/core@1.0.0-beta.31"`
  in `deno.json`. Under Deno the value has to keep the `npm:@dagger.io/core@`
  prefix: a value without it is not read as a pin, and generate pins the
  running engine's release in its place.
- Or delete the entry, and generate pins the running engine's release the way
  init does.

A `globalClient` module under node or bun leaves core to its facade, so its pin
is the one in `clients/dagger/package.json`: edit or delete the entry there. A
pin in the module's own `package.json` takes precedence, and the facade follows
it, so when both name one, move the one in `package.json`. Deleting only that
one leaves the facade's pin in place.

The clients for other modules, the `<module>.gen.ts` files, still come from
loading those modules on the running engine, which is the only way to get their
types. They can change when the engine does, and a dependency that uses a core
type newer than the targeted release does not type-check until the SDK targets
that release.

`targetVersion` pins the release a scope is generated for. This release of the
SDK ships one bundle, so the only value it accepts is its own release, with or
without the `v`; any other is refused by name, and an older release needs the
SDK release built for it.

### The Dagger version in `entrypoint/dang.toml`

Generating an entrypoint module writes `entrypoint/dang.toml`, with Dang language
`2.1` and `[imports.Dagger] dagger` set to the release the SDK targets. The
generated program also declares that release in `DAGGER_CLIENT_VERSION`, or the
release of the installed core when the library comes from npm. Language
`2.1` is the language the entrypoint is written in; parsing a versioned import
separately needs the Dang implementation at v2.2.0 or later, so older standalone
Dang tooling may reject the file.

The config is written before codegen reads the served module source's
`naming.version`, `name` and `originalName`. Those strings, not a source ID,
reach `Naming.module` in the generator. The import targets a release past the
identifier-casing cut (`v1.0.0-beta.26`), so a generated entrypoint selects the
module's declarations by the engine's identifier naming rules
(`NamingAppHTTPFetcher`, `e2eTest`), not by strcase.

The two values reach the engine separately:

- `DAGGER_CLIENT_VERSION`: `v1.0.0-beta.22` reads it, through
  [dagger/dagger#14881](https://github.com/dagger/dagger/pull/14881). Earlier
  releases do not.
- `dang.toml`: released engines through `v1.0.0-beta.22` ignore it, because they
  copy only `.dang` files when they evaluate an entrypoint.
  [dagger/dagger#14902](https://github.com/dagger/dagger/pull/14902), still open,
  reads the nearest `dang.toml` inside the module. Its version is meant to set the
  entrypoint's view, and the module process is meant to use that view by default.

`v1.0.0-beta.22` is the first prerelease with an API view of its own;
`v1.0.0-beta.20` and `v1.0.0-beta.21` share one.

The `version` checks read what generation writes, which does not depend on the
engine running them. No check shows either value taking effect at run time. An
existing module gets the file on its next `dagger generate`.

An entrypoint this SDK generated has its Dagger version managed: `dagger = true`
or another version is replaced on every generation. Other settings and imports
are kept by value. The file is rendered through TOML, so **its comments and
formatting are lost** the first time it changes.

Generation refuses, and writes nothing, when the file:

- declares a Dang language other than `2.1`
- gives the `Dagger` import a `path` or a non-empty `endpoint`
- pins another Dagger import to a different release, or gives a versioned one a
  non-empty `endpoint`

Spellings of the target release that `targetVersion` accepts count as that
release.

It also refuses a `Dagger` version it did not generate, in an
`entrypoint/dang.toml` beside a remote or hand-written entrypoint, which
generation replaces.

#14902 does not merge files, so generation refuses to lose settings from the file that
governs the local entrypoint it replaces: the nearest `dang.toml` from that
entrypoint's source up to the module root, even when `entrypoint/dang.toml`
already exists. A module-root file is also refused when a new
`entrypoint/dang.toml` would shadow it. That covers a differing pin and any
setting other than the Dagger version. Move the settings to
`entrypoint/dang.toml`; relative paths are not rebased for you. Generation does
not read a `dang.toml` above the module, which #14902 also ignores, and leaves it
alone. The same goes for one that only shares a remote entrypoint's leading path
segments.

A local entrypoint source that leaves the module directory is refused, as the
engine refuses it. Fix `source` in `dagger-module.toml` first.

Moving a generated module to `legacyRuntime` removes `entrypoint/dang.toml` only
when it still says exactly what generation writes. A file that stays keeps its
contents, and moving back keeps them too as long as its `Dagger` version is the
target release. Otherwise generation refuses until you update or remove that
version.

## Generate a typed client

Record a client for a module in the current scope:

```sh
dagger module client add typescript .dagger/modules/api
dagger module client add typescript github.com/acme/payments
```

There is no path argument: the SDK picks the layout. Which scope the client
lands in comes from `findClientRoot`, which answers with the directory of the
nearest `package.json`, `deno.json`, `deno.jsonc` or `tsconfig.json` above your
cwd — so a client belongs to the TypeScript project you are standing in. A
directory with no TypeScript project above it is not a scope this SDK can claim.

What a scope gets depends on what the scope is:

| Scope | Client output |
| --- | --- |
| A module | `clients/` (the library plus its per-module clients) and `entrypoint/`; under `legacyRuntime`, an `sdk/` holding both instead |
| Your own project | `clients/` — one package per target, wired through your `package.json` |

A module keeps its targets in `clients/`, beside the library: every module — a
dependency, a recorded target, the module itself — becomes its own
`clients/<module>/` package with its own `dag` and entrypoint functions, reached
through its own specifier. `clients/dagger/` is the library:

```ts
import { dag, Container } from "@dagger.io/dagger" // core API (clients/dagger/)
import { api } from "@dagger.io/api"               // a bound module (clients/api/)

api().deploy(dag.container().from("alpine"))
```

`package.json` is the link: the SDK writes a `file:` dependency per package and
node and bun resolve them through `node_modules` once you install, so the
tsconfig carries no path alias at all. The two layouts that cannot work that way
get one — a Deno project through `deno.json`'s `imports`, and `legacyRuntime`
through tsconfig `paths` into `sdk/`, which holds the clients as well as the
library.

### Which packages a module imports

The published layers, by the name that owns what it uses:

```ts
import { dag, Container } from "@dagger.io/core"
import { object, func } from "@dagger.io/module"
```

`@dagger.io/core` carries the bindings and the engine API, `@dagger.io/module`
the decorators, `@dagger.io/<name>` each dependency, and `session`, `connect`
and `telemetry` the runtime beneath them. A module declares the ones it reaches
in its own `package.json`; the scope resolves them from npm.

`@dagger.io/dagger` is the compatibility facade over all of them, and that is
all it is. `globalClient` adds it, together with `compat.gen.ts`, which
re-attaches every client's root fields to the core `dag` so pre-1.0
`dag.<dep>()` keeps resolving. Two settings decide what a scope gets:
`noRemoteCoreLib` vendors ~5MB of bundled library into `clients/dagger/` instead
of resolving the layers, and `globalClient` puts the facade on top. Both are off
by default. A module that still imports `@dagger.io/dagger` in a scope without
the facade generates as usual, and each call fails before it runs, naming the
files that import it and both ways out: set `globalClient`, or import from the
packages above.

`globalClient` has no effect wherever the library is carried rather than
resolved, because then the facade *is* the library — it carries the bundle, and
there is nothing published to import instead. That is `noRemoteCoreLib`, and
it is also every legacy `[runtime]` module: `sdk/` is the one directory that
runtime mounts into `node_modules`, so the library has to sit inside it and
`noRemoteCoreLib` is the only shape it has.

`@dagger.io/core` is published from dagger/dagger, which renders its bindings by
calling this repo's codegen — so they take the engine's identifier styling
(`NetworkProtocol.TCP`, `ClientHTTPOpts`), the same names the vendored core
renders. The two were spelled differently while the published core predated that,
which is why the switch used to break source; checked name for name against
`@dagger.io/core@1.0.0-beta.31`, it no longer does.

`dag.<dep>()` is deprecated where it exists: a module reaches each dependency
through that dependency's own client, which is the thing deprecating it. A
module still written the old way regenerates without the shim that made it work,
so it either moves to the dependency's client or sets `globalClient`.

A standalone client scope renders the same client files as a module, packaged
as real npm packages under the scope:

```
<scope>/
  package.json     yours; gains the library and a file: dependency on each
                   package below
  clients/
    <module>/      one package per target, named @dagger.io/<module>
```

The scope's `package.json` is the link. The SDK writes `@dagger.io/core`,
`@dagger.io/session` and `@dagger.io/connect` from npm and one
`"@dagger.io/<module>": "file:./clients/<module>"` per target into its
`dependencies`, pins `typescript` unless you declare one in any section, and
sets `"type": "module"` when the field is absent. That is the whole edit: every
other key is yours, an explicit `"type"` — `"commonjs"` included — stays, and
you run the install. Each client declares the library and no other client, so
it installs on its own as well:

```sh
npm install
```

```ts
import { connection } from "@dagger.io/connect"
import { dag } from "@dagger.io/core"
import { api } from "@dagger.io/api"

await connection(async () => {
  console.log(await api(dag.currentWorkspace()).deploy(dag.container().from("alpine")))
})
```

Run it through `dagger run`, which opens the session `connection` attaches to:

```sh
dagger run -- npx -y tsx main.ts
```

The `--` is needed: `dagger run` parses flags after the command, so `-y` would
be read as its own. `node --experimental-strip-types main.ts` is enough while
the layers come from npm, because they arrive built; `tsx` is what a scope
under `noRemoteCoreLib` needs, since the vendored library ships `.ts` sources
with `.js` import specifiers and plain `node main.ts` rejects those with
`ERR_MODULE_NOT_FOUND`.

No path aliases — plain package resolution, against the published layers by
default, or against the vendored offline tree under `noRemoteCoreLib`.

Under `noRemoteCoreLib` or `globalClient` the scope gets the library as
`clients/dagger/` instead, the vendored bundle or the facade, linked as
`"@dagger.io/dagger": "file:./clients/dagger"` in place of the three layers,
and the code imports `connection` and `dag` from `@dagger.io/dagger`. A scope
whose code still imports `@dagger.io/dagger` without either setting gets it
too, so it keeps working, and importing it prints a warning naming those files
and both ways out: set `globalClient`, or import from the three layers.

The installed `@dagger.io/core` decides the API a client gets, so the scope pins
it the way a module does (see "The engine release a module targets"): the first
generate takes the engine's release, and a later one keeps the pin until you
move it. The pin is the scope's own `@dagger.io/core` dependency, or under
`globalClient` the facade's, in `clients/dagger/package.json`, and every client
package declares the same one, so the scope installs a single core. To take a
newer core, edit that entry, or delete it to pin the running engine's release,
and run `dagger generate`: the client packages follow.

A Deno project — one with a `deno.json` — is wired through its import map
instead: the three layers, as `npm:` specifiers, and each `@dagger.io/<module>`
land in `deno.json`'s `imports`, with the unstable flags the library needs under Deno, and no
`package.json` is written — plain `deno check` and `deno run` resolve them, with
no install and no `--unstable-*` flags.

`clients` is the complete desired set, so `dagger module client rm` is just
regeneration without that target: its `<module>/` package goes, and the last
target leaving takes `dagger/`, where there is one, and the scope's `file:`
dependencies with it. The npm layers stay in `package.json`, like any registry
dependency; Deno's `imports` lose them with the rest. Only what the SDK generates is removed — every `*.gen.ts`
under `clients/`, a package's `package.json`, the library's bundle files — and a
directory only once that leaves nothing in it. A file of your own under
`clients/`, beside the packages or inside one, stays, and so does the directory
holding it.

## Regenerate

```sh
dagger generate
```

The engine reads the scope list, orders it so a module is generated before
anything holding a client for it, threads each result into the next, and calls
this SDK once per scope.

## Development

Run the checks:

```sh
dagger check
```

`e-2-e:*` drives this SDK's functions the way the engine does, one file per
surface (discovery, init, generate, client), sharing the
assertions in `util.dang` and the fixture tree under
`.dagger/modules/e2e/fixtures`. `runtimes:*` generates a module per JavaScript
runtime and loads it. List them with `dagger check -l`, or run one group with
`dagger check "e-2-e:discovery:*"`.

`engine-e-2-e:*` covers the half no dang check can reach: it builds an engine
from dagger/dagger#13992, runs it as a playground with this checkout mounted,
and drives the real CLI through `sdk list`, `module init` with and without
settings, `call`, and the whole check suite. Provider validation is silent when
it fails — the engine simply never records `[sdks.typescript]` — so this is what
tells you the interface still matches. Bumping the branch means changing both
the `engine-dev` dependency in `.dagger/modules/engine-e2e/dang.toml`
and `engineCommit` in `.dagger/modules/engine-e2e/main.dang`.

See [`typescript-sdk.dang`](./typescript-sdk.dang) for the full type surface and
[`design/module-max.md`](./design/module-max.md) for why it is shaped this way.
