package typescriptgenerator

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"codegen/generator"
	"codegen/generator/namingtest"
)

// TestGenerateDangEntrypoint pins the Dang program against the same typedef the
// dispatcher is rendered from, so the two halves of a module entrypoint stay
// derived from one scan. The fixture is the introspector's own output, and it
// covers what has to survive the retarget from TypeScript to Dang: a defaulted
// constructor argument, an exposed object field, an optional argument, a list
// argument, an enum with renamed members, an interface, and a void return.
func TestGenerateDangEntrypoint(t *testing.T) {
	gen := &TypeScriptGenerator{Config: generator.Config{
		DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
			TypedefJSONPath: "testdata/typedef_smoke.json",
			Naming:          smokeNaming(),
			ClientVersion:   "v1.0.0-beta.20",
			Runtime:         "node",
			ModulePath:      ".",
		},
	}}

	state, err := gen.GenerateDangEntrypoint(context.Background())
	require.NoError(t, err)

	got := readOverlay(t, state, DefaultDangEntrypointFile)

	const goldenPath = "testdata/dang_entrypoint_smoke_want.dang"
	if *updateFixtures {
		require.NoError(t, os.WriteFile(goldenPath, []byte(got), 0o600))
	}
	want, err := os.ReadFile(goldenPath)
	require.NoError(t, err)

	require.Equal(t, string(want), got)
}

// TestGenerateDangEntrypointDefaultConstructor covers the two halves of the
// constructor rule, from the fixture that holds both: a main class declaring no
// constructor, like the empty template's, beside a secondary class that does.
//
// The main object gets one whether or not it declared it. The engine identifies
// an entrypoint module's main object by its constructor typedef alone — there is
// no name fallback and no engine-side default as for runtime modules — so
// without one here the module loads cleanly and still shows nowhere.
//
// The secondary object gets none, however it was written: a second constructor
// in types() makes the engine reject the whole module with "multiple object
// constructors are not supported" (#89). Nothing is lost — a secondary class is
// constructed by the module's own code, never by the engine.
func TestGenerateDangEntrypointDefaultConstructor(t *testing.T) {
	gen := &TypeScriptGenerator{Config: generator.Config{
		DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
			TypedefJSONPath: "testdata/typedef_no_ctor.json",
			Naming:          naming(&namingtest.Engine{MainObject: "Test"}),
			ClientVersion:   "v1.0.0-beta.20",
			Runtime:         "node",
			ModulePath:      ".",
		},
	}}

	state, err := gen.GenerateDangEntrypoint(context.Background())
	require.NoError(t, err)
	got := readOverlay(t, state, DefaultDangEntrypointFile)

	require.Contains(t, got, strings.Join([]string{
		`      typeDef`,
		`        .withObject("Test", sourceMap: sourceMap("src/index.ts", 4, 14))`,
		`        .withConstructor(`,
		`          function("", typeDef.withObject("Test")),`,
		`        )`,
	}, "\n"))

	// The secondary class declares `constructor(text: string)`; its entry ends
	// at withObject, so its argument never reaches types() either.
	require.Contains(t, got, strings.Join([]string{
		`      typeDef`,
		`        .withObject("Helper", sourceMap: sourceMap("src/index.ts", 7, 14)),`,
	}, "\n"))
	require.NotContains(t, got, `typeDef.withObject("Helper"))`)

	// Only the main object may carry one: the engine rejects a types() list
	// holding two constructors.
	require.Equal(t, 1, strings.Count(got, ".withConstructor("))
}

