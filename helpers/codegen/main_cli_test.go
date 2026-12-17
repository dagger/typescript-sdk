package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"codegen/generator/namingtest"
)

// minimalSchema is the smallest introspection response the generators accept:
// a Query type and nothing else. The generators' own behaviour is covered by
// the golden tests; these cases are about the CLI around them.
const minimalSchema = `{
  "__schema": {
    "queryType": {"name": "Query"},
    "types": [{"kind": "OBJECT", "name": "Query", "fields": []}]
  },
  "__schemaVersion": "v0.21.0"
}`

// moduleSchema is a client-facing schema for one module `name`: a Query field
// that returns the module's object, plus the object itself, both carrying the
// sourceMap directive the split keys off. Enough for the client to emit a
// <name>.gen.ts client file.
func moduleSchema(name string) string {
	sm := `"directives": [{"name": "sourceMap", "args": [{"name": "module", "value": "\"` + name + `\""}]}]`
	obj := strings.Title(name)
	return `{
  "__schema": {
    "queryType": {"name": "Query"},
    "types": [
      {"kind": "OBJECT", "name": "Query", "fields": [
        {"name": "` + name + `", "type": {"kind": "NON_NULL", "ofType": {"kind": "OBJECT", "name": "` + obj + `"}}, "args": [], ` + sm + `}
      ]},
      {"kind": "OBJECT", "name": "` + obj + `", "fields": [
        {"name": "id", "type": {"kind": "NON_NULL", "ofType": {"kind": "SCALAR", "name": "` + obj + `ID"}}, "args": []}
      ], ` + sm + `},
      {"kind": "SCALAR", "name": "` + obj + `ID", ` + sm + `}
    ]
  },
  "__schemaVersion": "v0.21.0"
}`
}

// locatedModuleSchema is moduleSchema with the source location the engine
// stamps alongside the module name: the module-relative filename plus the
// browser URL it derives for a Git source.
func locatedModuleSchema(name, url string) string {
	located := `"directives": [{"name": "sourceMap", "args": [` +
		`{"name": "module", "value": "\"` + name + `\""},` +
		`{"name": "filename", "value": "\"src/index.ts\""},` +
		`{"name": "line", "value": "73"},` +
		`{"name": "column", "value": "3"},` +
		`{"name": "url", "value": "\"` + url + `\""}` +
		`]}]`
	bare := `"directives": [{"name": "sourceMap", "args": [{"name": "module", "value": "\"` + name + `\""}]}]`
	return strings.ReplaceAll(moduleSchema(name), bare, located)
}

func writeFile(t *testing.T, dir, name, contents string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))
	return path
}

func TestRunDispatch(t *testing.T) {
	dir := t.TempDir()
	schema := writeFile(t, dir, "schema.json", minimalSchema)

	for _, tc := range []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "no subcommand",
			args:    nil,
			wantErr: "usage: codegen",
		},
		{
			name:    "unknown subcommand",
			args:    []string{"generate-module"},
			wantErr: `unknown command "generate-module"`,
		},
		{
			// Each generator reads the schema from a file; without one there is
			// nothing to generate from, and defaulting to an empty schema would
			// silently emit bindings with no API in them.
			name:    "module without a schema",
			args:    []string{"module", "--module-name", "app"},
			wantErr: "--introspection-json-path is required",
		},
		{
			// The module name decides which types stay in client.gen.ts and
			// which split into per-dependency files, so it cannot be inferred.
			name:    "module without a name",
			args:    []string{"module", "--introspection-json-path", schema},
			wantErr: "--module-name is required",
		},
		{
			// A client is generated per scope, so its inputs — one schema and one
			// bound-module record per target — all arrive through the meta file.
			name:    "client without meta",
			args:    []string{"client"},
			wantErr: "--client-meta-path is required",
		},
		{
			name:    "client meta with no modules",
			args:    []string{"client", "--client-meta-path", writeFile(t, dir, "empty-meta.json", `{"engineVersion":"v0.21.0"}`)},
			wantErr: "client meta json lists no modules",
		},
		{
			name: "client meta with an unservable module kind",
			args: []string{"client", "--client-meta-path", writeFile(t, dir, "bad-kind.json",
				`{"modules":[{"name":"hello","kind":"NOPE","schemaPath":"/absent.json"}]}`)},
			wantErr: `bound module "hello" has unsupported source kind "NOPE"`,
		},
		{
			name:    "library without a schema",
			args:    []string{"library"},
			wantErr: "--introspection-json-path is required",
		},
		{
			// The entrypoint is rendered from the scan of the user's source, not
			// from the schema — it is the one generator with a different input.
			name:    "entrypoint without a typedef",
			args:    []string{"entrypoint"},
			wantErr: "--typedef-json-path is required",
		},
		{
			name:    "schema file that does not exist",
			args:    []string{"library", "--introspection-json-path", filepath.Join(dir, "absent.json")},
			wantErr: "read introspection json",
		},
		{
			name:    "schema file that is not introspection output",
			args:    []string{"library", "--introspection-json-path", writeFile(t, dir, "empty.json", `{}`)},
			wantErr: "introspection json has no __schema",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := run(tc.args)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

// nestIn runs the command under test nested in a session served by engine.
func nestIn(t *testing.T, engine *namingtest.Engine) {
	t.Helper()
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)
	t.Setenv("DAGGER_SESSION_PORT", strings.TrimPrefix(server.URL, "http://127.0.0.1:"))
	t.Setenv("DAGGER_SESSION_TOKEN", "token")
}

