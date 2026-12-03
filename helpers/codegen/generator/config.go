package generator

import (
	"context"
	"strings"
)

// Config drives one codegen run. ModuleConfig covers both a module's own
// bindings and a standalone client scope — they render the same client files
// against the same vendored library, differing only in layout (EmitLoader /
// FlatClients). None of the *Config fields set means library mode.
type Config struct {
	// OutputDir is the path to put the generated code.
	OutputDir string

	// ModuleConfig is the config to generate a scope's client bindings: a
	// module's own or a standalone client's.
	ModuleConfig *ModuleGeneratorConfig

	// EntrypointConfig is the specific config to generate the static dispatch
	// entrypoint file.
	EntrypointConfig *EntrypointGeneratorConfig

	// DangEntrypointConfig is the specific config to generate the Dang module
	// entrypoint the engine loads under a manifest `[entrypoint]` table.
	DangEntrypointConfig *DangEntrypointGeneratorConfig

	// SplitClients drops the aggregated @dagger.io/dagger facade: a scope
	// imports each package by its own name, and the compat shim that re-attaches
	// client root fields to the core dag is not generated either. Not for want of
	// a dag to attach to — a split scope's Client comes from @dagger.io/core, the
	// same class the facade re-exports, so the shim would work against that — but
	// because the shim is generated @deprecated and importing each client by its
	// own name is the thing deprecating it. `dag.<dep>()` is facade-only.
	//
	// Phrased as the opt-out so the zero value is the shape every caller had
	// before it existed. The SDK setting that drives it, globalClient, reads the
	// other way round.
	SplitClients bool

	// RemoteCoreLib reports that the scope resolves the library from a registry
	// rather than from a vendored bundle. A generated client is then an
	// independent package, naming @dagger.io/core and @dagger.io/session
	// instead of reaching the scope's local facade by path.
	RemoteCoreLib bool

	// Engine is the session the bindings generators style the identifiers
	// they generate through (Naming.formatIdentifiers): enum members' keys, enum
	// converters, options types and the import aliases of the module clients.
	Engine Engine
}

// ModuleGeneratorConfig drives a scope's client generation — the same for a
// module's own bindings and a standalone client. The output is one core
// client.gen.ts (the vendored library's bindings) plus one <module>.gen.ts
// client per module, each serving its own module on use.
type ModuleGeneratorConfig struct {
	// Name of the module to generate code for, when this is a module's own
	// bindings. Empty for a standalone client scope, which has no module of its
	// own — only external targets.
	ModuleName string

	// BoundModules gives, per module name, the source a generated client serves
	// on use: its git ref+pin or its workspace-relative path. A module client
	// with an entry serves that module before its first query. Modules with no
	// entry (e.g. a manifest dependency the engine already serves) get no serve
	// hook.
	BoundModules []BoundModule

	// EmitLoader writes the entrypoint object loader beside the clients. Only a
	// module scope has an entrypoint that needs it; a standalone client omits it.
	EmitLoader bool

	// FlatClients writes the per-module client files in the output root rather
	// than a clients/ subdirectory. A standalone client scope is nothing but its
	// clients, so they sit flat; a module keeps them under clients/, apart from
	// its src/, entrypoint and sdk/.
	FlatClients bool

	// ClientsDir is the directory the per-module client files are written into,
	// relative to the workspace root: "<module>/clients" under an entrypoint,
	// "<module>/sdk" for the embedded layout. The engine stamps source-map
	// filenames relative to the workspace root, so this is what a breadcrumb in
	// a generated client is rebased against. Empty says the clients sit at the
	// workspace root and the filenames need no rebasing.
	ClientsDir string

	// PackagedClients nests each client file in its own directory —
	// <dir>/<module>/<module>.gen.ts — so the SDK can complete each into a
	// self-contained npm package beside the library's own (dagger/). The loader
	// imports each client by relative path rather than by package name, since a
	// client package that is not installed (the default self client) must still
	// resolve at dispatch time.
	PackagedClients bool

	// CoreFile is a core client file to ship as it is instead of rendering one
	// from the schema: the library's own bindings, generated for the engine
	// release the library targets, so the core a scope carries follows the
	// library and not the engine generation ran on. The schema still provides
	// the module types around it. Empty renders the core from the schema.
	CoreFile string
}

// Module-source kinds a generated client can bind to. A local module
// (LOCAL_SOURCE, or DIR_SOURCE — how a workspace-local module resolves in
// practice) is addressed by its workspace-relative path; a GIT_SOURCE module by
// its canonical ref + pin.
const (
	ModuleKindGit   = "GIT_SOURCE"
	ModuleKindLocal = "LOCAL_SOURCE"
	ModuleKindDir   = "DIR_SOURCE"
)

// BoundModule identifies one module a generated client serves. Kind decides how
// the module is addressed: a local module (LOCAL_SOURCE/DIR_SOURCE) by its
// workspace-root-relative Path, a git module (GIT_SOURCE) by its canonical Ref +
// Pin. Both collapse into the single address Query.serveModule takes, which
// classifies it engine-side.
type BoundModule struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Path string `json:"path"`
	Ref  string `json:"ref"`
	Pin  string `json:"pin"`
}

// ServeAddress is the address Query.serveModule resolves this module from: a git
// module's canonical ref, or a local module's path.
//
// The local form is made workspace-root absolute: the engine resolves a relative
// address against the workspace cwd, which is wherever the session happens to
// sit inside the workspace and so not something a baked address may depend on.
func (m BoundModule) ServeAddress() string {
	if m.Kind == ModuleKindGit {
		return m.Ref
	}
	return "/" + strings.TrimPrefix(strings.TrimPrefix(m.Path, "./"), "/")
}