// TestGenerateDangEntrypointRuntimes pins the one part of the program that is not
// derived from the typedef: the container recipe call() bakes. Each runtime needs
// a different image, a different way to reach the dispatcher, and — for deno,
// which resolves @dagger.io/dagger through deno.json rather than node_modules —
// a different mount layout.
func TestGenerateDangEntrypointRuntimes(t *testing.T) {
	for _, tc := range []struct {
		runtime string
		image   string
		exec    string
	}{
		{
			runtime: "node",
			image:   "node:24.13.1-alpine@sha256:",
			exec:    `["node", "--no-deprecation", "--enable-source-maps", "entrypoint/__dagger.dispatch.mjs", "engine-call", "/dagger/result.json"]`,
		},
		{
			runtime: "bun",
			image:   "oven/bun:1.3.0-alpine@sha256:",
			exec:    `["bun", "run", "entrypoint/__dagger.dispatch.ts", "engine-call", "/dagger/result.json"]`,
		},
		{
			runtime: "deno",
			image:   "denoland/deno:alpine-2.5.0@sha256:",
			exec:    `["deno", "run", "-q", "-A", "entrypoint/__dagger.dispatch.ts", "engine-call", "/dagger/result.json"]`,
		},
	} {
		t.Run(tc.runtime, func(t *testing.T) {
			gen := &TypeScriptGenerator{Config: generator.Config{
				DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
					TypedefJSONPath: "testdata/typedef_smoke.json",
					Naming:          smokeNaming(),
					ClientVersion:   "v1.0.0-beta.20",
					Runtime:         tc.runtime,
					ModulePath:      ".",
				},
			}}

			state, err := gen.GenerateDangEntrypoint(context.Background())
			require.NoError(t, err)
			got := readOverlay(t, state, DefaultDangEntrypointFile)

			require.Contains(t, got, tc.image)
			require.Contains(t, got, tc.exec)

			// @dagger.io/dagger is installed as a package.json file: dependency
			// (clients/dagger), never folded into node_modules by the recipe.
			require.NotContains(t, got, `withDirectory("@dagger.io/dagger"`)

			// esbuild is node-only — bun and deno run TypeScript themselves —
			// and is installed because a generated entrypoint has no engine
			// image to mount a loader out of. Node runs the bundle it writes,
			// so only node's recipe carries a bundle step at all.
			if tc.runtime == "node" {
				require.Contains(t, got, `"npm", "install", "-g", "esbuild@`)
				require.Contains(t, got, `.withExec(["esbuild", "entrypoint/__dagger.dispatch.ts", "--bundle"`)
			} else {
				require.NotContains(t, got, "esbuild")
				require.NotContains(t, got, ".mjs")
			}
		})
	}
}

// TestGenerateDangEntrypointBaseImage covers the module's `dagger.baseImage`:
// under a [runtime] the engine reads it and builds on it, so an entrypoint
// recipe that kept this SDK's pin would silently run the module on a different
// image than the one its config names (#91).
func TestGenerateDangEntrypointBaseImage(t *testing.T) {
	for _, runtime := range []string{"node", "bun", "deno"} {
		t.Run(runtime, func(t *testing.T) {
			gen := &TypeScriptGenerator{Config: generator.Config{
				DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
					TypedefJSONPath: "testdata/typedef_smoke.json",
					Naming:          smokeNaming(),
					ClientVersion:   "v1.0.0-beta.20",
					Runtime:         runtime,
					ModulePath:      ".",
					BaseImage:       "node:22-alpine",
				},
			}}

			state, err := gen.GenerateDangEntrypoint(context.Background())
			require.NoError(t, err)
			got := readOverlay(t, state, DefaultDangEntrypointFile)

			require.Contains(t, got, `from("node:22-alpine")`)
			require.NotContains(t, got, "@sha256:")
		})
	}
}

// renderDangEntrypoint is the recipe for one module path and include list.
func renderDangEntrypoint(t *testing.T, modulePath string, include ...string) string {
	t.Helper()
	gen := &TypeScriptGenerator{Config: generator.Config{
		DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
			TypedefJSONPath: "testdata/typedef_smoke.json",
			Naming:          smokeNaming(),
			ClientVersion:   "v1.0.0-beta.20",
			Runtime:         "node",
			ModulePath:      modulePath,
			Include:         include,
		},
	}}
	state, err := gen.GenerateDangEntrypoint(context.Background())
	require.NoError(t, err)
	return readOverlay(t, state, DefaultDangEntrypointFile)
}

// TestGenerateDangEntrypointMountsTheModuleContext pins what a call can see.
//
// The recipe used to mount `workspace.directory("/")` — the caller's whole
// workspace — which put every unrelated file in the repository inside the
// module's container (.git, build output, a root .env) and keyed the container
// on all of them. It now mounts the module context the engine assembled: the
// module directory, the manifest and whatever `resources` lists, and nothing
// else. The caller's workspace is not read at all, which is also what lets a
// module loaded from anywhere but the caller's checkout run.
func TestGenerateDangEntrypointMountsTheModuleContext(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mod     string
		include []string
	}{
		{name: "root", mod: "."},
		{name: "nested", mod: "apps/web"},
		{name: "with declared paths", mod: "apps/web", include: []string{"apps/shared"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := renderDangEntrypoint(t, tc.mod, tc.include...)

			// One mount, whatever the module's path and whatever it declares:
			// the engine decides what the context holds, and sourceSubpath
			// locates the module in it — which, unlike a baked path, is right
			// for a module whose context root is not the workspace root.
			require.Contains(t, got,
				`withMountedDirectory("/workspace", currentModule.contextDirectory.filter(exclude: ["**/node_modules"]))`)
			require.Contains(t, got, `withWorkdir("/workspace/" + currentModule.sourceSubpath)`)

			// The recipe reads no workspace: `sources` is the only member
			// that takes one, and everything below it builds from the context
			// the engine assembled out of what that returned.
			// "workspace." is the accessor; "/workspace" below it is just the
			// container path the context is mounted at.
			recipe := got[strings.Index(got, "  let runtime:"):]
			require.NotContains(t, recipe, "workspace.")
			require.Contains(t, got, "let dir = currentModule.source")
		})
	}
}