// styling is the session the bindings generators style identifiers through.
func styling(t *testing.T) *namingtest.Engine {
	t.Helper()
	engine := &namingtest.Engine{Pascal: namingtest.Styles}
	nestIn(t, engine)
	return engine
}

// TestRunModule covers the module subcommand end to end, including the overlay
// writing the result to disk — the step every generator finishes with and which
// no other test exercises.
func TestRunModule(t *testing.T) {
	styling(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out")

	err := run([]string{
		"module",
		"--introspection-json-path", writeFile(t, dir, "schema.json", minimalSchema),
		"--module-name", "app",
		"--output", out,
	})
	require.NoError(t, err)

	// Flat in the output directory: the caller lays this down as the module's
	// sdk/, so a nested path would land the bindings where nothing looks.
	contents, err := os.ReadFile(filepath.Join(out, "client.gen.ts"))
	require.NoError(t, err)
	require.Contains(t, string(contents), `from "./core.js"`)
}

func TestRunClient(t *testing.T) {
	styling(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	meta := writeFile(t, dir, "meta.json", `{
	  "engineVersion": "v1.0.0-beta.9",
	  "modules": [
	    {
	      "name": "app",
	      "kind": "DIR_SOURCE",
	      "path": ".dagger/modules/app",
	      "schemaPath": "`+writeFile(t, dir, "schema.json", moduleSchema("app"))+`"
	    }
	  ]
	}`)

	err := run([]string{
		"client",
		"--client-meta-path", meta,
		"--output", out,
	})
	require.NoError(t, err)

	// A standalone client renders the same shape as a module: a core client.gen.ts
	// backed by the vendored library, plus a flat per-module client that serves
	// its own module on use.
	core, err := os.ReadFile(filepath.Join(out, "client.gen.ts"))
	require.NoError(t, err)
	require.Contains(t, string(core), `from "./core.js"`)
	require.NoFileExists(t, filepath.Join(out, "dagger.gen.ts"))

	client, err := os.ReadFile(filepath.Join(out, "app.gen.ts"))
	require.NoError(t, err)
	require.Contains(t, string(client), `from "@dagger.io/dagger"`)
	require.Contains(t, string(client), "withServe({ key: \"app\"")

	// Without the facade a client names the packages it needs, which is what
	// lets a scope leave clients/dagger out.
	split := filepath.Join(dir, "split")
	require.NoError(t, run([]string{
		"client",
		"--client-meta-path", meta,
		"--output", split,
		"--split-clients",
	}))
	client, err = os.ReadFile(filepath.Join(split, "app.gen.ts"))
	require.NoError(t, err)
	require.Contains(t, string(client), `from "@dagger.io/session"`)
	require.Contains(t, string(client), `from "@dagger.io/core"`)
	require.NotContains(t, string(client), `@dagger.io/dagger`)
}

// TestRunClientServesEveryTarget covers a scope with several modules: one shared
// core file, and each module rendered as its own client serving its own source.
func TestRunClientServesEveryTarget(t *testing.T) {
	engine := styling(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	meta := writeFile(t, dir, "meta.json", `{
	  "engineVersion": "v1.0.0-beta.9",
	  "modules": [
	    {
	      "name": "app",
	      "kind": "DIR_SOURCE",
	      "path": ".dagger/modules/app",
	      "schemaPath": "`+writeFile(t, dir, "app.json", moduleSchema("app"))+`"
	    },
	    {
	      "name": "payments",
	      "kind": "GIT_SOURCE",
	      "ref": "github.com/acme/payments@main",
	      "pin": "deadbeef",
	      "schemaPath": "`+writeFile(t, dir, "payments.json", moduleSchema("payments"))+`"
	    }
	  ]
	}`)

	err := run([]string{
		"client",
		"--client-meta-path", meta,
		"--output", out,
	})
	require.NoError(t, err)

	// One shared core file, no per-target duplication.
	require.FileExists(t, filepath.Join(out, "client.gen.ts"))

	// Each module serves its own source: the local one by workspace path, the git
	// one by ref+pin.
	app, err := os.ReadFile(filepath.Join(out, "app.gen.ts"))
	require.NoError(t, err)
	require.Contains(t, string(app), `await __dag.serveModule("/.dagger/modules/app")`)

	payments, err := os.ReadFile(filepath.Join(out, "payments.gen.ts"))
	require.NoError(t, err)
	require.Contains(t, string(payments), `await __dag.serveModule("github.com/acme/payments@main", { refPin: "deadbeef" })`)

	// The identifiers are styled over the session, in one query.
	require.Equal(t, 1, engine.Queries())

	// Outside a session there is no engine to style them, and generation says
	// so.
	t.Setenv("DAGGER_SESSION_PORT", "")
	require.ErrorContains(t, run([]string{
		"client",
		"--client-meta-path", meta,
		"--output", out,
	}), "no Dagger session")
}

// TestRunClientDropsWorkspaceSourceMapURLs covers a workspace loaded by address,
// which is how Dagger Cloud runs checks: the engine loads the workspace's own
// modules as Git sources and stamps their source maps with URLs carrying the
// commit under generation, so emitting one would make every generated file
// differ from the same tree generated on disk and no committed output could
// match. A module from another repository keeps its URL — that one is pinned to
// the dependency's own version, which does not move per commit — including a
// repository whose name merely extends the workspace's.
func TestRunClientDropsWorkspaceSourceMapURLs(t *testing.T) {
	const commit = "d5fd9309bc53fe1f580a1faffacd73ef3d8c27e4"
	styling(t)

	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	meta := writeFile(t, dir, "meta.json", `{
	  "modules": [
	    {
	      "name": "app",
	      "kind": "LOCAL_SOURCE",
	      "path": ".",
	      "schemaPath": "`+writeFile(t, dir, "app.json",
		locatedModuleSchema("app", "https://github.com/acme/app/tree/"+commit+"/src/index.ts#L73"))+`"
	    },
	    {
	      "name": "payments",
	      "kind": "GIT_SOURCE",
	      "ref": "github.com/acme/payments@main",
	      "pin": "deadbeef",
	      "schemaPath": "`+writeFile(t, dir, "payments.json",
		locatedModuleSchema("payments", "https://github.com/acme/payments/tree/deadbeef/src/index.ts#L73"))+`"
	    },
	    {
	      "name": "docs",
	      "kind": "GIT_SOURCE",
	      "ref": "github.com/acme/app-docs@main",
	      "pin": "cafebabe",
	      "schemaPath": "`+writeFile(t, dir, "docs.json",
		locatedModuleSchema("docs", "https://github.com/acme/app-docs/tree/cafebabe/src/index.ts#L73"))+`"
	    }
	  ]
	}`)

	err := run([]string{
		"client",
		"--client-meta-path", meta,
		"--output", out,
		"--workspace-repo-url", "https://github.com/acme/app",
	})
	require.NoError(t, err)

	app, err := os.ReadFile(filepath.Join(out, "app.gen.ts"))
	require.NoError(t, err)
	require.Contains(t, string(app), "src/index.ts:73:3")
	require.NotContains(t, string(app), commit)

	payments, err := os.ReadFile(filepath.Join(out, "payments.gen.ts"))
	require.NoError(t, err)
	require.Contains(t, string(payments), "https://github.com/acme/payments/tree/deadbeef/src/index.ts#L73")

	docs, err := os.ReadFile(filepath.Join(out, "docs.gen.ts"))
	require.NoError(t, err)
	require.Contains(t, string(docs), "https://github.com/acme/app-docs/tree/cafebabe/src/index.ts#L73")
}

// TestRunClientRejectsUnservableModule guards the fail-closed check: a kind with
// no serve path would produce a client that builds and then cannot reach its
// module at runtime.
func TestRunClientRejectsUnservableModule(t *testing.T) {
	dir := t.TempDir()
	meta := writeFile(t, dir, "meta.json", `{"modules": [{"name": "app", "kind": "WAT"}]}`)

	err := run([]string{
		"client",
		"--client-meta-path", meta,
		"--output", filepath.Join(dir, "out"),
	})
	require.ErrorContains(t, err, `unsupported source kind "WAT"`)
}

func TestRunLibrary(t *testing.T) {
	styling(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out")

	err := run([]string{
		"library",
		"--introspection-json-path", writeFile(t, dir, "schema.json", minimalSchema),
		"--output", out,
	})
	require.NoError(t, err)

	// The same text a module ships: the library's own copy reaches the runtime
	// through a ./core.js re-export of its own.
	contents, err := os.ReadFile(filepath.Join(out, "client.gen.ts"))
	require.NoError(t, err)
	require.Contains(t, string(contents), `from "./core.js"`)
}

func TestModuleNamingNeedsSession(t *testing.T) {
	t.Setenv("DAGGER_SESSION_PORT", "")
	t.Setenv("DAGGER_SESSION_TOKEN", "")
	_, err := moduleNaming("v1.0.0-beta.25", "alias", "original")
	require.ErrorContains(t, err, "DAGGER_SESSION_PORT")
}

func TestRunEntrypoint(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")

	typedef, err := json.Marshal(map[string]any{
		"name": "App",
		"objects": map[string]any{
			"App": map[string]any{
				"name":       "App",
				"kind":       "class",
				"isExported": true,
				"location":   map[string]any{"filepath": "src/index.ts", "line": 3, "column": 14},
				"methods": map[string]any{
					"hello": map[string]any{
						"name":       "hello",
						"returnType": map[string]any{"kind": "STRING_KIND"},
					},
				},
			},
		},
	})
	require.NoError(t, err)

	// Neither renderer loads a source ID. The fake rejects node(id), and
	// requires the exact naming version and both module names on each query.
	for _, version := range []string{"v1.0.0-beta.25", "v1.0.0-beta.26"} {
		for _, command := range []string{"entrypoint", "dang-entrypoint"} {
			t.Run(command+"/"+version, func(t *testing.T) {
				engine := &namingtest.Engine{Version: version, Name: "alias", OriginalName: "app", MainObject: "App"}
				nestIn(t, engine)
				args := []string{
					command,
					"--typedef-json-path", writeFile(t, dir, "typedef.json", string(typedef)),
					"--output", out,
				}
				if command == "dang-entrypoint" {
					// Core's version is deliberately different from naming's.
					args = append(args, "--client-version", "v1.0.0-beta.20")
				} else {
					args = append(args, "--module-root", "/work")
				}
				flags := []string{"--naming-version", version, "--module-name", "alias", "--module-original-name", "app"}
				for i := 0; i < len(flags); i += 2 {
					missing := append([]string{}, args...)
					missing = append(missing, flags[:i]...)
					missing = append(missing, flags[i+2:]...)
					require.ErrorContains(t, run(missing), flags[i]+" is required")
				}
				require.Equal(t, 0, engine.Queries())
				require.NoError(t, run(append(args, flags...)))
				require.Equal(t, 1, engine.Queries())
				if command == "entrypoint" {
					contents, err := os.ReadFile(filepath.Join(out, "__dagger.entrypoint.ts"))
					require.NoError(t, err)
					require.Contains(t, string(contents), `import { App } from "./src/index"`)
					require.Contains(t, string(contents), `case "hello":`)
				} else {
					contents, err := os.ReadFile(filepath.Join(out, "entrypoint/main.dang"))
					require.NoError(t, err)
					require.Contains(t, string(contents), ".withConstructor(")
				}
			})
		}
	}
}
