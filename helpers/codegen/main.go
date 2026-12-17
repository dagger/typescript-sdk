// Command codegen generates TypeScript bindings from a pre-computed
// introspection schema:
//
//	codegen module — a module's own embedded bindings (client.gen.ts plus one
//	                 <dep>.gen.ts per dependency), importing the bundled library
//	                 from ./core.js.
//	codegen client — a standalone client (dagger.gen.ts for the core types, plus
//	                 one <module>.gen.ts per module in the bound module's
//	                 closure), importing @dagger.io/dagger.
//	codegen library — the SDK library's own bindings, importing the runtime they
//	                 ship alongside.
//	codegen entrypoint — a module's static dispatch entrypoint, from the typedef
//	                 JSON the SDK introspector emits. With --dispatch, the
//	                 manifest-v2 dispatcher instead: stdin/stdout, no register().
//	codegen dang-entrypoint — the Dang program the engine loads under a manifest
//	                 `[entrypoint]` table, from the same typedef JSON.
//
// Generation works from files: the schema and the bound module's metadata are
// supplied as files. What it asks the engine is how to name things, over the
// session the command runs nested in. The bindings generators (`module`,
// `client`, `library`) style the identifiers they generate from schema names,
// enum keys, enum converters, options types and client import aliases, through
// Naming.formatIdentifiers, in one query. `codegen entrypoint` and `codegen
// dang-entrypoint` ask how the engine names the module's own declarations
// (Naming.module, from the served source's naming strings), in one query.
// `codegen introspect` dumps the session schema the library bindings are
// generated from, and only runs in this repo's own generate step.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"codegen/generator"
	typescriptgenerator "codegen/generator/typescript"
	"codegen/introspection"
	"codegen/session"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "codegen:", err)
		os.Exit(1)
	}
}

// clientMeta is the scope's client metadata, written by the SDK to
// --client-meta-path. One generated package serves every module in a scope, so
// this carries a list: each entry names a module, points at its client-facing
// schema, and records the provenance the serve bootstrap needs.
type clientMeta struct {
	EngineVersion string             `json:"engineVersion"`
	Modules       []clientMetaModule `json:"modules"`
}

// clientMetaModule is one bound module plus the path its schema was staged at.
// Self marks the module the bindings are being generated for, which is folded in
// differently (see foldClientsIntoModuleSchema).
type clientMetaModule struct {
	generator.BoundModule
	SchemaPath string `json:"schemaPath"`
	Self       bool   `json:"self,omitempty"`
}

// validateBoundModuleKind fails closed on a source kind the generated client
// has no serve path for, rather than emit a client that silently mis-serves:
// GIT_SOURCE serves from a canonical ref+pin; LOCAL_SOURCE and DIR_SOURCE (how a
// workspace-local module resolves in practice) serve by resolving the
// workspace-relative path against the workspace.
func validateBoundModuleKind(m generator.BoundModule) error {
	switch m.Kind {
	case generator.ModuleKindGit, generator.ModuleKindLocal, generator.ModuleKindDir:
		return nil
	default:
		return fmt.Errorf("bound module %q has unsupported source kind %q", m.Name, m.Kind)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: codegen <module|client> [flags]")
	}

	switch args[0] {
	case "module":
		return runModule(args[1:])
	case "client":
		return runClient(args[1:])
	case "library":
		return runLibrary(args[1:])
	case "entrypoint":
		return runEntrypoint(args[1:])
	case "dang-entrypoint":
		return runDangEntrypoint(args[1:])
	case "introspect":
		return runIntrospect(args[1:])
	default:
		return fmt.Errorf("unknown command %q (want module, client, library, entrypoint, dang-entrypoint or introspect)", args[0])
	}
}