// TestGenerateDangEntrypointSources pins the member the engine reads while it
// loads the module source. It returns the directory the module builds from; the
// engine merges that into the module context before anything reads the module
// digest, which is what makes a call key follow a change to any of it.
//
// It is also what selects the interface: an entrypoint declaring `sources` gets
// a `types` and `call` with no workspace argument. Under the `resources` member
// this replaces, both still took one, and that workspace sat outside every cache
// key — so a read through it could be served stale.
func TestGenerateDangEntrypointSources(t *testing.T) {
	// Declared nothing: still emitted, because one shape for every module is
	// what the engine's contract keys on. The module's own directory alone.
	for _, mod := range []string{".", "apps/web"} {
		got := renderDangEntrypoint(t, mod)
		require.Contains(t, got, strings.Join([]string{
			`  pub sources(workspace: Workspace!): Directory! {`,
			`    directory`,
			`      .withDirectory(workspace.cwd, workspace.directory(".", exclude: ["**/.git", "**/node_modules"]))`,
			`  }`,
		}, "\n"))
	}

	// Declared paths are read module-relative, through the workspace the engine
	// hands in — whose cwd is the module, which is what each entry is keyed to.
	//
	// Grouped by parent directory and read with an include filter rather than
	// named directly: a pattern can be a directory, a file or a glob, and the
	// parent read spells all three the same way. The exclude is rebased onto the
	// read it applies to.
	got := renderDangEntrypoint(t, "apps/web",
		"apps/shared", "!apps/shared/testdata", "apps/tsconfig.base.json", "apps/other/x.ts")
	require.Contains(t, got,
		`      .withDirectory(workspace.cwd + "/..", workspace.directory("..", `+
			`include: ["shared", "tsconfig.base.json"], `+
			`exclude: ["shared/testdata", "**/.git", "**/node_modules"], gitignore: true))`)
	require.Contains(t, got,
		`      .withDirectory(workspace.cwd + "/../other", workspace.directory("../other", `+
			`include: ["x.ts"], exclude: ["**/.git", "**/node_modules"], gitignore: true))`)

	// The module's own directory comes last, so it wins a collision — and is
	// read without .gitignore, since a module may ignore the generated clients/
	// it cannot run without.
	sources := got[strings.Index(got, "pub sources"):strings.Index(got, "pub types")]
	require.Less(t,
		strings.Index(sources, `workspace.directory("..",`),
		strings.Index(sources, `workspace.directory(".",`))
	require.NotContains(t, sources, `workspace.directory(".", exclude: ["**/.git", "**/node_modules"], gitignore: true)`)
}

// TestGenerateDangEntrypointSourcesInstall pins the install context. A file:
// dependency pointing outside the module directory has nothing to resolve to
// without the context, and the symlink npm leaves for it is relative — so the
// module has to sit at its own subpath here, as it does under the runtime mount.
func TestGenerateDangEntrypointSourcesInstall(t *testing.T) {
	got := renderDangEntrypoint(t, "apps/web", "apps/shared")

	require.Contains(t, got, `let installDir = "/deps/" + currentModule.sourceSubpath`)
	require.Contains(t, got,
		`let outside = currentModule.contextDirectory.filter(exclude: [currentModule.sourceSubpath + "/**"])`)
	require.Contains(t, got, `acc.withFile(path, outside.file(path).sync(keyByContent: true))`)
	require.Contains(t, got, `withDirectory("/deps", resourceContext)`)
	// The module's own tree is dropped from that context and its manifest read
	// back in, so the install stays keyed on the manifests and the resources
	// rather than on the module's source.
	require.Contains(t, got, `withDirectory(installDir, installContext)`)
	require.Contains(t, got, `directory(installDir + "/node_modules")`)
	// The context is what the module declared outside itself, and a read of it
	// is keyed by the module's source along with everything else in it — so no
	// read of it reaches the install.
	require.NotContains(t, got, `withDirectory("/deps", currentModule.contextDirectory`)
	require.NotContains(t, got, `withDirectory(installDir, currentModule.source`)

	// With nothing declared the install reads the module directory alone, and
	// needs no subpath at all.
	plain := renderDangEntrypoint(t, "apps/web")
	require.Contains(t, plain, `withWorkdir("/deps")`)
	require.Contains(t, plain, `withDirectory("/deps", installContext)`)
	require.NotContains(t, plain, "installDir")
	require.NotContains(t, plain, "resourceContext")
	require.NotContains(t, plain, `currentModule.contextDirectory.filter(exclude: [currentModule.sourceSubpath`)
}

