package typescriptgenerator

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"

	"github.com/iancoleman/strcase"
	"github.com/psanford/memfs"

	"codegen/generator"
	"codegen/generator/typescript/templates"
	"codegen/introspection"
)

const (
	// ClientGenFile is the core file name: it holds core Dagger types only and
	// belongs to the @dagger.io/dagger library (the sdk/ directory), not to any
	// one module. The library's index.ts re-exports it.
	ClientGenFile = "client.gen.ts"
	// LoaderGenFile is the entrypoint object loader. "loader" is a reserved
	// module name: a module kebab-cased to it would claim the same file.
	LoaderGenFile = "loader.gen.ts"
	// CompatGenFile puts each module client's root fields back on the core
	// Client, deprecated, so pre-1.0 `dag.<module>()` source keeps working.
	// "compat" is reserved like "loader", and for the same reason.
	CompatGenFile = "compat.gen.ts"
	// ModuleClientsDir is where a module scope puts the per-module client files,
	// the loader and the compat shim — beside the library, not inside it. The
	// library (sdk/) stays core-only so it can become an npm package; the
	// clients that depend on it live here and reach it through the
	// @dagger.io/dagger specifier.
	ModuleClientsDir = "clients"
)

// sdkPackages are the TypeScript SDK's own npm packages, @dagger.io/<name>. A
// packaged client is published as @dagger.io/<module> in the same scope, so a
// module with one of these names would replace an SDK package in the scope's
// package.json.
var sdkPackages = map[string]bool{
	"dagger":    true,
	"core":      true,
	"session":   true,
	"connect":   true,
	"module":    true,
	"telemetry": true,
}

type TypeScriptGenerator struct {
	Config generator.Config
}

// GenerateModule generates a scope's client bindings — a module's own or a
// standalone client's: one core client.gen.ts plus one <module>.gen.ts per
// module. Layout follows Config.ModuleConfig (EmitLoader / FlatClients).
func (g *TypeScriptGenerator) GenerateModule(ctx context.Context, schema *introspection.Schema, schemaVersion string) (*generator.GeneratedState, error) {
	return generate(ctx, g.Config, ClientGenFile, schema, schemaVersion)
}

func (g *TypeScriptGenerator) GenerateLibrary(ctx context.Context, schema *introspection.Schema, schemaVersion string) (*generator.GeneratedState, error) {
	return generate(ctx, g.Config, ClientGenFile, schema, schemaVersion)
}

