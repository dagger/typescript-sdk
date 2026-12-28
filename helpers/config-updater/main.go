// config-updater idempotently merges Dagger-required keys into a TypeScript SDK
// module's config file (package.json, tsconfig.json, or deno.json), preserving
// any unrelated keys the user has set.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/pretty"
	"github.com/tidwall/sjson"
)

const (
	daggerLibPathAlias       = "@dagger.io/dagger"
	daggerTelemetryPathAlias = "@dagger.io/dagger/telemetry"
)

var denoUnstableFlags = []string{
	"bare-node-builtins",
	"sloppy-imports",
	"node-globals",
	"byonm",
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	// --entrypoint marks a module loaded through an [entrypoint] rather than a
	// [runtime], which is what picks the typescript pin package-json and
	// shared-deps write (see pinTypeScript).
	entrypoint := false
	args = slices.DeleteFunc(args, func(arg string) bool {
		if arg == "--entrypoint" {
			entrypoint = true
			return true
		}
		return false
	})

	if len(args) < 3 {
		return fmt.Errorf("usage: config-updater <subcommand> INPUT_PATH OUTPUT_PATH [args...] [--entrypoint]")
	}

	subcommand := args[0]
	inputPath := args[1]
	outputPath := args[2]
	extra := args[3:]

	input, err := readInput(inputPath)
	if err != nil {
		return err
	}

	var updated string
	switch subcommand {
	case "package-json":
		updated, err = updatePackageJSON(input, entrypoint)
	case "tsconfig":
		// tsconfig INPUT OUTPUT CORE_DIR CLIENTS_DIR [MODULE...] — point
		// @dagger.io/dagger at CORE_DIR (config-relative; empty = the module's
		// own ./sdk) and add one @dagger.io/<module> alias per generated client,
		// pointing at ./<CLIENTS_DIR>/<module>.gen.ts (or ./<module>.gen.ts when
		// CLIENTS_DIR is empty, for a flat client scope).
		//
		// The compiler options depend on the TypeScript version the module
		// declares, read from the package.json beside OUTPUT: every caller
		// writes that one first, so it already carries the pin this run settled.
		if len(extra) < 2 {
			return fmt.Errorf("usage: config-updater tsconfig INPUT_PATH OUTPUT_PATH CORE_DIR CLIENTS_DIR [MODULE...]")
		}
		packageJSON, readErr := readInput(filepath.Join(filepath.Dir(outputPath), "package.json"))
		if readErr != nil {
			return readErr
		}
		updated, err = updateTSConfig(input, extra[0], extra[1], extra[2:], declaredTypeScriptMajor(packageJSON))
	case "deno-config":
		// deno-config INPUT OUTPUT CORE_DIR CLIENTS_DIR [MODULE...] [-- NAME=TARGET...]
		//
		// Everything after a bare "--" is a plain import entry whose key is used
		// verbatim rather than scoped to @dagger.io/ — how a dependency of the
		// facade that is not one of the layers gets into the map.
		// Same
		// aliases, as import-map entries.
		if len(extra) < 2 {
			return fmt.Errorf("usage: config-updater deno-config INPUT_PATH OUTPUT_PATH CORE_DIR CLIENTS_DIR [MODULE...]")
		}
		modules, plain := extra[2:], []string(nil)
		for i, a := range modules {
			if a == "--" {
				modules, plain = modules[:i], modules[i+1:]
				break
			}
		}
		updated, err = updateDenoConfig(input, extra[0], extra[1], modules, plain)
	case "deno-deps":
		// deno-deps INPUT OUTPUT CORE_DIR CLIENTS_DIR [MODULE...]
		//
		// The deno.json counterpart of shared-deps: wire a client scope to its
		// vendored core and client packages as import-map aliases — Deno resolves
		// through the map, not node_modules — plus the unstable flags the library
		// needs under Deno. A MODULE of NAME=TARGET maps @dagger.io/NAME to TARGET
		// verbatim. CORE_DIR "-" writes no facade alias, and with no MODULE prunes
		// everything this writer owns.
		if len(extra) < 2 {
			return fmt.Errorf("usage: config-updater deno-deps INPUT_PATH OUTPUT_PATH CORE_DIR CLIENTS_DIR [MODULE...]")
		}
		updated, err = updateDenoDeps(input, extra[0], extra[1], extra[2:])
	case "shared-deps":
		// shared-deps INPUT OUTPUT CORE_REL [CLIENT_NAME=CLIENT_REL ...]
		//
		// A CLIENT_REL of `version:<spec>` is a registry dependency rather than
		// a path, which is how a scope with no vendored library names the
		// packages it imports.
		//
		// Wire a package.json to the workspace's vendored shared core and to the
		// client packages this scope declares, all as file: dependencies in the
		// @dagger.io/* namespace the SDK owns. CORE_REL and each CLIENT_REL are
		// paths relative to the directory holding this package.json.
		if len(extra) < 1 {
			return fmt.Errorf("usage: config-updater shared-deps INPUT_PATH OUTPUT_PATH CORE_REL [NAME=REL ...] [--entrypoint]")
		}
		updated, err = updateSharedDeps(input, extra[0], extra[1:], entrypoint)
	default:
		return fmt.Errorf("unknown subcommand %q (expected one of: package-json, tsconfig, deno-config, deno-deps, shared-deps)", subcommand)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", subcommand, err)
	}

	// Indent every config we write, key order preserved. sjson edits in place,
	// which reads as "preserve the user's formatting" but only holds for the
	// parts it does not touch: keys it adds are appended compactly, and a file
	// created from scratch comes out as a single line. Committed config that
	// people read and edit is worth a whole-file reformat.
	//
	// Width is pretty's own default, not zero, which is what keeps a short array
	// on one line. Zero explodes `"@dagger.io/dagger": ["./sdk/index.ts"]` across
	// three lines, so the tsconfig.json we write stops matching the engine's byte
	// for byte — for two generators that are supposed to agree.
	out := pretty.PrettyOptions([]byte(updated), &pretty.Options{Indent: "  ", Width: 80})

	return os.WriteFile(outputPath, out, 0o644)
}