// TestGenerateDangEntrypointInstallNotKeyedByModule pins the two things that
// keep the install off the module's source, both of which a passing recipe
// hides: it installs the same tree either way, only more often.
//
// The content keying is why reading the manifest does not drag the module's
// source digest in behind it, and opting out of nesting is why the engine does
// not attach the module to the exec itself (dagger/dagger#14767). Lose either
// and every edit of every file in the module reinstalls.
func TestGenerateDangEntrypointInstallNotKeyedByModule(t *testing.T) {
	got := renderDangEntrypoint(t, "apps/web")

	// A file's content key includes its path in its snapshot, so the files are
	// keyed off a copy at the root, not off the module's own subpath: two modules
	// with the same manifest share one install.
	require.Contains(t, got, `let src = directory.withDirectory(".", currentModule.source, include: ["package.json", "package-lock.json", ".npmrc", "clients/**"])`)
	require.Contains(t, got, `let manifest = ["package.json", "package-lock.json", ".npmrc"].filter { name => src.exists(name) }`)
	require.Contains(t, got, `let clients = src.glob("clients/**").filter { path => path.hasSuffix("/") == false }`)
	require.Contains(t, got, `acc.withFile(path, src.file(path).sync(keyByContent: true))`)

	// Nothing reads the module's source as one directory for the install.
	require.NotContains(t, got, `withDirectory("/deps", currentModule.source`)

	for _, exec := range []string{
		`withExec(["apk", "add", "--no-cache", "ca-certificates"], disableDaggerInDagger: true)`,
		`withExec(["npm", "install", "-g", "esbuild@`,
		`withExec(["npm", "install", "--omit=dev"], disableDaggerInDagger: true)`,
	} {
		require.Contains(t, got, exec)
	}
	// The dispatcher is the one exec that keeps nesting: it runs the module's
	// own code, which calls Dagger.
	require.NotContains(t, got, `"engine-call"], disableDaggerInDagger: true)`)
}