// ServeRefPin is the version Query.serveModule pins this module's address at.
// Empty for a local module: a workspace path carries no version, and the engine
// ignores a pin on that branch.
func (m BoundModule) ServeRefPin() string {
	if m.Kind == ModuleKindGit {
		return m.Pin
	}
	return ""
}

// Specific configuration for entrypoint generation.
type EntrypointGeneratorConfig struct {
	// TypedefJSONPath is the path to the JSON-serialized DaggerModule typedef
	// produced by the SDK introspector (e.g. ts-introspector with
	// EMIT_TYPEDEF_JSON_FILE).
	TypedefJSONPath string

	// OutputFile is the filename (relative to OutputDir) where the generated
	// entrypoint source is written. Defaults to "__dagger.entrypoint.ts" for
	// the TypeScript SDK.
	OutputFile string

	// ModuleRoot is the absolute path of the user's module root, used to
	// resolve relative source-import paths for each registered @object class.
	ModuleRoot string

	// SplitRuntimeImports makes the entrypoint name each published package it
	// needs rather than one aggregated specifier, and stops it requiring a
	// facade that is not generated. Set when the scope has no facade.
	SplitRuntimeImports bool

	// SDKImportPath is the bare specifier the entrypoint uses to import
	// runtime helpers (defaults to "@dagger.io/dagger" for TypeScript).
	SDKImportPath string

	// SourceDir is the user's source directory name relative to ModuleRoot
	// (defaults to "src" for TypeScript).
	SourceDir string

	// DispatchMode renders the manifest-v2 dispatcher instead of the legacy
	// entrypoint: one JSON request on stdin, the JSON result in a file, a
	// failed call's error in the engine's function error file, and no
	// register(). See EntrypointOptions.DispatchMode.
	DispatchMode bool

	// LoaderImportPath is where the entrypoint imports the object loader from,
	// relative to the module root. Empty defaults to clients/loader.gen.js; the
	// embedded [runtime] layout passes sdk/loader.gen.js, since its loader ships
	// inside the library directory.
	LoaderImportPath string

	// Naming is where the names of the module's own declarations come from,
	// which calls through its interfaces select.
	Naming ModuleNaming
}

// Engine runs GraphQL queries against the engine: the session codegen runs
// in as a nested client.
type Engine interface {
	// Query runs query with variables and decodes the response's data into
	// data. GraphQL errors are returned as an error.
	Query(ctx context.Context, query string, variables map[string]any, data any) error
}

// ModuleNaming is the naming context of the source the engine serves. The
// caller reads these strings from that source's ModuleSource.naming; the
// generators recreate it with Naming.module through Engine. Version is the
// module's naming version, not the running engine or generated core version.
// Name and OriginalName differ when a module is loaded under an alias.
type ModuleNaming struct {
	Engine       Engine
	Version      string
	Name         string
	OriginalName string
}

// Specific configuration for generating the Dang module entrypoint — the program
// the engine loads under a manifest `[entrypoint]` table.
type DangEntrypointGeneratorConfig struct {
	// TypedefJSONPath is the path to the JSON-serialized DaggerModule typedef
	// produced by the SDK introspector, the same input the dispatcher is
	// rendered from.
	TypedefJSONPath string

	// OutputFile is the path (relative to OutputDir) of the generated program.
	// Defaults to "entrypoint/main.dang".
	OutputFile string

	// ModuleName is the module's name as the workspace records it, used in the
	// error a missing generated file raises. The typedef JSON carries the
	// pascalized *object* name, which is not the same thing.
	ModuleName string

	// Runtime selects the container recipe call() bakes: "node", "bun" or
	// "deno". Defaults to node.
	Runtime string

	// ModulePath is the module directory relative to the workspace root. The
	// container workdir comes from currentModule.sourceSubpath instead, so this
	// is only what Include is rebased against.
	ModulePath string

	// PackageManager installs the module's dependencies: "npm", "yarn" or
	// "pnpm" under node, "bun" or "deno" under their own runtimes. Detected by
	// the SDK; defaults to the runtime's own.
	PackageManager string

	// PackageManagerVersion pins that manager. Empty uses whatever the base
	// image ships.
	PackageManagerVersion string

	// BaseImage overrides the image the recipe builds on, as the module's
	// `dagger.baseImage` records it. Empty keeps the pin for Runtime.
	BaseImage string

	// ClientVersion is the engine release the module's bindings are generated
	// for, as a `v`-prefixed semver. The recipe declares it on the exec that
	// starts the module process. Required.
	ClientVersion string

	// RemoteCoreLib reports that the module resolves @dagger.io/dagger from a
	// registry rather than from a vendored bundle, so clients/dagger holds the
	// facade's source and neither client.gen.ts nor core.js exists to require.
	RemoteCoreLib bool

	// SplitRuntimeImports reports that the scope has no clients/dagger at all,
	// so even its index.ts is not there to require.
	SplitRuntimeImports bool

	// DispatchFile is the dispatcher call() execs, relative to the module
	// directory. Defaults to "entrypoint/__dagger.dispatch.ts".
	DispatchFile string

	// TSConfigPath is the tsconfig the bundle is built with, relative to the
	// module directory.
	// Node only; defaults to "tsconfig.json".
	TSConfigPath string

	// Include lists paths outside the module directory the module builds and
	// runs with, workspace-relative, as the SDK derived them from what the
	// module's code imports. A "!"-prefixed entry excludes. They are rebased to
	// module-relative for the reads the generated `sources` member makes.
	Include []string

	// Naming is where the names of the module's own declarations come from:
	// which object the engine takes for the main one decides which carries
	// the constructor.
	Naming ModuleNaming
}