func readInput(path string) (string, error) {
	contents, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "{}", nil
	case err != nil:
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	stripped := removeJSONComments(string(contents))
	if len(bytes.TrimSpace([]byte(stripped))) == 0 {
		return "{}", nil
	}
	return stripped, nil
}

func updatePackageJSON(packageJSON string, entrypoint bool) (string, error) {
	packageJSON, err := sjson.Set(packageJSON, "type", "module")
	if err != nil {
		return "", fmt.Errorf("set type=module: %w", err)
	}

	// Pin typescript unless the module already chose a version. Under a
	// [runtime], the runtime mounts its own prebuilt copy — and skips dependency
	// installation for an otherwise dependency-free module — only when the pin
	// matches the engine's default, so drifting from it silently turns every
	// call into an install. Init seeds an entrypoint module through here too,
	// with the entrypoint's pin, so shared-deps finds it already settled.
	//
	// That pin is a devDependency, and seeding it alone would put
	// devDependencies ahead of the dependencies shared-deps links next, where a
	// manifest wired from nothing has them the other way round: holding the
	// place keeps the two byte-identical (TestUpdateSharedDeps_DependencyOrder…).
	if entrypoint {
		packageJSON, err = setValueIfNotExists(packageJSON, "dependencies", map[string]any{})
		if err != nil {
			return "", fmt.Errorf("seed dependencies: %w", err)
		}
	}
	packageJSON, err = pinTypeScript(packageJSON, entrypoint)
	if err != nil {
		return "", err
	}

	packageJSON, err = pinNodeTypes(packageJSON)
	if err != nil {
		return "", err
	}

	// Remove legacy in-tree @dagger.io/dagger deps so we transition cleanly to
	// the engine-managed bundle. Matches dagger/dagger UpdatePackageJSONForModule.
	for _, key := range []string{
		"dependencies." + gjson.Escape(daggerLibPathAlias),
		"devDependencies." + gjson.Escape(daggerLibPathAlias),
	} {
		packageJSON, err = sjson.Delete(packageJSON, key)
		if err != nil {
			return "", fmt.Errorf("delete %s: %w", key, err)
		}
	}

	// The entrypoint layout links each generated client as a file: dependency
	// on its clients/<name> package. This layout resolves clients through
	// tsconfig aliases into sdk/ and removes those packages, so a link left
	// behind points at nothing and fails the runtime's install at call time.
	// Only a scope-local file: path is ours to take — the rule updateSharedDeps
	// prunes by — a registry or ../ dependency is the user's.
	if existing := gjson.Get(packageJSON, "dependencies"); existing.Exists() {
		for key, val := range existing.Map() {
			if !isModuleAlias(key) || !isScopeLocalFileRef(val.String()) {
				continue
			}
			packageJSON, err = sjson.Delete(packageJSON, "dependencies."+gjson.Escape(key))
			if err != nil {
				return "", fmt.Errorf("prune %s: %w", key, err)
			}
		}
	}

	return packageJSON, nil
}