// TestGenerateDangEntrypointInstallsDependencies pins the install step. Under a
// [runtime] the engine installs the module's dependencies before it runs
// anything; under an entrypoint nothing does that for us, so the recipe has to,
// with the manager the module actually uses.
func TestGenerateDangEntrypointInstallsDependencies(t *testing.T) {
	for _, tc := range []struct {
		name     string
		runtime  string
		manager  string
		version  string
		exec     string
		cache    string
		manifest string
		setup    string
	}{
		{
			name: "npm", runtime: "node", manager: "npm", version: "11.8.0",
			exec:     `withExec(["npm", "install", "--omit=dev"], disableDaggerInDagger: true)`,
			cache:    `withMountedCache("/root/.npm", cacheVolume("dagger-typescript-npm"))`,
			manifest: `"package.json", "package-lock.json", ".npmrc"`,
		},
		{
			name: "yarn", runtime: "node", manager: "yarn", version: "1.22.22",
			exec:     `withExec(["yarn", "install", "--prod"], disableDaggerInDagger: true)`,
			cache:    `withMountedCache("/root/.cache/yarn", cacheVolume("dagger-typescript-yarn"))`,
			manifest: `"package.json", "yarn.lock", ".yarnrc.yml", ".npmrc"`,
		},
		{
			name: "pnpm", runtime: "node", manager: "pnpm", version: "8.15.4",
			exec:     `withExec(["pnpm", "install", "--shamefully-hoist=true", "--prod"], disableDaggerInDagger: true)`,
			cache:    `withMountedCache("/root/.local/share/pnpm/store", cacheVolume("dagger-typescript-pnpm"))`,
			manifest: `"package.json", "pnpm-lock.yaml", "pnpm-workspace.yaml", ".npmrc"`,
			setup:    `withExec(["npm", "install", "-g", "pnpm@8.15.4"], disableDaggerInDagger: true)`,
		},
		{
			name: "bun", runtime: "bun", manager: "bun",
			exec:     `withExec(["bun", "install", "--no-verify", "--omit=dev", "--omit=peer", "--omit=optional"], disableDaggerInDagger: true)`,
			cache:    `withMountedCache("/root/.bun/install/cache", cacheVolume("dagger-typescript-bun"))`,
			manifest: `"package.json", "bun.lock", "bun.lockb", "bunfig.toml", ".npmrc"`,
		},
		{
			name: "deno", runtime: "deno", manager: "deno",
			exec:     `withExec(["deno", "install", "--node-modules-dir=auto"], disableDaggerInDagger: true)`,
			cache:    `withMountedCache("/deno-dir", cacheVolume("dagger-typescript-deno"))`,
			manifest: `"deno.json", "deno.lock"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gen := &TypeScriptGenerator{Config: generator.Config{
				DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
					TypedefJSONPath:       "testdata/typedef_smoke.json",
					Naming:                smokeNaming(),
					ClientVersion:         "v1.0.0-beta.20",
					Runtime:               tc.runtime,
					ModulePath:            ".",
					PackageManager:        tc.manager,
					PackageManagerVersion: tc.version,
				},
			}}

			state, err := gen.GenerateDangEntrypoint(context.Background())
			require.NoError(t, err)
			got := readOverlay(t, state, DefaultDangEntrypointFile)

			require.Contains(t, got, tc.exec)
			require.Contains(t, got, tc.cache)
			// The clients/ tree rides along with the manifest: the module's
			// file: dependencies (clients/dagger and each client package) must be
			// in the install context for the specifiers to resolve. Each file is
			// read keyed by its content, so the install follows the manifest and
			// the clients rather than the module's whole source.
			require.Contains(t, got, "let manifest = ["+tc.manifest+`].filter { name => src.exists(name) }`)
			require.Contains(t, got, `let clients = src.glob("clients/**")`)
			if tc.setup != "" {
				require.Contains(t, got, tc.setup)
			}

			// The install has to sit outside the workspace mount, which would
			// otherwise hide whatever it wrote, and the result reaches the call
			// as the module's node_modules.
			require.Contains(t, got, `withWorkdir("/deps")`)
			require.Contains(t, got, `directory("/deps/node_modules")`)
			require.Contains(t, got, `withMountedDirectory("node_modules", dependencies)`)
		})
	}
}

// TestGenerateDangEntrypointNpmPinMatchingImage covers the usual npm case: the
// SDK resolves a lockfile to the version the base image already ships, so the
// recipe should not spend a layer reinstalling it. Only a pin that disagrees
// with the image earns one.
func TestGenerateDangEntrypointNpmPinMatchingImage(t *testing.T) {
	render := func(t *testing.T, version string) string {
		t.Helper()
		gen := &TypeScriptGenerator{Config: generator.Config{
			DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
				TypedefJSONPath:       "testdata/typedef_smoke.json",
				Naming:                smokeNaming(),
				ClientVersion:         "v1.0.0-beta.20",
				Runtime:               "node",
				PackageManager:        "npm",
				PackageManagerVersion: version,
			},
		}}
		state, err := gen.GenerateDangEntrypoint(context.Background())
		require.NoError(t, err)
		return readOverlay(t, state, DefaultDangEntrypointFile)
	}

	require.NotContains(t, render(t, "11.8.0"), `"npm", "install", "-g", "npm@`)
	require.Contains(t, render(t, "10.9.0"), `withExec(["npm", "install", "-g", "npm@10.9.0"], disableDaggerInDagger: true)`)
}

// TestGenerateDangEntrypointYarnPin covers the yarn pin the node image cannot
// run itself: its yarn 1 aborts for a package.json naming another major instead
// of delegating to corepack, which is bundled in the image but not enabled. So
// a Berry pin earns the setup exec yarn 1 does not, and the install it can
// actually take.
func TestGenerateDangEntrypointYarnPin(t *testing.T) {
	render := func(t *testing.T, version string) string {
		t.Helper()
		gen := &TypeScriptGenerator{Config: generator.Config{
			DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
				TypedefJSONPath:       "testdata/typedef_smoke.json",
				Naming:                smokeNaming(),
				ClientVersion:         "v1.0.0-beta.20",
				Runtime:               "node",
				PackageManager:        "yarn",
				PackageManagerVersion: version,
			},
		}}
		state, err := gen.GenerateDangEntrypoint(context.Background())
		require.NoError(t, err)
		return readOverlay(t, state, DefaultDangEntrypointFile)
	}

	// The image's own yarn, and any other 1.x — which it runs for happily, so
	// nothing is spent on corepack.
	for _, version := range []string{"1.22.22", "1.22.19"} {
		classic := render(t, version)
		require.Contains(t, classic, `withExec(["yarn", "install", "--prod"], disableDaggerInDagger: true)`)
		require.NotContains(t, classic, "corepack")
	}

	berry := render(t, "4.9.1")
	require.Contains(t, berry, `withExec(["corepack", "enable", "yarn"], disableDaggerInDagger: true)`)
	require.Contains(t, berry, `withExec(["corepack", "prepare", "yarn@4.9.1", "--activate"], disableDaggerInDagger: true)`)
	// Berry's default linker writes no node_modules for the call to mount, and
	// it has no --prod to reject the whole install over.
	require.Contains(t, berry, `withEnvVariable("YARN_NODE_LINKER", "node-modules")`)
	require.Contains(t, berry, `withExec(["yarn", "install"], disableDaggerInDagger: true)`)
	require.NotContains(t, berry, `"yarn", "install", "--prod"`)
}