func generate(ctx context.Context, config generator.Config, target string, schema *introspection.Schema, schemaVersion string) (*generator.GeneratedState, error) {
	generator.SetSchema(schema)

	sort.SliceStable(schema.Types, func(i, j int) bool {
		return schema.Types[i].Name < schema.Types[j].Name
	})
	for _, v := range schema.Types {
		sort.SliceStable(v.Fields, func(i, j int) bool {
			in := v.Fields[i].Name
			jn := v.Fields[j].Name
			switch {
			case in == "id" && jn == "id":
				return false
			case in == "id":
				return true
			case jn == "id":
				return false
			default:
				return in < jn
			}
		})
	}

	// Split module-contributed types into their own <module>.gen.ts files.
	// The core file is rendered from a schema with the module-owned types
	// removed — for the extendable types (Query) the contributed fields are
	// dropped — and each per-module file is a self-contained client: its own
	// root Client built from those fields, its own dag, its own entrypoint
	// functions. Nothing merges back into the core Client.
	//
	// Every module in the schema is split, including the one being generated
	// for: its own API lands in <module>.gen.ts. In module codegen the core
	// file is the library and the module files live beside it under clients/;
	// in a standalone client they sit together in one package directory.
	splitModules := schema.DependencyNames()

	// A module scope keeps its client files in a clients/ subdirectory apart
	// from the core file (its sdk/ and src/ share the root), so the two never
	// collide by name — only the loader, their sibling, is reserved. Everything
	// else — a flat standalone client, the library's own bindings — puts the
	// client files in the output root beside the core file, so the core file's
	// name is reserved too. A flat client scope also packages each client into
	// its own directory beside the library's ("dagger"), so that name is
	// reserved there as well.
	nest := config.ModuleConfig != nil && !config.ModuleConfig.FlatClients
	emitLoader := config.ModuleConfig != nil && config.ModuleConfig.EmitLoader
	packaged := config.ModuleConfig != nil && config.ModuleConfig.PackagedClients
	reserved := map[string]bool{}
	if emitLoader {
		reserved[strings.TrimSuffix(LoaderGenFile, ".gen.ts")] = true
		reserved[strings.TrimSuffix(CompatGenFile, ".gen.ts")] = true
	}
	if !nest {
		reserved[strings.TrimSuffix(filepath.Base(target), ".gen.ts")] = true
	}
	if packaged || (config.ModuleConfig != nil && config.ModuleConfig.FlatClients) {
		// The library's own package directory sits beside the client packages.
		reserved["dagger"] = true
	}
	for _, depName := range splitModules {
		name := strcase.ToKebab(depName)
		if packaged && sdkPackages[name] {
			return nil, fmt.Errorf("module %q: its TypeScript client would be the npm package \"@dagger.io/%s\", which is a TypeScript SDK package; rename the module to generate a client for it", depName, name)
		}
		if reserved[name] {
			return nil, fmt.Errorf("module name %q collides with the generated %s.gen.ts file", depName, name)
		}
	}

	moduleDir := filepath.Dir(target)
	if nest {
		moduleDir = filepath.Join(moduleDir, ModuleClientsDir)
	}

	coreSchema := schema
	if len(splitModules) > 0 {
		coreSchema = schema.Exclude(splitModules...)
	}

	// The template funcs always get the full schema so the module-splitting
	// helpers can enumerate modules regardless of which (possibly filtered)
	// schema a given file is rendered from. The identifiers are styled for the
	// files rendered here: the core's too, unless it ships as it is.
	// A shipped core's enums still name the converters the module clients
	// import from it, so their names are styled up front too.
	styled := schema
	var coreEnums []string
	if config.ModuleConfig != nil && config.ModuleConfig.CoreFile != "" {
		styled = schema.Include(splitModules...)
		for _, t := range coreSchema.Types {
			if t.Kind == introspection.TypeKindEnum {
				coreEnums = append(coreEnums, t.Name)
			}
		}
	}
	ids, err := templates.LoadIdentifiers(ctx, config.Engine, schemaVersion, styled, coreEnums...)
	if err != nil {
		return nil, err
	}
	tmpl := templates.New(schemaVersion, schema, "", config, ids)

	mfs := memfs.New()

	// The core file: the library's own, shipped as it is, or one rendered from
	// the filtered core schema.
	if config.ModuleConfig != nil && config.ModuleConfig.CoreFile != "" {
		core, err := os.ReadFile(config.ModuleConfig.CoreFile)
		if err != nil {
			return nil, fmt.Errorf("read core file: %w", err)
		}
		if err := mfs.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return nil, fmt.Errorf("failed to create target directory %s: %w", filepath.Dir(target), err)
		}
		if err := mfs.WriteFile(target, core, 0600); err != nil {
			return nil, fmt.Errorf("failed to write core file at %s: %w", target, err)
		}
	} else if err := renderTemplate(mfs, tmpl, "api", target, depFileData{
		Schema:        coreSchema,
		SchemaVersion: schemaVersion,
		Types:         coreSchema.Types,
	}); err != nil {
		return nil, err
	}

	// The source each module client serves on use, keyed kebab-cased to match
	// the split names. A module with no entry (a manifest dependency the engine
	// serves) renders no serve hook.
	bound := map[string]generator.BoundModule{}
	if config.ModuleConfig != nil {
		for _, m := range config.ModuleConfig.BoundModules {
			bound[strcase.ToKebab(m.Name)] = m
		}
	}

	// Render one <module>.gen.ts client file per split module — nested in its
	// own package directory when PackagedClients.
	for _, depName := range splitModules {
		depSchema := schema.Include(depName)
		depTarget := filepath.Join(moduleDir, strcase.ToKebab(depName)+".gen.ts")
		if packaged {
			depTarget = filepath.Join(moduleDir, strcase.ToKebab(depName), strcase.ToKebab(depName)+".gen.ts")
		}
		data := depFileData{
			Schema:        depSchema,
			SchemaVersion: schemaVersion,
			Types:         depSchema.Types,
			DepName:       depName,
		}
		if m, ok := bound[strcase.ToKebab(depName)]; ok {
			bm := m
			data.Bound = &bm
		}
		if err := renderTemplate(mfs, tmpl, "module_client", depTarget, data); err != nil {
			return nil, fmt.Errorf("render module %q: %w", depName, err)
		}
	}

	// A module scope also carries the entrypoint loader: the entrypoint loads
	// core objects by ID, and only codegen knows which generated file declares
	// which class. A standalone client has no entrypoint, so no loader.
	if emitLoader {
		loaderTarget := filepath.Join(moduleDir, LoaderGenFile)
		if err := renderTemplate(mfs, tmpl, "loader", loaderTarget, depFileData{
			Schema:        schema,
			SchemaVersion: schemaVersion,
			Types:         schema.Types,
		}); err != nil {
			return nil, fmt.Errorf("render loader: %w", err)
		}

		// The compat shim rides with the loader, which is what imports it: it
		// re-attaches every module client's root fields to the core Client for
		// pre-1.0 `dag.<module>()` source. A scope with no module client has
		// nothing to re-attach, and a standalone client has no loader to
		// evaluate the shim, so neither gets one.
		//
		// Nor does a scope without the aggregated client: there is no shared
		// `dag` to re-attach them to once every client is imported by its own
		// name.
		if len(splitModules) > 0 && !config.SplitClients {
			compatTarget := filepath.Join(moduleDir, CompatGenFile)
			if err := renderTemplate(mfs, tmpl, "compat", compatTarget, depFileData{
				Schema:        schema,
				SchemaVersion: schemaVersion,
				Types:         schema.Types,
			}); err != nil {
				return nil, fmt.Errorf("render compat shim: %w", err)
			}
		}
	}

	return &generator.GeneratedState{
		Overlay: mfs,
	}, nil
}

// depFileData is the template "dot" for the core "api" template, the
// per-module "module_client" template and the "loader" template. DepName is
// only set for module files; it names the module the file is rendered for so
// the import planner can tell its own types from siblings'.
type depFileData struct {
	Schema        *introspection.Schema
	SchemaVersion string
	Types         []*introspection.Type
	DepName       string
	// Bound is the module's serve source, set only for a module client whose
	// module the generated client should serve on use. Nil for the core file,
	// the loader, and modules the engine serves.
	Bound *generator.BoundModule
}

// renderTemplate executes the named template against data and writes the
// result to target inside mfs.
func renderTemplate(mfs *memfs.FS, tmpl *template.Template, name, target string, data depFileData) error {
	var b bytes.Buffer
	if err := tmpl.ExecuteTemplate(&b, name, data); err != nil {
		return fmt.Errorf("render %q: %w", name, err)
	}
	if err := mfs.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return fmt.Errorf("failed to create target directory %s: %w", filepath.Dir(target), err)
	}
	if err := mfs.WriteFile(target, b.Bytes(), 0600); err != nil {
		return fmt.Errorf("failed to write client file at %s: %w", target, err)
	}
	return nil
}