// updateSharedDeps rewrites a package.json so the @dagger.io/* namespace it
// depends on matches exactly what this scope resolves: the vendored shared core
// as @dagger.io/dagger, and one @dagger.io/<name> per client this scope
// declares. Each is a file: dependency on a path relative to this package.
//
// This is the whole link under the "package manifest is the only link" design:
// the config the language's own resolver reads is what wires a consumer to a
// client, not a dagger.toml entry and not a mount. The SDK owns the whole
// @dagger.io/* namespace here, so a client that has left the scope has its dep
// pruned — anything under @dagger.io/* that this run does not write is removed,
// which is how a dropped client stops resolving.
//
// Non-@dagger.io dependencies, and every other key in the file, are the user's
// and are left untouched.
func updateSharedDeps(packageJSON, coreRel string, clientPairs []string, entrypoint bool) (string, error) {
	// "type" is the user's field, so only an absent one is filled in: a scope
	// that declares its module system — "commonjs" included — keeps it. The
	// generated packages carry their own "type": "module", so they load as ESM
	// whatever the scope's own code is; a module's manifest is the SDK's
	// (updatePackageJSON) and still gets the value forced.
	packageJSON, err := setIfNotExists(packageJSON, "type", "module")
	if err != nil {
		return "", fmt.Errorf("set type=module: %w", err)
	}

	// Desired @dagger.io/* deps: core plus each declared client. Built first so
	// pruning below can drop anything not in it. A "?"-prefixed pair is
	// keep-only: the package is generated but not installed by default (the self
	// client), so its dep is preserved when the user added it and never added
	// for them. CORE_REL "-" means the scope has no generated core any more (its
	// last client left), so the core dep is not desired and a file:./ one is
	// pruned with the rest.
	desired := map[string]string{}
	if coreRel != "-" {
		desired[daggerLibPathAlias] = "file:" + coreRel
	}
	keepOnly := map[string]bool{}
	for _, pair := range clientPairs {
		optional := strings.HasPrefix(pair, "?")
		name, rel, ok := strings.Cut(strings.TrimPrefix(pair, "?"), "=")
		if !ok || name == "" || rel == "" {
			return "", fmt.Errorf("client spec %q must be [?]NAME=REL", pair)
		}
		// A `version:` prefix means a registry spec rather than a path, for a
		// scope that resolves the library from npm instead of carrying it.
		if spec, ok := strings.CutPrefix(rel, "version:"); ok {
			desired["@dagger.io/"+name] = spec
		} else {
			desired["@dagger.io/"+name] = "file:" + rel
		}
		if optional {
			keepOnly["@dagger.io/"+name] = true
		}
	}

	// Prune only the SDK's own generated clients for this scope that this run no
	// longer writes — those are the "file:./<name>" deps beside the manifest. A
	// dep the user added by hand, pointing at another scope's client (a "file:../"
	// path) or a registry, is theirs to keep: installing a client generated
	// elsewhere for a self-call is a real use, and regeneration must not clobber
	// it. Core (@dagger.io/dagger, a "file:../" path) is always in `desired`, so
	// it is never touched here.
	if existing := gjson.Get(packageJSON, "dependencies"); existing.Exists() {
		for key, val := range existing.Map() {
			if !strings.HasPrefix(key, "@dagger.io/") {
				continue
			}
			if _, keep := desired[key]; keep {
				continue
			}
			if !isScopeLocalFileRef(val.String()) {
				continue
			}
			packageJSON, err = sjson.Delete(packageJSON, "dependencies."+gjson.Escape(key))
			if err != nil {
				return "", fmt.Errorf("prune %s: %w", key, err)
			}
		}
	}

	// Write the desired set. Sorted so the output is deterministic regardless of
	// the order clients were passed in. A keep-only dep is refreshed when
	// present — so a moved package keeps a working path — and otherwise left out.
	names := make([]string, 0, len(desired))
	for name := range desired {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		current := gjson.Get(packageJSON, "dependencies."+gjson.Escape(name))
		if keepOnly[name] {
			// Refresh only an install of our own generated package (a file: path
			// inside the scope); absent means the user has not opted in, and any
			// other value is theirs — a client installed from another scope, or a
			// registry.
			if !current.Exists() || !isScopeLocalFileRef(current.String()) {
				continue
			}
		}
		// npm rewrites "file:./x" to "file:x" on install; the two name the same
		// package, so an already-equivalent value is left as npm spelled it
		// rather than flip-flopping with every generate.
		if current.Exists() && normalizeFileRef(current.String()) == normalizeFileRef(desired[name]) {
			continue
		}
		packageJSON, err = sjson.Set(packageJSON, "dependencies."+gjson.Escape(name), desired[name])
		if err != nil {
			return "", fmt.Errorf("set %s dependency: %w", name, err)
		}
	}

	packageJSON, err = pinTypeScript(packageJSON, entrypoint)
	if err != nil {
		return "", err
	}

	packageJSON, err = pinNodeTypes(packageJSON)
	if err != nil {
		return "", err
	}

	return sortDependencies(packageJSON)
}