// TestGenerateDangEntrypointImplementsContract pins the shape the dang driver
// requires, all of which it rejects the module for getting wrong: exactly one
// type implementing ModuleEntrypoint, constructible with no arguments, and
// without re-declaring the interface — the driver writes that into the directory
// it loads, so a second declaration collides.
func TestGenerateDangEntrypointImplementsContract(t *testing.T) {
	gen := &TypeScriptGenerator{Config: generator.Config{
		DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
			TypedefJSONPath: "testdata/typedef_smoke.json",
			Naming:          smokeNaming(),
			ClientVersion:   "v1.0.0-beta.20",
			Runtime:         "node",
		},
	}}

	state, err := gen.GenerateDangEntrypoint(context.Background())
	require.NoError(t, err)
	got := readOverlay(t, state, DefaultDangEntrypointFile)

	require.Equal(t, 1, strings.Count(got, "implements ModuleEntrypoint"))
	require.Contains(t, got, "type Entrypoint implements ModuleEntrypoint {")
	require.NotContains(t, got, "interface ModuleEntrypoint")

	// No `let` field: a field, even a defaulted one, becomes a constructor
	// argument, and the driver requires a zero-argument constructor. A `let`
	// that takes arguments or has a body is a member, not a field.
	//
	// Only the type's own members qualify, which is what the two-space indent
	// selects — a `let` deeper than that is a local binding in some member's
	// body and binds nothing on the type.
	for _, line := range strings.Split(got, "\n") {
		if !strings.HasPrefix(line, "  let ") {
			continue
		}
		trimmed := strings.TrimSpace(line)
		require.True(t, strings.Contains(trimmed, "(") || strings.HasSuffix(trimmed, "{"),
			"field %q would become a constructor argument", trimmed)
	}

	// The sources contract: declaring the member is what gets a types and a
	// call with no workspace argument. An engine before beta.18 has neither,
	// and reports the argument as missing — which the header says.
	require.Contains(t, got, "pub sources(workspace: Workspace!): Directory! {")
	require.Contains(t, got, "pub types: [TypeDef!]! {")
	require.Contains(t, got, "pub call(\n    receiverType: String!,")
	require.Contains(t, got, "    callDigest: String,\n  ): JSON! {")
	require.Contains(t, got, "# Needs Dagger v1.0.0-beta.26 or later")
}

// TestGenerateDangEntrypointDeclaresClientVersion pins how the module process
// learns which engine release its bindings are generated for: a variable on the
// container that runs it, beside the call digest, set before the container is
// built and the exec started. The dang.toml beside the program is a separate
// channel: an engine carrying dagger/dagger#14902 takes the entrypoint's view
// from it.
func TestGenerateDangEntrypointDeclaresClientVersion(t *testing.T) {
	gen := &TypeScriptGenerator{Config: generator.Config{
		DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
			TypedefJSONPath: "testdata/typedef_smoke.json",
			Naming:          smokeNaming(),
			ClientVersion:   "v1.0.0-beta.26",
			Runtime:         "node",
			ModulePath:      ".",
		},
	}}

	state, err := gen.GenerateDangEntrypoint(context.Background())
	require.NoError(t, err)
	got := readOverlay(t, state, DefaultDangEntrypointFile)

	require.Contains(t, got, strings.Join([]string{
		`    let installed = runtime`,
		`      .withEnvVariable("DAGGER_MODULE_CALL_DIGEST", callDigest ?? "")`,
		`      .withEnvVariable("DAGGER_CLIENT_VERSION", "v1.0.0-beta.26")`,
		`      .sync`,
	}, "\n"))
	require.Contains(t, got, "    let result = installed\n      .withExec(")
	require.NotContains(t, got, "coreVersion")
}