// runEntrypoint renders a module's static dispatch entrypoint. Unlike the
// binding generators it never sees the schema: it works from the typedef JSON
// the SDK introspector emits by scanning the user's own source, which is what
// carries the per-declaration source locations the dispatcher imports classes
// from.
func runEntrypoint(args []string) error {
	fs := flag.NewFlagSet("entrypoint", flag.ExitOnError)
	var (
		typedefPath        = fs.String("typedef-json-path", "", "path to the typedef JSON emitted by the SDK introspector")
		outputDir          = fs.String("output", ".", "output directory for the generated entrypoint")
		outputFile         = fs.String("output-file", typescriptgenerator.DefaultEntrypointFile, "filename to write within the output directory")
		moduleRoot         = fs.String("module-root", "", "absolute path of the module root, used to resolve source-import paths")
		sdkImport          = fs.String("sdk-import", "@dagger.io/dagger", "bare specifier the entrypoint imports runtime helpers from")
		sourceDir          = fs.String("source-dir", "src", "the module's source directory, relative to its root")
		dispatch           = fs.Bool("dispatch", false, "render the manifest-v2 dispatcher (stdin/stdout, no register) instead of the legacy entrypoint")
		loaderImport       = fs.String("loader-import", "", "where the entrypoint imports the object loader from, relative to the module root (default clients/loader.gen.js)")
		splitImports       = fs.Bool("split-runtime-imports", false, "name each published package the entrypoint needs instead of one aggregated specifier, for a scope with no facade")
		namingVersion      = fs.String("naming-version", "", namingVersionUsage)
		moduleName         = fs.String("module-name", "", moduleNameUsage)
		moduleOriginalName = fs.String("module-original-name", "", moduleOriginalNameUsage)
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *typedefPath == "" {
		return fmt.Errorf("--typedef-json-path is required")
	}
	naming, err := moduleNaming(*namingVersion, *moduleName, *moduleOriginalName)
	if err != nil {
		return err
	}

	// The default output filename follows the mode, so --dispatch alone writes
	// beside the legacy entrypoint rather than over it.
	outName := *outputFile
	if *dispatch && outName == typescriptgenerator.DefaultEntrypointFile {
		outName = typescriptgenerator.DefaultDispatchFile
	}

	cfg := generator.Config{
		OutputDir: *outputDir,
		EntrypointConfig: &generator.EntrypointGeneratorConfig{
			TypedefJSONPath:     *typedefPath,
			OutputFile:          outName,
			ModuleRoot:          *moduleRoot,
			SDKImportPath:       *sdkImport,
			SourceDir:           *sourceDir,
			DispatchMode:        *dispatch,
			LoaderImportPath:    *loaderImport,
			SplitRuntimeImports: *splitImports,
			Naming:              naming,
		},
	}
	gen := &typescriptgenerator.TypeScriptGenerator{Config: cfg}

	ctx := context.Background()
	state, err := gen.GenerateEntrypoint(ctx)
	if err != nil {
		return fmt.Errorf("generate entrypoint: %w", err)
	}

	if err := generator.Overlay(ctx, state.Overlay, cfg.OutputDir); err != nil {
		return fmt.Errorf("write generated entrypoint: %w", err)
	}

	return nil
}

// runDangEntrypoint renders the Dang program the engine loads under a manifest
// `[entrypoint]` table. It reads the same typedef JSON as the dispatcher, so the
// types it declares and the calls the dispatcher routes come from one scan.
func runDangEntrypoint(args []string) error {
	fs := flag.NewFlagSet("dang-entrypoint", flag.ExitOnError)
	var (
		typedefPath        = fs.String("typedef-json-path", "", "path to the typedef JSON emitted by the SDK introspector")
		outputDir          = fs.String("output", ".", "output directory for the generated entrypoint")
		outputFile         = fs.String("output-file", typescriptgenerator.DefaultDangEntrypointFile, "path to write within the output directory")
		moduleName         = fs.String("module-name", "", moduleNameUsage)
		runtime            = fs.String("runtime", "node", "JS runtime the call() recipe targets: node, bun or deno")
		modulePath         = fs.String("module-path", ".", "module directory relative to the workspace root, used as the container workdir")
		packageMgr         = fs.String("package-manager", "", "package manager the call() recipe installs with, as name[@version] (npm, yarn, pnpm, bun, deno)")
		baseImage          = fs.String("base-image", "", "image the call() recipe builds on; empty keeps the pin for --runtime")
		clientVer          = fs.String("client-version", "", "engine release the module's bindings are generated for, as vX.Y.Z[-pre]; declared to the engine when a call starts the module")
		dispatchFile       = fs.String("dispatch-file", typescriptgenerator.DefaultDispatchFile, "dispatcher call() execs, relative to the module directory")
		tsconfigPath       = fs.String("tsconfig", "tsconfig.json", "tsconfig the bundle is built with, relative to the module directory (node only)")
		remoteCoreLib      = fs.Bool("remote-core-lib", false, "the module resolves @dagger.io/dagger from a registry, so clients/dagger carries no bundle")
		splitRuntime       = fs.Bool("split-runtime-imports", false, "the scope has no clients/dagger: name each published package instead, and do not require the facade")
		namingVersion      = fs.String("naming-version", "", namingVersionUsage)
		moduleOriginalName = fs.String("module-original-name", "", moduleOriginalNameUsage)
	)
	var includes []string
	fs.Func("include", `workspace-relative path outside the module directory the module builds with, "!"-prefixed to exclude (repeatable)`, func(v string) error {
		includes = append(includes, v)
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *typedefPath == "" {
		return fmt.Errorf("--typedef-json-path is required")
	}
	if *clientVer == "" {
		return fmt.Errorf("--client-version is required")
	}
	switch *runtime {
	case "node", "bun", "deno":
	default:
		return fmt.Errorf("unknown --runtime %q (want node, bun or deno)", *runtime)
	}

	pkgMgr, pkgMgrVersion, err := parsePackageManager(*packageMgr)
	if err != nil {
		return err
	}
	naming, err := moduleNaming(*namingVersion, *moduleName, *moduleOriginalName)
	if err != nil {
		return err
	}

	cfg := generator.Config{
		OutputDir: *outputDir,
		DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
			TypedefJSONPath:       *typedefPath,
			OutputFile:            *outputFile,
			ModuleName:            *moduleName,
			Runtime:               *runtime,
			ModulePath:            *modulePath,
			PackageManager:        pkgMgr,
			PackageManagerVersion: pkgMgrVersion,
			BaseImage:             *baseImage,
			ClientVersion:         *clientVer,
			DispatchFile:          *dispatchFile,
			TSConfigPath:          *tsconfigPath,
			RemoteCoreLib:         *remoteCoreLib,
			SplitRuntimeImports:   *splitRuntime,
			Include:               includes,
			Naming:                naming,
		},
	}
	gen := &typescriptgenerator.TypeScriptGenerator{Config: cfg}

	ctx := context.Background()
	state, err := gen.GenerateDangEntrypoint(ctx)
	if err != nil {
		return fmt.Errorf("generate dang entrypoint: %w", err)
	}

	if err := generator.Overlay(ctx, state.Overlay, cfg.OutputDir); err != nil {
		return fmt.Errorf("write generated dang entrypoint: %w", err)
	}

	return nil
}

const namingVersionUsage = "version of the naming of the module source the engine serves, not the running engine or generated core version"
const moduleNameUsage = "module name from the served source's naming"
const moduleOriginalNameUsage = "original module name from the served source's naming (before an alias)"

// moduleNaming recreates the served source's naming from plain string inputs
// over the nested session. No source ID is transported or loaded by codegen.
func moduleNaming(version, name, originalName string) (generator.ModuleNaming, error) {
	for _, arg := range []struct{ flag, value string }{
		{"naming-version", version},
		{"module-name", name},
		{"module-original-name", originalName},
	} {
		if arg.value == "" {
			return generator.ModuleNaming{}, fmt.Errorf("--%s is required", arg.flag)
		}
	}
	engine, err := session.FromEnv()
	if err != nil {
		return generator.ModuleNaming{}, err
	}
	return generator.ModuleNaming{Engine: engine, Version: version, Name: name, OriginalName: originalName}, nil
}

// bindingsEngine is the session the bindings generators style identifiers
// through (Naming.formatIdentifiers). Outside one, it fails the first query
// with why, so a run that styles nothing still renders.
func bindingsEngine() generator.Engine {
	engine, err := session.FromEnv()
	if err != nil {
		return noSession{err}
	}
	return engine
}

// noSession is the engine of a command run outside a Dagger session.
type noSession struct{ err error }

func (s noSession) Query(context.Context, string, map[string]any, any) error { return s.err }

// parsePackageManager splits the `name[@version]` spelling the Node ecosystem
// uses for `packageManager`, and the SDK passes through unchanged. An empty spec
// leaves the choice to the generator, which falls back to the runtime's own.
func parsePackageManager(spec string) (name, version string, _ error) {
	if spec == "" {
		return "", "", nil
	}
	name, version, _ = strings.Cut(spec, "@")
	switch name {
	case "npm", "yarn", "pnpm", "bun", "deno":
		return name, version, nil
	default:
		return "", "", fmt.Errorf("unknown --package-manager %q (want npm, yarn, pnpm, bun or deno)", name)
	}
}

// renderFunc is a generator method that turns a schema into files. The three
// schema-driven modes differ only in which one they pick, so they are passed as
// method expressions (see generateFromSchema).
type renderFunc func(*typescriptgenerator.TypeScriptGenerator, context.Context, *introspection.Schema, string) (*generator.GeneratedState, error)

// generateFromSchema is the half the schema-driven modes share: read the schema,
// build the generator, render, write the result. What differs is the config each
// mode contributes and the method it renders with, so those come in as
// arguments. `kind` names the output in errors ("module bindings", "client").
func generateFromSchema(kind, introspectionPath string, cfg generator.Config, render renderFunc) error {
	schema, schemaVersion, err := loadSchema(introspectionPath)
	if err != nil {
		return err
	}

	gen := &typescriptgenerator.TypeScriptGenerator{Config: cfg}

	ctx := context.Background()
	state, err := render(gen, ctx, schema, schemaVersion)
	if err != nil {
		return fmt.Errorf("generate %s: %w", kind, err)
	}

	if err := generator.Overlay(ctx, state.Overlay, cfg.OutputDir); err != nil {
		return fmt.Errorf("write generated %s: %w", kind, err)
	}

	return nil
}

// runLibrary regenerates the SDK library's own bindings. They ship inside the
// library, so they reach the runtime by relative source path rather than
// through the bundle or the package name — the third import arm. The schema is
// the plain session schema (see `codegen introspect`): core only, unscrubbed.
func runLibrary(args []string) error {
	fs := flag.NewFlagSet("library", flag.ExitOnError)
	var (
		introspectionPath = fs.String("introspection-json-path", "", "path to the introspection schema JSON")
		outputDir         = fs.String("output", ".", "output directory for the generated bindings")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}

	return generateFromSchema(
		"library bindings",
		*introspectionPath,
		generator.Config{OutputDir: *outputDir, Engine: bindingsEngine()},
		(*typescriptgenerator.TypeScriptGenerator).GenerateLibrary,
	)
}

func runModule(args []string) error {
	fs := flag.NewFlagSet("module", flag.ExitOnError)
	var (
		introspectionPath = fs.String("introspection-json-path", "", "path to the introspection schema JSON")
		moduleName        = fs.String("module-name", "", "name of the module to generate bindings for")
		clientMetaPath    = fs.String("client-meta-path", "", "path to the client meta JSON whose modules are folded into these bindings")
		outputDir         = fs.String("output", ".", "output directory for the generated bindings")
		packaged          = fs.Bool("packaged-clients", false, "nest each client in its own clients/<module>/<module>.gen.ts package directory; the loader imports them relatively")
		remoteLib         = fs.Bool("remote-core-lib", false, "the scope resolves the library from a registry, so each client names @dagger.io/core and @dagger.io/session instead of the local facade")
		splitClients      = fs.Bool("split-clients", false, "drop the aggregated @dagger.io/dagger facade and the compat shim: the scope imports each package by its own name")
		flat              = fs.Bool("flat-clients", false, "write the client files and the loader beside client.gen.ts in the output root, for the embedded [runtime] layout that ships them inside sdk/")
		repoURL           = fs.String("workspace-repo-url", "", "Git repository the workspace was loaded from; source-map URLs into it are dropped for the module-relative filename")
		clientsDir        = fs.String("clients-dir", "", "workspace-relative directory the generated client files land in; source-map filenames are rebased against it")
		coreFile          = fs.String("core-file", "", "core client file to ship as it is, in place of one rendered from the schema")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *moduleName == "" {
		return fmt.Errorf("--module-name is required")
	}

	schema, schemaVersion, err := loadSchema(*introspectionPath)
	if err != nil {
		return err
	}

	var bound []generator.BoundModule
	if *clientMetaPath != "" {
		meta, err := loadClientMeta(*clientMetaPath)
		if err != nil {
			return err
		}
		schema, err = foldClientsIntoModuleSchema(schema, meta.Modules)
		if err != nil {
			return err
		}
		generator.SetSchemaParents(schema)

		// Each target and the module itself carries the source its client serves
		// on use. Manifest dependencies are not here — the engine serves those —
		// so they get no serve hook.
		for _, mod := range meta.Modules {
			if err := validateBoundModuleKind(mod.BoundModule); err != nil {
				return err
			}
			bound = append(bound, mod.BoundModule)
		}
	}

	schema.StripSourceMapURLs(*repoURL)

	gen := &typescriptgenerator.TypeScriptGenerator{Config: generator.Config{
		OutputDir:     *outputDir,
		RemoteCoreLib: *remoteLib,
		SplitClients:  *splitClients,
		Engine:        bindingsEngine(),
		ModuleConfig: &generator.ModuleGeneratorConfig{
			ModuleName:      *moduleName,
			BoundModules:    bound,
			EmitLoader:      true,
			PackagedClients: *packaged,
			FlatClients:     *flat,
			ClientsDir:      *clientsDir,
			CoreFile:        *coreFile,
		},
	}}

	ctx := context.Background()
	state, err := gen.GenerateModule(ctx, schema, schemaVersion)
	if err != nil {
		return fmt.Errorf("generate module bindings: %w", err)
	}

	if err := generator.Overlay(ctx, state.Overlay, *outputDir); err != nil {
		return fmt.Errorf("write generated module bindings: %w", err)
	}

	return nil
}

// loadClientMeta reads the scope's client metadata. Both generators consume it:
// the client one to render the package, the module one to fold the same targets
// into the module's own bindings.
func loadClientMeta(path string) (clientMeta, error) {
	var meta clientMeta
	metaJSON, err := os.ReadFile(path)
	if err != nil {
		return meta, fmt.Errorf("read client meta json: %w", err)
	}
	if err := json.Unmarshal(metaJSON, &meta); err != nil {
		return meta, fmt.Errorf("unmarshal client meta json: %w", err)
	}
	return meta, nil
}

// foldClientsIntoModuleSchema adds each client target's own types to the
// module-facing schema, so a scope that generates a client for a module also
// gives the module source that binds it — `sdk/<target>.gen.ts` beside
// `client.gen.ts`, re-exported through @dagger.io/dagger.
//
// Only what the target contributes is folded in. A client's schema is core plus
// one module, and its core half is the *client-facing* one, which hides nothing;
// merging that wholesale would pull core types into a module's bindings that the
// module-facing schema deliberately withholds. Include keeps the target's own
// types and, on the extendable types, only the fields it contributed.
func foldClientsIntoModuleSchema(
	schema *introspection.Schema,
	modules []clientMetaModule,
) (*introspection.Schema, error) {
	if len(modules) == 0 {
		return schema, nil
	}

	schemas := []*introspection.Schema{schema}
	for _, module := range modules {
		clientSchema, _, err := loadSchema(module.SchemaPath)
		if err != nil {
			return nil, fmt.Errorf("client %q: %w", module.Name, err)
		}
		if module.Self {
			schemas = append(schemas, selfContribution(clientSchema, module.Name, schema))
			continue
		}
		// Ask the schema which modules it carries rather than trusting the
		// recorded name: the split is driven by source-map directives, and a
		// target's directive name is the only one the filter matches.
		owned := clientSchema.DependencyNames()
		if len(owned) == 0 {
			continue
		}
		schemas = append(schemas, clientSchema.Include(owned...))
	}

	return mergeSchemas(schemas), nil
}

func runClient(args []string) error {
	fs := flag.NewFlagSet("client", flag.ExitOnError)
	var (
		clientMetaPath = fs.String("client-meta-path", "", "path to the client meta JSON (engineVersion, bound modules)")
		outputDir      = fs.String("output", ".", "output directory for the generated client")
		packaged       = fs.Bool("packaged-clients", false, "nest each client in its own <module>/<module>.gen.ts package directory")
		repoURL        = fs.String("workspace-repo-url", "", "Git repository the workspace was loaded from; source-map URLs into it are dropped for the module-relative filename")
		clientsDir     = fs.String("clients-dir", "", "workspace-relative directory the generated client files land in; source-map filenames are rebased against it")
		coreFile       = fs.String("core-file", "", "core client file to ship as it is, in place of one rendered from the schema")
		splitClients   = fs.Bool("split-clients", false, "the scope has no @dagger.io/dagger facade: each client imports @dagger.io/core and @dagger.io/session by name")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *clientMetaPath == "" {
		return fmt.Errorf("--client-meta-path is required")
	}

	meta, err := loadClientMeta(*clientMetaPath)
	if err != nil {
		return err
	}
	if len(meta.Modules) == 0 {
		return fmt.Errorf("client meta json lists no modules")
	}

	// A standalone client scope is a module scope with no module of its own:
	// every target is external, rendered as the same per-module client with the
	// same library imports. The clients sit flat (the scope is nothing
	// but its clients) and there is no entrypoint, so no loader.
	var bound []generator.BoundModule
	schemas := make([]*introspection.Schema, 0, len(meta.Modules))
	schemaVersion := ""
	for _, module := range meta.Modules {
		if err := validateBoundModuleKind(module.BoundModule); err != nil {
			return err
		}
		schema, version, err := loadSchema(module.SchemaPath)
		if err != nil {
			return fmt.Errorf("module %q: %w", module.Name, err)
		}
		schemas = append(schemas, schema)
		schemaVersion = version
		bound = append(bound, module.BoundModule)
	}

	schema := mergeSchemas(schemas)
	generator.SetSchemaParents(schema)
	schema.StripSourceMapURLs(*repoURL)

	gen := &typescriptgenerator.TypeScriptGenerator{Config: generator.Config{
		OutputDir:    *outputDir,
		SplitClients: *splitClients,
		Engine:       bindingsEngine(),
		ModuleConfig: &generator.ModuleGeneratorConfig{
			BoundModules:    bound,
			FlatClients:     true,
			EmitLoader:      false,
			PackagedClients: *packaged,
			ClientsDir:      *clientsDir,
			CoreFile:        *coreFile,
		},
	}}

	ctx := context.Background()
	state, err := gen.GenerateModule(ctx, schema, schemaVersion)
	if err != nil {
		return fmt.Errorf("generate client: %w", err)
	}

	if err := generator.Overlay(ctx, state.Overlay, *outputDir); err != nil {
		return fmt.Errorf("write generated client: %w", err)
	}

	return nil
}

// mergeSchemas folds every target's client-facing schema into one.
//
// Each target's schema is core plus that one module, so the core API repeats
// across all of them while each contributes its own types and its own fields on
// the extendable types (Query/Binding/Env). Union by name is therefore enough:
// the first schema supplies core, and every later one adds only what is new.
// Rendering that union once is what lets a scope's package hold a single copy of
// the core API however many modules it serves.
func mergeSchemas(schemas []*introspection.Schema) *introspection.Schema {
	merged := schemas[0]
	for _, schema := range schemas[1:] {
		for _, typ := range schema.Types {
			existing := merged.Types.Get(typ.Name)
			if existing == nil {
				merged.Types = append(merged.Types, typ)
				continue
			}
			mergeTypeMembers(existing, typ)
		}
	}
	return merged
}

// mergeTypeMembers adds the members of `from` that `into` does not already
// declare. Only the extendable types actually differ between schemas, but this
// stays general so a core type gaining a module-contributed member does not
// silently lose it.
func mergeTypeMembers(into, from *introspection.Type) {
	fields := map[string]bool{}
	for _, field := range into.Fields {
		fields[field.Name] = true
	}
	for _, field := range from.Fields {
		if !fields[field.Name] {
			into.Fields = append(into.Fields, field)
		}
	}

	inputs := map[string]bool{}
	for _, input := range into.InputFields {
		inputs[input.Name] = true
	}
	for _, input := range from.InputFields {
		if !inputs[input.Name] {
			into.InputFields = append(into.InputFields, input)
		}
	}

	values := map[string]bool{}
	for _, value := range into.EnumValues {
		values[value.Name] = true
	}
	for _, value := range from.EnumValues {
		if !values[value.Name] {
			into.EnumValues = append(into.EnumValues, value)
		}
	}
}

// loadSchema reads the introspection JSON and prepares it for rendering: the
// templates walk from a field back to its parent type, a link the JSON does not
// carry.
func loadSchema(path string) (*introspection.Schema, string, error) {
	if path == "" {
		return nil, "", fmt.Errorf("--introspection-json-path is required")
	}

	introspectionJSON, err := os.ReadFile(path)
	if err != nil {
		return nil, "", fmt.Errorf("read introspection json: %w", err)
	}
	var resp introspection.Response
	if err := json.Unmarshal(introspectionJSON, &resp); err != nil {
		return nil, "", fmt.Errorf("unmarshal introspection json: %w", err)
	}
	if resp.Schema == nil {
		return nil, "", fmt.Errorf("introspection json has no __schema")
	}

	generator.SetSchemaParents(resp.Schema)

	return resp.Schema, resp.SchemaVersion, nil
}

// selfContribution extracts what a module contributes to its own client schema:
// the entry points on the extendable types, plus the types those reach.
//
// Include cannot do this alone. It selects a module's types by their type-level
// sourceMap directive, and a module's own types do not carry one in its own
// client schema — only the Query field that reaches them does. So the fields
// come from Include and the types come from walking out of them.
//
// `base` is the module-facing schema, and it is what separates the module's own
// types from the core ones the walk passes through: core is already in base, so
// anything the walk finds that base does not have belongs to the module. Those
// get the sourceMap directive stamped on, which is what lets everything
// downstream — the split, the imports, the per-module client — treat a module's
// own API exactly like a dependency's and render it into its own file.
func selfContribution(schema *introspection.Schema, moduleName string, base *introspection.Schema) *introspection.Schema {
	contributed := schema.Include(moduleName)

	byName := map[string]*introspection.Type{}
	for _, typ := range schema.Types {
		byName[typ.Name] = typ
	}

	seen := map[string]bool{}
	var walk func(ref *introspection.TypeRef)
	walk = func(ref *introspection.TypeRef) {
		for ; ref != nil; ref = ref.OfType {
			if ref.Name == "" || seen[ref.Name] {
				continue
			}
			seen[ref.Name] = true
			typ, ok := byName[ref.Name]
			if !ok || base.Types.Get(ref.Name) != nil {
				// Core, or already the module's own: either way not something
				// this module contributes.
				continue
			}
			contributed.Types = append(contributed.Types, stampSourceMap(typ, moduleName))
			for _, field := range typ.Fields {
				walk(field.TypeRef)
				for _, arg := range field.Args {
					walk(arg.TypeRef)
				}
			}
			for _, input := range typ.InputFields {
				walk(input.TypeRef)
			}
		}
	}

	for _, typ := range contributed.Types {
		for _, field := range typ.Fields {
			walk(field.TypeRef)
			for _, arg := range field.Args {
				walk(arg.TypeRef)
			}
		}
	}

	return contributed
}

// stampSourceMap returns a copy of typ marked as belonging to moduleName. The
// copy matters: the type is shared with the schema it was read from, and the
// directive changes how it is filtered.
func stampSourceMap(typ *introspection.Type, moduleName string) *introspection.Type {
	if typ.Directives.SourceMap() != nil {
		return typ
	}
	value := `"` + moduleName + `"`
	stamped := *typ
	stamped.Directives = append(introspection.Directives{{
		Name: "sourceMap",
		Args: []*introspection.DirectiveArg{{Name: "module", Value: &value}},
	}}, typ.Directives...)
	return &stamped
}