// sortDependencies rewrites the dependencies object with its keys in order.
//
// sjson appends a key it adds, so without this the result depends on what the
// file already held rather than only on the inputs: `module init` seeds the
// manifest with the typescript pin and this then links the core package after
// it, while wiring a scope whose package.json was deleted writes the two the
// other way round. Same scope, same inputs, two outputs — so deleting a
// generated manifest and regenerating it produced a diff. Sorting is also what
// every package manager rewrites the section to on install.
func sortDependencies(packageJSON string) (string, error) {
	deps := gjson.Get(packageJSON, "dependencies")
	if !deps.IsObject() {
		return packageJSON, nil
	}

	entries := deps.Map()
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)

	sorted := "{}"
	for _, name := range names {
		var err error
		sorted, err = sjson.SetRaw(sorted, gjson.Escape(name), entries[name].Raw)
		if err != nil {
			return "", fmt.Errorf("sort %s dependency: %w", name, err)
		}
	}

	return sjson.SetRaw(packageJSON, "dependencies", sorted)
}

// normalizeFileRef strips the spelling differences npm introduces in a file:
// value ("file:./x" vs "file:x"), so equivalence checks compare paths.
func normalizeFileRef(value string) string {
	rel, ok := strings.CutPrefix(value, "file:")
	if !ok {
		return value
	}
	return "file:" + strings.TrimPrefix(rel, "./")
}

// isScopeLocalFileRef reports whether a dependency value is a file: path inside
// the scope — the SDK's own generated packages. npm rewrites "file:./x" to
// "file:x" on install, so both spellings count; a parent path ("file:../…") or
// an absolute one points outside the scope and is the user's.
func isScopeLocalFileRef(value string) bool {
	rel, ok := strings.CutPrefix(value, "file:")
	if !ok {
		return false
	}
	rel = strings.TrimPrefix(rel, "./")
	return rel != "" && !strings.HasPrefix(rel, "../") && !strings.HasPrefix(rel, "/")
}

// defaultTypeScriptVersion mirrors dagger/dagger tsdistconsts.DefaultTypeScriptVersion.
const defaultTypeScriptVersion = "5.9.3"

// entrypointTypeScriptVersion is the compiler a new entrypoint module gets.
// Nothing at call time reads it — the recipe bundles with esbuild, and the
// scanner installs its own compiler — so unlike the [runtime] pin it needs
// no engine to match, and is a devDependency for the reason pinNodeTypes
// gives: the install every call runs skips the ~34MB TypeScript 7 package.
const entrypointTypeScriptVersion = "7.1.2"

// pinTypeScript adds the default typescript pin unless the module already
// declares one, in any dependency section. devDependencies is the normal
// place to put a compiler, and peerDependencies is where `bun init` puts it,
// so writing dependencies.typescript without looking there leaves the module
// declaring two versions of the same package — npm resolves that to the
// runtime one, quietly overriding the compiler the user chose.
//
// The default is the [runtime]'s, which client scopes keep too, unless
// entrypoint is set; a scope that already declares a version keeps it either
// way, so a module moved onto an entrypoint keeps the compiler it had.
func pinTypeScript(packageJSON string, entrypoint bool) (string, error) {
	for _, section := range []string{"dependencies", "devDependencies", "peerDependencies"} {
		if gjson.Get(packageJSON, section+".typescript").Exists() {
			return packageJSON, nil
		}
	}

	key, version := "dependencies.typescript", defaultTypeScriptVersion
	if entrypoint {
		key, version = "devDependencies.typescript", entrypointTypeScriptVersion
	}
	packageJSON, err := sjson.Set(packageJSON, key, version)
	if err != nil {
		return "", fmt.Errorf("set typescript dependency: %w", err)
	}
	return packageJSON, nil
}

// declaredTypeScriptMajor is the major version of the typescript a
// package.json declares, read the way pinTypeScript looks for it, or 0 when
// there is none or the spec does not start with a version ("latest", a
// workspace: or git reference) — callers treat 0 as "not known to be newer".
// A range counts by its lower bound.
func declaredTypeScriptMajor(packageJSON string) int {
	for _, section := range []string{"dependencies", "devDependencies", "peerDependencies"} {
		spec := gjson.Get(packageJSON, section+".typescript")
		if !spec.Exists() {
			continue
		}
		version := strings.TrimLeft(strings.TrimPrefix(spec.String(), "npm:typescript@"), "^~>=v ")
		major, _ := strconv.Atoi(version[:len(version)-len(strings.TrimLeft(version, "0123456789"))])
		return major
	}
	return 0
}

const (
	nodeTypesPackage = "@types/node"
	// Tracks the major of the node image the generated entrypoint recipe runs
	// on (templates/entrypoint_dang.go dangNodeImageRef). A range, not a pin:
	// nothing matches on this one the way the runtime matches on the typescript
	// version, and the user is the only one who installs it.
	defaultNodeTypesVersion = "^24"
)