// TestGenerateDangEntrypointDeclaresInstalledCoreVersion pins the published
// packages' case: the manifest names a range for @dagger.io/core, so the module
// process declares the release the install resolved, not the bundle's.
func TestGenerateDangEntrypointDeclaresInstalledCoreVersion(t *testing.T) {
	for _, runtime := range []string{"node", "bun", "deno"} {
		t.Run(runtime, func(t *testing.T) {
			gen := &TypeScriptGenerator{Config: generator.Config{
				DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
					TypedefJSONPath: "testdata/typedef_smoke.json",
					Naming:          smokeNaming(),
					ClientVersion:   "v1.0.0-beta.26",
					Runtime:         runtime,
					ModulePath:      ".",
					RemoteCoreLib:   true,
				},
			}}

			state, err := gen.GenerateDangEntrypoint(context.Background())
			require.NoError(t, err)
			got := readOverlay(t, state, DefaultDangEntrypointFile)

			require.Contains(t, got, `      .withEnvVariable("DAGGER_CLIENT_VERSION", coreVersion)`)
			require.Contains(t, got, strings.Join([]string{
				`  let coreVersion: String! {`,
				`    "v" + (JSON.decode(dependencies.file("@dagger.io/core/package.json").contents) :: {{version: String!}}).version!`,
				`  }`,
			}, "\n"))
			require.NotContains(t, got, `"v1.0.0-beta.26"`)
		})
	}
}

func TestGenerateDangEntrypoint_RequiresClientVersion(t *testing.T) {
	gen := &TypeScriptGenerator{Config: generator.Config{
		DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
			TypedefJSONPath: "testdata/typedef_smoke.json",
			Naming:          smokeNaming(),
		},
	}}

	_, err := gen.GenerateDangEntrypoint(context.Background())
	require.ErrorContains(t, err, "ClientVersion is required")
}

func TestGenerateDangEntrypoint_RequiresTypedef(t *testing.T) {
	gen := &TypeScriptGenerator{Config: generator.Config{
		DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{},
	}}

	_, err := gen.GenerateDangEntrypoint(context.Background())
	require.ErrorContains(t, err, "TypedefJSONPath is required")
}

// TestGenerateDangEntrypointGuardsGeneratedFiles pins the guard call() runs
// before it builds anything.
//
// The engine's builtin TypeScript runtime has the same check, but under an
// entrypoint nothing runs that runtime — this program builds the container
// itself. Without the guard a gitignored sdk/ surfaces as a module-resolution
// error from inside a container, several layers from the cause.
func TestGenerateDangEntrypointGuardsGeneratedFiles(t *testing.T) {
	for _, tc := range []struct {
		runtime string
		wants   []string
		absent  string
	}{
		{runtime: "node", wants: []string{"package.json", "tsconfig.json"}, absent: "deno.json"},
		{runtime: "bun", wants: []string{"package.json"}, absent: "tsconfig.json"},
		{runtime: "deno", wants: []string{"deno.json"}, absent: "tsconfig.json"},
	} {
		t.Run(tc.runtime, func(t *testing.T) {
			gen := &TypeScriptGenerator{Config: generator.Config{
				DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
					TypedefJSONPath: "testdata/typedef_smoke.json",
					Naming:          smokeNaming(),
					ClientVersion:   "v1.0.0-beta.20",
					ModuleName:      "smoke-mod",
					Runtime:         tc.runtime,
					ModulePath:      ".dagger/modules/smoke",
				},
			}}

			state, err := gen.GenerateDangEntrypoint(context.Background())
			require.NoError(t, err)
			got := readOverlay(t, state, DefaultDangEntrypointFile)

			// Called from call(), never from types(): a module whose generated
			// tree is missing still lists its functions, then fails on the first
			// real call with something that names the file and the fix.
			require.Contains(t, got, "let checked = requireGenerated")
			require.Contains(t, got, "let dir = currentModule.source")

			// Every file the recipe mounts or execs.
			for _, f := range append([]string{
				"entrypoint/__dagger.dispatch.ts", "clients/loader.gen.ts",
				"clients/dagger/index.ts", "clients/dagger/client.gen.ts", "clients/dagger/core.js",
			}, tc.wants...) {
				require.Contains(t, got, `dir.exists("`+f+`")`)
			}
			require.NotContains(t, got, `dir.exists("`+tc.absent+`")`)

			// The workspace's name for the module, not the typedef's pascalized
			// object name.
			require.Contains(t, got, `module \"smoke-mod\" cannot run`)
			require.Contains(t, got, "Run `dagger generate`")
		})
	}
}