// pinNodeTypes declares @types/node unless the scope already declares it.
//
// Not a bundling leak to be fixed in the bundle like the rest of #94: the
// dispatcher this SDK generates reads stdin through `Buffer` and `process`,
// and core.d.ts takes `LogOutput` as a `node:stream` Writable, so the scope
// really is a Node program and really does need the Node types to type-check.
// A devDependency because every install the generated recipe runs omits dev
// (`npm install --omit=dev`, `yarn install --prod`, ...), so this costs a call
// nothing — it is there for the user's own `tsc` and their editor.
//
// Deno scopes never reach this: they get a deno.json and no package.json, and
// Deno ships the node types itself.
func pinNodeTypes(packageJSON string) (string, error) {
	// Escaped, not spelled out: gjson reads a leading @ as a modifier, and sjson
	// answers a path it cannot parse by returning the document unchanged and no
	// error — so an unescaped key here writes nothing and says nothing.
	key := gjson.Escape(nodeTypesPackage)
	for _, section := range []string{"dependencies", "devDependencies", "peerDependencies"} {
		if gjson.Get(packageJSON, section+"."+key).Exists() {
			return packageJSON, nil
		}
	}

	packageJSON, err := sjson.Set(packageJSON, "devDependencies."+key, defaultNodeTypesVersion)
	if err != nil {
		return "", fmt.Errorf("set %s dependency: %w", nodeTypesPackage, err)
	}
	return packageJSON, nil
}

// noLibAlias is the CORE_DIR sentinel that says "the SDK is not the resolver":
// write no @dagger.io/dagger path alias, and remove one a previous layout left.
// The shared-core node/bun layout uses it — the module resolves the library
// through package.json + an install, not a tsconfig path.
const noLibAlias = "-"

func updateTSConfig(tsConfig, coreDir, clientsDir string, modules []string, typescriptMajor int) (string, error) {
	var err error
	if coreDir == noLibAlias {
		tsConfig, err = removeLibAliases(tsConfig, "compilerOptions.paths")
	} else {
		tsConfig, err = syncLibAliases(tsConfig, "compilerOptions.paths", libDir(coreDir), true)
	}
	if err != nil {
		return "", err
	}

	tsConfig, err = syncModuleAliases(tsConfig, "compilerOptions.paths", clientsDir, modules, true)
	if err != nil {
		return "", err
	}

	// A paths object emptied by the removals above is noise; drop it so the
	// module's tsconfig carries only what it needs.
	if gjson.Get(tsConfig, "compilerOptions.paths").Exists() && len(gjson.Get(tsConfig, "compilerOptions.paths").Map()) == 0 {
		tsConfig, err = sjson.Delete(tsConfig, "compilerOptions.paths")
		if err != nil {
			return "", err
		}
	}

	tsConfig, err = sjson.Set(tsConfig, "compilerOptions.experimentalDecorators", true)
	if err != nil {
		return "", fmt.Errorf("set experimentalDecorators: %w", err)
	}

	return fillTSConfigDefaults(tsConfig, typescriptMajor)
}

// fillTSConfigDefaults writes the compiler options a generated module needs to
// type-check as it comes out, and only the ones the module has not chosen for
// itself.
//
// Without them everything defaults: ES5, which has no Promise and no
// Object.entries, and classic resolution, which does not look in node_modules
// at all. `tsc --noEmit -p tsconfig.json` on a freshly generated module
// answered with 525 errors from inside the SDK's own generated files, so the
// one command a user reaches for when their editor is red was useless.
//
// Absent-only, the way "type" is handled in updateSharedDeps: a target is the
// module's call, and regeneration must not drag it back. No `lib`, because the
// default for a target already includes it; no `strict`, because turning it on
// is a judgement about the user's own code.
//
// Two exceptions, each for a TypeScript the module declares
// (typescriptMajor, 0 when unknown) where the generated files cannot
// type-check otherwise.
func fillTSConfigDefaults(tsConfig string, typescriptMajor int) (string, error) {
	tsConfig, err := setValueIfNotExists(tsConfig, "compilerOptions.target", "ES2022")
	if err != nil {
		return "", fmt.Errorf("set target: %w", err)
	}

	// TypeScript 6 stopped loading installed @types packages on its own
	// (`types` defaults to []), so the @types/node pinNodeTypes declares
	// reaches the program only when named: without it the dispatcher's
	// `process` and node:fs, and core.d.ts's node:stream, fail with TS2591. Named
	// here, not by a `/// <reference types="node" />` in those files, because
	// Deno shares them and rejects that directive. Not on 5.x, where naming
	// `types` would stop it loading the user's other @types packages.
	if typescriptMajor >= 6 {
		tsConfig, err = appendIfNotExists(tsConfig, "compilerOptions.types", "node")
		if err != nil {
			return "", fmt.Errorf("add node types: %w", err)
		}
	}

	// TypeScript 7 removed the node10 and classic resolvers outright (TS5108,
	// with no ignoreDeprecations escape), so a module still on the 0.x
	// template's `"moduleResolution": "Node"` stops compiling the moment it
	// declares 7. Only then is the user's value replaced, by the pair a new
	// module gets: under 5 and 6 it still resolves, and Bundler enforces the
	// `exports` maps node10 ignores, which can break a deep import.
	resolver := strings.ToLower(gjson.Get(tsConfig, "compilerOptions.moduleResolution").String())
	if typescriptMajor >= 7 && slices.Contains([]string{"node", "node10", "classic"}, resolver) {
		for _, kv := range [][2]string{{"module", "ESNext"}, {"moduleResolution", "Bundler"}} {
			tsConfig, err = sjson.Set(tsConfig, "compilerOptions."+kv[0], kv[1])
			if err != nil {
				return "", fmt.Errorf("set %s: %w", kv[0], err)
			}
		}
	}

	// Written as a pair or not at all: the two constrain each other, so filling
	// one in beside a value the user picked for the other is how you produce
	// TS5095 ("'bundler' can only be used when 'module' is ...") in a config
	// that was fine before regeneration touched it.
	module := gjson.Get(tsConfig, "compilerOptions.module").Exists()
	resolution := gjson.Get(tsConfig, "compilerOptions.moduleResolution").Exists()
	if !module && !resolution {
		// Bundler, not Node16/NodeNext: the generated entrypoint imports the
		// module's own source extensionless ("./src/index"), which the Node
		// resolvers reject outright.
		for _, kv := range [][2]string{{"module", "ESNext"}, {"moduleResolution", "Bundler"}} {
			tsConfig, err = sjson.Set(tsConfig, "compilerOptions."+kv[0], kv[1])
			if err != nil {
				return "", fmt.Errorf("set %s: %w", kv[0], err)
			}
		}
	}

	return tsConfig, nil
}

// removeLibAliases deletes the @dagger.io/dagger and /telemetry aliases under
// keyPath, for a scope where package.json rather than a path alias resolves the
// library.
func removeLibAliases(jsonStr, keyPath string) (string, error) {
	for _, alias := range []string{daggerLibPathAlias, daggerTelemetryPathAlias} {
		var err error
		jsonStr, err = sjson.Delete(jsonStr, keyPath+"."+gjson.Escape(alias))
		if err != nil {
			return "", fmt.Errorf("remove %s alias: %w", alias, err)
		}
	}
	return jsonStr, nil
}

// moduleAliasPrefix scopes the per-module specifiers a module's source imports
// its generated clients through: @dagger.io/<module> resolves to
// ./clients/<module>.gen.ts. It is the @dagger.io npm scope, one segment per
// module — the same name a client would carry if published — and deliberately
// not under @dagger.io/dagger, which is the core library.
const moduleAliasScope = "@dagger.io/"

func moduleAlias(module string) string {
	return moduleAliasScope + module
}

func moduleAliasTarget(clientsDir, module string) string {
	if clientsDir == "" {
		return "./" + module + ".gen.ts"
	}
	// A trailing slash selects the packaged layout, where each client sits in
	// its own directory: ./clients/<m>/<m>.gen.ts rather than ./clients/<m>.gen.ts.
	if strings.HasSuffix(clientsDir, "/") {
		return "./" + clientsDir + module + "/" + module + ".gen.ts"
	}
	return "./" + clientsDir + "/" + module + ".gen.ts"
}

// isModuleAlias reports whether a config key is one of the per-module client
// aliases this writer owns: an @dagger.io scoped name with a single segment,
// excluding the core library @dagger.io/dagger (and thus its /telemetry
// sub-path). Those two are static runtime surface, never pruned.
func isModuleAlias(key string) bool {
	rest, ok := strings.CutPrefix(key, moduleAliasScope)
	if !ok || rest == "dagger" || strings.Contains(rest, "/") {
		return false
	}
	return true
}

// syncLibAliases points the @dagger.io/dagger and @dagger.io/dagger/telemetry
// aliases at the library under libDir — a path relative to the config, either
// the module's own "./sdk" or the workspace's shared core
// ("../../.dagger/core/typescript"). asArray selects tsconfig's []string value
// shape over deno's plain string.
func syncLibAliases(jsonStr, keyPath, libDir string, asArray bool) (string, error) {
	// "-" means the scope has no facade: remove the aliases rather than point
	// them at a directory that is not there. An import map entry for a missing
	// file is one a user's own import resolves to and then fails on.
	if libDir == "-" {
		var err error
		for _, alias := range []string{daggerLibPathAlias, daggerTelemetryPathAlias} {
			jsonStr, err = sjson.Delete(jsonStr, keyPath+"."+gjson.Escape(alias))
			if err != nil {
				return "", fmt.Errorf("remove %s alias: %w", alias, err)
			}
		}
		return jsonStr, nil
	}
	entries := []struct{ alias, target string }{
		{daggerLibPathAlias, libDir + "/index.ts"},
		{daggerTelemetryPathAlias, libDir + "/telemetry.ts"},
	}
	var err error
	for _, e := range entries {
		var value any = e.target
		if asArray {
			value = []string{e.target}
		}
		jsonStr, err = sjson.Set(jsonStr, keyPath+"."+gjson.Escape(e.alias), value)
		if err != nil {
			return "", fmt.Errorf("set %s alias: %w", e.alias, err)
		}
	}
	return jsonStr, nil
}