// TestGenerateDangEntrypointGuardsFacadeImports pins the guard a scope without
// the facade adds: a module still importing @dagger.io/dagger fails its calls
// naming the files and both ways out, not with the runtime's resolution error.
// A facade scope resolves the import, so it gets no guard.
func TestGenerateDangEntrypointGuardsFacadeImports(t *testing.T) {
	for _, split := range []bool{true, false} {
		gen := &TypeScriptGenerator{Config: generator.Config{
			DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
				TypedefJSONPath:     "testdata/typedef_smoke.json",
				Naming:              smokeNaming(),
				ClientVersion:       "v1.0.0-beta.20",
				ModuleName:          "smoke-mod",
				Runtime:             "node",
				ModulePath:          ".dagger/modules/smoke",
				SplitRuntimeImports: split,
			},
		}}

		state, err := gen.GenerateDangEntrypoint(context.Background())
		require.NoError(t, err)
		got := readOverlay(t, state, DefaultDangEntrypointFile)

		if !split {
			require.NotContains(t, got, "facadeImporters")
			continue
		}
		require.Contains(t, got, "let facadeImporters = dir.search(")
		require.Contains(t, got, `module \"smoke-mod\" cannot run: @dagger.io/dagger`)
		require.Contains(t, got, "Set globalClient = true in the scope's settings")
		require.Contains(t, got, "import dag as core from @dagger.io/core")
	}
}

// TestGenerateDangEntrypointRaisesDispatchErrors pins the entrypoint's half of
// the dispatcher's protocol.
//
// The result comes back in a file, not on stdout, which the function's own
// console.log shares: a function that logged and returned used to fail with
// "JSON.decode: invalid JSON", its logs and the reply run together.
//
// A failed exec's error carries the function's error when the engine read the
// function error file the dispatcher wrote (its functionError extension), and
// is raised unchanged, so the call fails with what the function threw, values
// and all. On an engine without that file, the last marker line of the exec's
// stderr holds the message; with neither, as when the process exited by
// itself, the exec's own error is raised.
func TestGenerateDangEntrypointRaisesDispatchErrors(t *testing.T) {
	gen := &TypeScriptGenerator{Config: generator.Config{
		DangEntrypointConfig: &generator.DangEntrypointGeneratorConfig{
			TypedefJSONPath: "testdata/typedef_smoke.json",
			Naming:          smokeNaming(),
			ClientVersion:   "v1.0.0-beta.20",
			Runtime:         "node",
			ModulePath:      ".",
		},
	}}

	state, err := gen.GenerateDangEntrypoint(context.Background())
	require.NoError(t, err)
	got := readOverlay(t, state, DefaultDangEntrypointFile)

	require.Contains(t, got, strings.Join([]string{
		`    let result = installed`,
		`      .withExec(["node", "--no-deprecation", "--enable-source-maps", "entrypoint/__dagger.dispatch.mjs", "engine-call", "/dagger/result.json"], stdin: request)`,
		`      .file("/dagger/result.json")`,
		`      .contents rescue {`,
		`        err: GraphQLError! => raiseFunctionError(err)`,
		`      }`,
		`    (result :: JSON!)`,
	}, "\n"))
	require.NotContains(t, got, ".stdout")
	require.NotContains(t, got, "DispatchReply")

	require.Contains(t, got, strings.Join([]string{
		`    let reported = ((JSON.decode(err.extensions) :: {{functionError: {{message: String, id: String}}}}).functionError != null) rescue false`,
		`    if (reported) {`,
		`      raise err`,
		`    }`,
	}, "\n"))
	require.Contains(t, got, `    let marker = "::dagger-function-error::"`)
	require.Contains(t, got, `    let stderr = ((JSON.decode(err.extensions) :: {{stderr: String}}).stderr ?? "") rescue ""`)
	require.Contains(t, got, strings.Join([]string{
		`    if (lines.isEmpty) {`,
		`      raise err`,
		`    }`,
		`    raise ((JSON.decode(lines.takeLast(1).join("").trimPrefix(marker)) :: String!) rescue err.message)`,
	}, "\n"))
}