// libDir is the config-relative directory the @dagger.io/dagger aliases point
// at: the module's own embedded "./sdk" when empty, or the given relative path
// to the workspace's shared core.
func libDir(coreDir string) string {
	if coreDir == "" {
		return "./sdk"
	}
	return coreDir
}

// updateScopeAliases syncs the SDK-owned aliases in a module scope's config —
// @dagger.io/dagger, its /telemetry sub-path, and one @dagger.io/<module> per
// generated client — leaving every other key alone.
func updateScopeAliases(jsonStr, keyPath, libDir, clientsDir string, modules []string, asArray bool) (string, error) {
	jsonStr, err := syncLibAliases(jsonStr, keyPath, libDir, asArray)
	if err != nil {
		return "", err
	}
	return syncModuleAliases(jsonStr, keyPath, clientsDir, modules, asArray)
}

// syncModuleAliases makes the config's @dagger.io/<module> entries under
// keyPath match the given module list exactly: one alias per module, stale
// entries for modules that left the closure removed. The core @dagger.io/dagger
// aliases and any non-module key are untouched. asArray selects tsconfig's
// []string value shape over deno's plain string.
func syncModuleAliases(jsonStr, keyPath, clientsDir string, modules []string, asArray bool) (string, error) {
	// A `NAME=TARGET` entry names its own target verbatim, which is how a
	// published package gets an `npm:` specifier instead of a path. A bare NAME
	// keeps the generated-client path.
	type entry struct{ name, target string }
	entries := make([]entry, 0, len(modules))
	for _, module := range modules {
		if name, target, ok := strings.Cut(module, "="); ok {
			entries = append(entries, entry{name, target})
			continue
		}
		entries = append(entries, entry{module, ""})
	}

	keep := map[string]bool{}
	for _, e := range entries {
		keep[moduleAlias(e.name)] = true
	}

	var stale []string
	gjson.Get(jsonStr, keyPath).ForEach(func(key, _ gjson.Result) bool {
		if k := key.String(); isModuleAlias(k) && !keep[k] {
			stale = append(stale, k)
		}
		return true
	})

	var err error
	for _, k := range stale {
		jsonStr, err = sjson.Delete(jsonStr, keyPath+"."+gjson.Escape(k))
		if err != nil {
			return "", fmt.Errorf("remove stale module alias %s: %w", k, err)
		}
	}
	for _, e := range entries {
		target := e.target
		if target == "" {
			target = moduleAliasTarget(clientsDir, e.name)
		}
		var value any = target
		if asArray {
			value = []string{target}
		}
		jsonStr, err = sjson.Set(jsonStr, keyPath+"."+gjson.Escape(moduleAlias(e.name)), value)
		if err != nil {
			return "", fmt.Errorf("set module alias for %s: %w", e.name, err)
		}
	}
	return jsonStr, nil
}

func updateDenoConfig(denoConfig, coreDir, clientsDir string, modules, plain []string) (string, error) {
	// Deno resolves dependencies through this map rather than node_modules, so
	// the compiler the module's own code needs has to be declared here.
	denoConfig, err := setIfNotExists(denoConfig, "imports.typescript", "npm:typescript@"+defaultTypeScriptVersion)
	if err != nil {
		return "", fmt.Errorf("set typescript import: %w", err)
	}

	denoConfig, err = sjson.Set(denoConfig, "nodeModulesDir", "auto")
	if err != nil {
		return "", fmt.Errorf("set nodeModulesDir: %w", err)
	}

	for _, flag := range denoUnstableFlags {
		denoConfig, err = appendIfNotExists(denoConfig, "unstable", flag)
		if err != nil {
			return "", fmt.Errorf("append unstable %s: %w", flag, err)
		}
	}

	denoConfig, err = sjson.Set(denoConfig, "compilerOptions.experimentalDecorators", true)
	if err != nil {
		return "", fmt.Errorf("set experimentalDecorators: %w", err)
	}

	// Verbatim keys, so the @dagger.io/* alias syncing below leaves them alone —
	// it prunes anything in its own namespace that it does not own.
	for _, entry := range plain {
		name, target, ok := strings.Cut(entry, "=")
		if !ok || name == "" || target == "" {
			return "", fmt.Errorf("plain import %q must be NAME=TARGET", entry)
		}
		denoConfig, err = sjson.Set(denoConfig, "imports."+gjson.Escape(name), target)
		if err != nil {
			return "", fmt.Errorf("set import %s: %w", name, err)
		}
	}

	denoConfig, err = updateScopeAliases(denoConfig, "imports", libDir(coreDir), clientsDir, modules, false)
	if err != nil {
		return "", err
	}

	return denoConfig, nil
}

// updateDenoDeps wires a client scope's deno.json to the packages under its
// clients/: the @dagger.io/dagger aliases at coreDir, one @dagger.io/<module>
// per client, and the unstable flags the library needs under Deno — core.js
// imports node builtins bare, index.ts reaches client.gen.ts through a .js
// specifier, and the provisioning path uses Node's timers.
//
// The deno.json counterpart of updateSharedDeps. Deno resolves through its
// import map rather than node_modules, and reads a package.json beside a
// deno.json as "bring your own node_modules": the file: deps a node scope gets
// would leave a Deno app expecting an install nothing runs, and its
// `deno check` asking for an @types/node nobody declared. Nothing module-only
// is written — no compiler import, no nodeModulesDir, no experimentalDecorators,
// which Deno warns about on every run of an app that never uses decorators.
//
// coreDir "-" means the scope has no facade. With clients left that is a
// registry scope, whose layers come in as NAME=TARGET modules; with none, its
// last client left: every alias and flag this writer owns goes, and an
// `imports` or `unstable` emptied by that goes with them. The user's own
// entries and flags are untouched either way.
func updateDenoDeps(denoConfig, coreDir, clientsDir string, modules []string) (string, error) {
	var err error
	if coreDir != noLibAlias || len(modules) > 0 {
		denoConfig, err = updateScopeAliases(denoConfig, "imports", libDir(coreDir), clientsDir, modules, false)
		if err != nil {
			return "", err
		}
		for _, flag := range denoUnstableFlags {
			denoConfig, err = appendIfNotExists(denoConfig, "unstable", flag)
			if err != nil {
				return "", fmt.Errorf("append unstable %s: %w", flag, err)
			}
		}
		return denoConfig, nil
	}

	denoConfig, err = removeLibAliases(denoConfig, "imports")
	if err != nil {
		return "", err
	}
	denoConfig, err = syncModuleAliases(denoConfig, "imports", clientsDir, nil, false)
	if err != nil {
		return "", err
	}
	denoConfig, err = removeUnstableFlags(denoConfig, denoUnstableFlags)
	if err != nil {
		return "", err
	}
	for _, key := range []string{"imports", "unstable"} {
		denoConfig, err = deleteIfEmpty(denoConfig, key)
		if err != nil {
			return "", err
		}
	}
	return denoConfig, nil
}

// removeUnstableFlags drops the given flags from the `unstable` array, keeping
// the user's own in the order they had them.
func removeUnstableFlags(jsonStr string, flags []string) (string, error) {
	current := gjson.Get(jsonStr, "unstable")
	if !current.IsArray() {
		return jsonStr, nil
	}
	drop := map[string]bool{}
	for _, flag := range flags {
		drop[flag] = true
	}
	kept := []string{}
	for _, v := range current.Array() {
		if !drop[v.String()] {
			kept = append(kept, v.String())
		}
	}
	if len(kept) == len(current.Array()) {
		return jsonStr, nil
	}
	return sjson.Set(jsonStr, "unstable", kept)
}

// deleteIfEmpty removes key when it is an empty object or array: a container
// the removals above left holding nothing of the user's is noise in a file
// they read and edit.
func deleteIfEmpty(jsonStr, key string) (string, error) {
	value := gjson.Get(jsonStr, key)
	if (value.IsObject() && len(value.Map()) == 0) || (value.IsArray() && len(value.Array()) == 0) {
		return sjson.Delete(jsonStr, key)
	}
	return jsonStr, nil
}

// setIfNotExists sets path to value only when path is absent, preserving any
// user-provided value. Mirrors tsutils.setIfNotExists.
func setIfNotExists(jsonStr, path, value string) (string, error) {
	return setValueIfNotExists(jsonStr, path, value)
}

// setValueIfNotExists is setIfNotExists for non-string JSON values (bool, etc.).
func setValueIfNotExists(jsonStr, path string, value any) (string, error) {
	if gjson.Get(jsonStr, path).Exists() {
		return jsonStr, nil
	}
	return sjson.Set(jsonStr, path, value)
}

func appendIfNotExists(jsonStr, path, value string) (string, error) {
	for _, v := range gjson.Get(jsonStr, path).Array() {
		if v.String() == value {
			return jsonStr, nil
		}
	}
	return sjson.Set(jsonStr, path+".-1", value)
}

// removeJSONComments strips // line comments so sjson can parse user configs
// that include JSONC-style comments (common in tsconfig.json).
func removeJSONComments(input string) string {
	var out bytes.Buffer
	inString := false
	escaped := false
	runes := []rune(input)

	for i := 0; i < len(runes); i++ {
		c := runes[i]

		if c == '"' && !escaped {
			inString = !inString
		}

		if !inString && c == '/' && i+1 < len(runes) && runes[i+1] == '/' {
			for i < len(runes) && runes[i] != '\n' {
				i++
			}
			out.WriteRune('\n')
			continue
		}

		out.WriteRune(c)
		escaped = (c == '\\' && !escaped)
	}

	return out.String()
}
