package main

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestUpdatePackageJSON(t *testing.T) {
	type testCase struct {
		name        string
		packageJSON string
		entrypoint  bool
		expected    string
	}

	for _, tc := range []testCase{
		{
			name:        "empty package.json",
			packageJSON: `{}`,
			expected:    `{"type": "module", "dependencies": {"typescript": "5.9.3"}, "devDependencies": {"@types/node": "^24"}}`,
		},
		{
			// The runtime mounts its prebuilt compiler only when the pin matches
			// its default, so a module that chose its own version keeps it and
			// accepts the install rather than being silently retargeted.
			name: "a user's own typescript pin is preserved",
			packageJSON: `{
  "type": "module",
  "dependencies": {
    "typescript": "5.4.0"
  }
}`,
			expected: `{
  "type": "module",
  "dependencies": {
    "typescript": "5.4.0"
  },
  "devDependencies": {
    "@types/node": "^24"
  }
}`,
		},
		{
			// devDependencies is where a compiler normally goes. Adding
			// dependencies.typescript beside it would leave two declarations of the
			// same package, and npm resolves that to the runtime one — overriding
			// the version the module chose.
			name: "a user's own typescript devDependency is preserved",
			packageJSON: `{
  "type": "module",
  "devDependencies": {
    "typescript": "5.4.0"
  }
}`,
			expected: `{
  "type": "module",
  "devDependencies": {
    "typescript": "5.4.0",
    "@types/node": "^24"
  }
}`,
		},
		{
			// `bun init` declares the compiler as a peer dependency. The same
			// two-declarations problem as devDependencies, in the third section.
			name: "a user's own typescript peerDependency is preserved",
			packageJSON: `{
  "type": "module",
  "peerDependencies": {
    "typescript": "^5"
  }
}`,
			expected: `{
  "type": "module",
  "peerDependencies": {
    "typescript": "^5"
  },
  "devDependencies": {
    "@types/node": "^24"
  }
}`,
		},
		{
			name: "package.json with local dagger dependency is stripped",
			packageJSON: `{
  "type": "module",
  "dependencies": {
    "typescript": "5.9.3",
    "@dagger.io/dagger": "./sdk/index.ts"
  }
}`,
			expected: `{
  "type": "module",
  "dependencies": {
    "typescript": "5.9.3"
  },
  "devDependencies": {
    "@types/node": "^24"
  }
}`,
		},
		{
			name: "package.json with local dagger dev dependency is stripped",
			packageJSON: `{
  "type": "module",
  "dependencies": {
    "typescript": "5.9.3"
  },
  "devDependencies": {
    "@dagger.io/dagger": "./sdk"
  }
}`,
			expected: `{
  "type": "module",
  "dependencies": {
    "typescript": "5.9.3"
  },
  "devDependencies": {"@types/node": "^24"}
}`,
		},
		{
			// A module moving off the entrypoint layout arrives with its clients
			// linked as file: deps on packages this layout removes; a client the
			// user installed from elsewhere is theirs and stays.
			name: "entrypoint layout client links are stripped, outside installs kept",
			packageJSON: `{
  "type": "module",
  "dependencies": {
    "typescript": "5.9.3",
    "@dagger.io/dagger": "file:./clients/dagger",
    "@dagger.io/api": "file:./clients/api",
    "@dagger.io/billing": "file:clients/billing",
    "@dagger.io/shared": "file:../shared/clients/shared",
    "@dagger.io/published": "^1.0.0"
  }
}`,
			expected: `{
  "type": "module",
  "dependencies": {
    "typescript": "5.9.3",
    "@dagger.io/shared": "file:../shared/clients/shared",
    "@dagger.io/published": "^1.0.0"
  },
  "devDependencies": {
    "@types/node": "^24"
  }
}`,
		},
		{
			name: "package.json with comments has comments stripped",
			packageJSON: `{
  // Environment setup & latest features
  "type": "module",
  "dependencies": {
    // TypeScript
    "typescript": "5.9.3"
  }
} `,
			expected: `{
  "type": "module",
  "dependencies": {
    "typescript": "5.9.3"
  },
  "devDependencies": {
    "@types/node": "^24"
  }
}`,
		},
		{
			name: "user scripts and metadata are preserved",
			packageJSON: `{
  "name": "user-pkg",
  "version": "1.2.3",
  "scripts": {
    "build": "tsc"
  }
}`,
			expected: `{
  "name": "user-pkg",
  "version": "1.2.3",
  "scripts": {
    "build": "tsc"
  },
  "type": "module",
  "dependencies": {
    "typescript": "5.9.3"
  },
  "devDependencies": {
    "@types/node": "^24"
  }
}`,
		},
		{
			name:        "type=module already set still gains the typescript pin",
			packageJSON: `{"type": "module"}`,
			expected:    `{"type": "module", "dependencies": {"typescript": "5.9.3"}, "devDependencies": {"@types/node": "^24"}}`,
		},
		{
			// The generated dispatcher reads `process` and `Buffer`, so the Node
			// types are the module's to have — but the version is the user's.
			name:        "a user's own @types/node version is preserved",
			packageJSON: `{"type": "module", "devDependencies": {"@types/node": "20.1.0"}}`,
			expected:    `{"type": "module", "dependencies": {"typescript": "5.9.3"}, "devDependencies": {"@types/node": "20.1.0"}}`,
		},
		{
			// Init seeds an entrypoint module through here, so it has to write the
			// entrypoint's pin: shared-deps keeps whatever it finds. The empty
			// dependencies is the place shared-deps fills right after.
			name:        "an entrypoint module gets the entrypoint's typescript as a devDependency",
			packageJSON: `{}`,
			entrypoint:  true,
			expected:    `{"type": "module", "dependencies": {}, "devDependencies": {"typescript": "7.1.2", "@types/node": "^24"}}`,
		},
		{
			name:        "an entrypoint module keeps the typescript it declares",
			packageJSON: `{"dependencies": {"typescript": "5.9.3"}}`,
			entrypoint:  true,
			expected:    `{"type": "module", "dependencies": {"typescript": "5.9.3"}, "devDependencies": {"@types/node": "^24"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			res, err := updatePackageJSON(removeJSONComments(tc.packageJSON), tc.entrypoint)
			require.NoError(t, err)
			require.JSONEq(t, tc.expected, res)
		})
	}
}

func TestUpdateTSConfig(t *testing.T) {
	type testCase struct {
		name            string
		tsConfig        string
		coreDir         string
		clientsDir      string
		modules         []string
		typescriptMajor int
		expected        string
	}

	for _, tc := range []testCase{
		{
			name:     "empty tsconfig",
			tsConfig: `{}`,
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "experimentalDecorators": true,
    "paths": {
      "@dagger.io/dagger": ["./sdk/index.ts"],
      "@dagger.io/dagger/telemetry": ["./sdk/telemetry.ts"]
    }
  }
}`,
		},
		{
			name: "tsconfig with dagger paths already set is idempotent",
			tsConfig: `{
  "compilerOptions": {
    "paths": {
      "@dagger.io/dagger": ["./sdk/index.ts"],
      "@dagger.io/dagger/telemetry": ["./sdk/telemetry.ts"]
    }
  }
}`,
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "experimentalDecorators": true,
    "paths": {
      "@dagger.io/dagger": ["./sdk/index.ts"],
      "@dagger.io/dagger/telemetry": ["./sdk/telemetry.ts"]
    }
  }
}`,
		},
		{
			name: "tsconfig with user paths preserves them",
			tsConfig: `{
  "compilerOptions": {
    "target": "ES2020",
    "strict": true,
    "paths": {
      "@user/lib": ["./src/lib.ts"]
    }
  },
  "include": ["src/**/*"]
}`,
			expected: `{
  "compilerOptions": {
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "target": "ES2020",
    "strict": true,
    "experimentalDecorators": true,
    "paths": {
      "@user/lib": ["./src/lib.ts"],
      "@dagger.io/dagger": ["./sdk/index.ts"],
      "@dagger.io/dagger/telemetry": ["./sdk/telemetry.ts"]
    }
  },
  "include": ["src/**/*"]
}`,
		},
		{
			name:     "a core dir points the dagger aliases at the shared core",
			tsConfig: `{}`,
			coreDir:  "../../.dagger/core/typescript",
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "experimentalDecorators": true,
    "paths": {
      "@dagger.io/dagger": ["../../.dagger/core/typescript/index.ts"],
      "@dagger.io/dagger/telemetry": ["../../.dagger/core/typescript/telemetry.ts"]
    }
  }
}`,
		},
		{
			name:     "the no-lib-alias sentinel writes no dagger path alias and removes an old one",
			tsConfig: `{"compilerOptions":{"paths":{"@dagger.io/dagger":["../../.dagger/core/typescript/index.ts"],"@dagger.io/dagger/telemetry":["../../.dagger/core/typescript/telemetry.ts"]}}}`,
			coreDir:  "-",
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "experimentalDecorators": true
  }
}`,
		},
		{
			name:     "the no-lib-alias sentinel keeps the user's own paths",
			tsConfig: `{"compilerOptions":{"paths":{"@user/lib":["./src/lib.ts"],"@dagger.io/dagger":["../../.dagger/core/typescript/index.ts"]}}}`,
			coreDir:  "-",
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "experimentalDecorators": true,
    "paths": {"@user/lib": ["./src/lib.ts"]}
  }
}`,
		},
		{
			name:       "tsconfig with modules adds one alias per module client",
			tsConfig:   `{}`,
			clientsDir: "clients",
			modules:    []string{"my-dep", "app"},
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "experimentalDecorators": true,
    "paths": {
      "@dagger.io/dagger": ["./sdk/index.ts"],
      "@dagger.io/dagger/telemetry": ["./sdk/telemetry.ts"],
      "@dagger.io/my-dep": ["./clients/my-dep.gen.ts"],
      "@dagger.io/app": ["./clients/app.gen.ts"]
    }
  }
}`,
		},
		{
			name: "tsconfig drops aliases for modules that left, keeps user paths and telemetry",
			tsConfig: `{
  "compilerOptions": {
    "paths": {
      "@user/lib": ["./src/lib.ts"],
      "@dagger.io/dagger": ["./sdk/index.ts"],
      "@dagger.io/dagger/telemetry": ["./sdk/telemetry.ts"],
      "@dagger.io/gone": ["./clients/gone.gen.ts"],
      "@dagger.io/kept": ["./clients/kept.gen.ts"]
    }
  }
}`,
			clientsDir: "clients",
			modules:    []string{"kept"},
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "experimentalDecorators": true,
    "paths": {
      "@user/lib": ["./src/lib.ts"],
      "@dagger.io/dagger": ["./sdk/index.ts"],
      "@dagger.io/dagger/telemetry": ["./sdk/telemetry.ts"],
      "@dagger.io/kept": ["./clients/kept.gen.ts"]
    }
  }
}`,
		},
		{
			name: "tsconfig with comments has comments stripped",
			tsConfig: `{
  // Compiler settings
  "compilerOptions": {
    "target": "ES2020" // language target
  }
}`,
			expected: `{
  "compilerOptions": {
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "target": "ES2020",
    "experimentalDecorators": true,
    "paths": {
      "@dagger.io/dagger": ["./sdk/index.ts"],
      "@dagger.io/dagger/telemetry": ["./sdk/telemetry.ts"]
    }
  }
}`,
		},
		{
			// The two constrain each other — "bundler" beside "Node16" is TS5095 —
			// so a module that chose one keeps its own pair rather than having
			// half of ours written into it.
			name:     "a user's own module setting is not given a resolution",
			tsConfig: `{"compilerOptions":{"module":"Node16"}}`,
			coreDir:  "-",
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "module": "Node16",
    "experimentalDecorators": true
  }
}`,
		},
		{
			name:     "a user's own moduleResolution is not given a module",
			tsConfig: `{"compilerOptions":{"moduleResolution":"NodeNext"}}`,
			coreDir:  "-",
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "moduleResolution": "NodeNext",
    "experimentalDecorators": true
  }
}`,
		},
		{
			// TypeScript 6 loads no @types package unless named, and the
			// dispatcher reads `process`.
			name:            "a module on TypeScript 6 or later names the node types",
			tsConfig:        `{}`,
			coreDir:         "-",
			typescriptMajor: 6,
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "experimentalDecorators": true,
    "types": ["node"]
  }
}`,
		},
		{
			name:            "the user's own types are kept beside node",
			tsConfig:        `{"compilerOptions":{"types":["mocha"]}}`,
			coreDir:         "-",
			typescriptMajor: 7,
			expected: `{
  "compilerOptions": {
    "types": ["mocha", "node"],
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "experimentalDecorators": true
  }
}`,
		},
		{
			name:            "node is not named twice",
			tsConfig:        `{"compilerOptions":{"types":["node"]}}`,
			coreDir:         "-",
			typescriptMajor: 7,
			expected: `{
  "compilerOptions": {
    "types": ["node"],
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "experimentalDecorators": true
  }
}`,
		},
		{
			// Naming `types` on 5.x stops it loading every other @types package,
			// so a module that has not declared a newer compiler is left alone.
			name:     "a module on TypeScript 5 gets no types",
			tsConfig: `{"compilerOptions":{"moduleResolution":"Node"}}`,
			coreDir:  "-",
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "moduleResolution": "Node",
    "experimentalDecorators": true
  }
}`,
		},
		{
			// The 0.x template's tsconfig: TypeScript 7 rejects "Node" outright
			// (TS5108), so it is the one user value replaced.
			name: "a module declaring TypeScript 7 moves off the removed node10 resolver",
			tsConfig: `{
  "compilerOptions": {
    "target": "ES2022",
    "moduleResolution": "Node",
    "experimentalDecorators": true,
    "strict": true,
    "skipLibCheck": true
  }
}`,
			coreDir:         "-",
			typescriptMajor: 7,
			expected: `{
  "compilerOptions": {
    "target": "ES2022",
    "moduleResolution": "Bundler",
    "experimentalDecorators": true,
    "strict": true,
    "skipLibCheck": true,
    "types": ["node"],
    "module": "ESNext"
  }
}`,
		},
		{
			name:            "classic resolution goes the same way, whatever its case",
			tsConfig:        `{"compilerOptions":{"module":"CommonJS","moduleResolution":"classic"}}`,
			coreDir:         "-",
			typescriptMajor: 7,
			expected: `{
  "compilerOptions": {
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "target": "ES2022",
    "experimentalDecorators": true,
    "types": ["node"]
  }
}`,
		},
		{
			// Deprecated but still working under 6, and Bundler would start
			// enforcing the exports maps node10 ignores.
			name:            "a module on TypeScript 6 keeps the node10 resolver",
			tsConfig:        `{"compilerOptions":{"moduleResolution":"node10"}}`,
			coreDir:         "-",
			typescriptMajor: 6,
			expected: `{
  "compilerOptions": {
    "moduleResolution": "node10",
    "target": "ES2022",
    "experimentalDecorators": true,
    "types": ["node"]
  }
}`,
		},
		{
			name:            "a resolver TypeScript 7 still has is the user's",
			tsConfig:        `{"compilerOptions":{"module":"NodeNext","moduleResolution":"NodeNext"}}`,
			coreDir:         "-",
			typescriptMajor: 7,
			expected: `{
  "compilerOptions": {
    "module": "NodeNext",
    "moduleResolution": "NodeNext",
    "target": "ES2022",
    "experimentalDecorators": true,
    "types": ["node"]
  }
}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			res, err := updateTSConfig(removeJSONComments(tc.tsConfig), tc.coreDir, tc.clientsDir, tc.modules, tc.typescriptMajor)
			require.NoError(t, err)
			require.JSONEq(t, tc.expected, res)
		})
	}
}

func TestDeclaredTypeScriptMajor(t *testing.T) {
	for _, tc := range []struct {
		packageJSON string
		want        int
	}{
		{`{}`, 0},
		{`{"dependencies":{"typescript":"5.9.3"}}`, 5},
		{`{"devDependencies":{"typescript":"^7.1.2"}}`, 7},
		{`{"peerDependencies":{"typescript":"~6.0.0"}}`, 6},
		{`{"devDependencies":{"typescript":">= 7"}}`, 7},
		{`{"devDependencies":{"typescript":"npm:typescript@7.1.2"}}`, 7},
		{`{"devDependencies":{"typescript":"10.0.0"}}`, 10},
		// npm installs the dependencies one when both are declared.
		{`{"dependencies":{"typescript":"5.9.3"},"devDependencies":{"typescript":"7.1.2"}}`, 5},
		{`{"devDependencies":{"typescript":"latest"}}`, 0},
		{`{"devDependencies":{"typescript":"workspace:^7"}}`, 0},
	} {
		require.Equal(t, tc.want, declaredTypeScriptMajor(tc.packageJSON), tc.packageJSON)
	}
}

// TestRunTSConfigReadsTheWrittenPackageJSON covers the one coupling between
// subcommands: tsconfig reads the TypeScript version from the package.json the
// step before it wrote beside its output, and --entrypoint is a flag rather
// than a position.
func TestRunTSConfigReadsTheWrittenPackageJSON(t *testing.T) {
	dir := t.TempDir()
	out := dir + "/out"
	require.NoError(t, os.Mkdir(out, 0o755))

	require.NoError(t, run([]string{"shared-deps", dir + "/missing.json", out + "/package.json", "--entrypoint", "-"}))
	packageJSON, err := os.ReadFile(out + "/package.json")
	require.NoError(t, err)
	require.Equal(t, "7.1.2", gjson.GetBytes(packageJSON, "devDependencies.typescript").String())

	require.NoError(t, run([]string{"tsconfig", dir + "/missing.json", out + "/tsconfig.json", "-", "clients"}))
	tsConfig, err := os.ReadFile(out + "/tsconfig.json")
	require.NoError(t, err)
	require.Equal(t, `["node"]`, gjson.GetBytes(tsConfig, "compilerOptions.types").Raw)
}

func TestUpdateDenoConfig(t *testing.T) {
	type testCase struct {
		name       string
		denoConfig string
		coreDir    string
		clientsDir string
		modules    []string
		expected   string
	}

	moduleCase := testCase{
		name: "deno.json with modules adds and prunes import-map aliases",
		denoConfig: `{
  "imports": {
    "@dagger.io/gone": "./clients/gone.gen.ts"
  }
}`,
		clientsDir: "clients",
		modules:    []string{"kept"},
		expected: `{
  "imports": {
    "typescript": "npm:typescript@5.9.3",
    "@dagger.io/dagger": "./sdk/index.ts",
    "@dagger.io/dagger/telemetry": "./sdk/telemetry.ts",
    "@dagger.io/kept": "./clients/kept.gen.ts"
  },
  "nodeModulesDir": "auto",
  "compilerOptions": {
    "experimentalDecorators": true
  },
  "unstable": [
    "bare-node-builtins",
    "sloppy-imports",
    "node-globals",
    "byonm"
  ]
}`,
	}

	for _, tc := range append([]testCase{moduleCase}, []testCase{
		{
			name:       "empty deno.json",
			denoConfig: `{}`,
			expected: `{
  "imports": {
    "typescript": "npm:typescript@5.9.3",
    "@dagger.io/dagger": "./sdk/index.ts",
    "@dagger.io/dagger/telemetry": "./sdk/telemetry.ts"
  },
  "nodeModulesDir": "auto",
  "compilerOptions": {
    "experimentalDecorators": true
  },
  "unstable": [
    "bare-node-builtins",
    "sloppy-imports",
    "node-globals",
    "byonm"
  ]
}`,
		},
		{
			name: "deno.json with dagger imports already set is idempotent",
			denoConfig: `{
  "imports": {
    "typescript": "npm:typescript@5.9.3",
    "@dagger.io/dagger": "./sdk/index.ts",
    "@dagger.io/dagger/telemetry": "./sdk/telemetry.ts"
  },
  "nodeModulesDir": "auto",
  "compilerOptions": {
    "experimentalDecorators": true
  },
  "unstable": [
    "bare-node-builtins",
    "sloppy-imports",
    "node-globals",
    "byonm"
  ]
}`,
			expected: `{
  "imports": {
    "typescript": "npm:typescript@5.9.3",
    "@dagger.io/dagger": "./sdk/index.ts",
    "@dagger.io/dagger/telemetry": "./sdk/telemetry.ts"
  },
  "nodeModulesDir": "auto",
  "compilerOptions": {
    "experimentalDecorators": true
  },
  "unstable": [
    "bare-node-builtins",
    "sloppy-imports",
    "node-globals",
    "byonm"
  ]
}`,
		},
		{
			name: "deno.json with partial unstable flags appends missing",
			denoConfig: `{
  "unstable": ["bare-node-builtins", "kv"]
}`,
			expected: `{
  "imports": {
    "typescript": "npm:typescript@5.9.3",
    "@dagger.io/dagger": "./sdk/index.ts",
    "@dagger.io/dagger/telemetry": "./sdk/telemetry.ts"
  },
  "nodeModulesDir": "auto",
  "compilerOptions": {
    "experimentalDecorators": true
  },
  "unstable": [
    "bare-node-builtins",
    "kv",
    "sloppy-imports",
    "node-globals",
    "byonm"
  ]
}`,
		},
		{
			// Deno has no node_modules to fall back on, so the compiler has to be
			// declared here — but a user who picked a version keeps it.
			name: "a user's own typescript import is preserved",
			denoConfig: `{
  "imports": {
    "typescript": "npm:typescript@5.4.0"
  }
}`,
			expected: `{
  "imports": {
    "typescript": "npm:typescript@5.4.0",
    "@dagger.io/dagger": "./sdk/index.ts",
    "@dagger.io/dagger/telemetry": "./sdk/telemetry.ts"
  },
  "nodeModulesDir": "auto",
  "compilerOptions": {
    "experimentalDecorators": true
  },
  "unstable": [
    "bare-node-builtins",
    "sloppy-imports",
    "node-globals",
    "byonm"
  ]
}`,
		},
		{
			name: "deno.json with user imports preserves them",
			denoConfig: `{
  "tasks": {
    "dev": "deno run main.ts"
  },
  "imports": {
    "@user/lib": "./src/lib.ts"
  }
}`,
			expected: `{
  "tasks": {
    "dev": "deno run main.ts"
  },
  "imports": {
    "typescript": "npm:typescript@5.9.3",
    "@user/lib": "./src/lib.ts",
    "@dagger.io/dagger": "./sdk/index.ts",
    "@dagger.io/dagger/telemetry": "./sdk/telemetry.ts"
  },
  "nodeModulesDir": "auto",
  "compilerOptions": {
    "experimentalDecorators": true
  },
  "unstable": [
    "bare-node-builtins",
    "sloppy-imports",
    "node-globals",
    "byonm"
  ]
}`,
		},
		{
			name: "deno.json with comments has comments stripped",
			denoConfig: `{
  // Environment
  "url": "https://foo/bar/baz.html" // A URL
}`,
			expected: `{
  "url": "https://foo/bar/baz.html",
  "imports": {
    "typescript": "npm:typescript@5.9.3",
    "@dagger.io/dagger": "./sdk/index.ts",
    "@dagger.io/dagger/telemetry": "./sdk/telemetry.ts"
  },
  "nodeModulesDir": "auto",
  "compilerOptions": {
    "experimentalDecorators": true
  },
  "unstable": [
    "bare-node-builtins",
    "sloppy-imports",
    "node-globals",
    "byonm"
  ]
}`,
		},
	}...) {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			res, err := updateDenoConfig(removeJSONComments(tc.denoConfig), tc.coreDir, tc.clientsDir, tc.modules, nil)
			require.NoError(t, err)
			require.JSONEq(t, tc.expected, res)
		})
	}
}

func TestReadInput(t *testing.T) {
	t.Parallel()

	t.Run("missing file returns empty object", func(t *testing.T) {
		t.Parallel()

		got, err := readInput(t.TempDir() + "/does-not-exist.json")
		require.NoError(t, err)
		require.JSONEq(t, `{}`, got)
	})

	t.Run("empty file returns empty object", func(t *testing.T) {
		t.Parallel()

		path := t.TempDir() + "/empty.json"
		require.NoError(t, os.WriteFile(path, []byte(""), 0o644))

		got, err := readInput(path)
		require.NoError(t, err)
		require.JSONEq(t, `{}`, got)
	})

	t.Run("whitespace-only file returns empty object", func(t *testing.T) {
		t.Parallel()

		path := t.TempDir() + "/blank.json"
		require.NoError(t, os.WriteFile(path, []byte("   \n\t  "), 0o644))

		got, err := readInput(path)
		require.NoError(t, err)
		require.JSONEq(t, `{}`, got)
	})

	t.Run("existing file is returned with comments stripped", func(t *testing.T) {
		t.Parallel()

		path := t.TempDir() + "/with-comments.json"
		require.NoError(t, os.WriteFile(path, []byte(`{
  // a comment
  "name": "demo"
}`), 0o644))

		got, err := readInput(path)
		require.NoError(t, err)
		require.JSONEq(t, `{"name": "demo"}`, got)
	})
}

func TestUpdateSharedDeps(t *testing.T) {
	type testCase struct {
		name        string
		packageJSON string
		coreRel     string
		clients     []string
		entrypoint  bool
		expected    string
	}

	for _, tc := range []testCase{
		{
			name:        "module with no clients depends only on the vendored core",
			packageJSON: `{}`,
			coreRel:     "../../.dagger/core/typescript",
			clients:     nil,
			expected:    `{"type":"module","dependencies":{"@dagger.io/dagger":"file:../../.dagger/core/typescript","typescript":"5.9.3"}, "devDependencies": {"@types/node": "^24"}}`,
		},
		{
			name:        "one declared client is a file: dep beside core",
			packageJSON: `{}`,
			coreRel:     "../../.dagger/core/typescript",
			clients:     []string{"b=./.dagger/clients/b"},
			expected:    `{"type":"module","dependencies":{"@dagger.io/dagger":"file:../../.dagger/core/typescript","@dagger.io/b":"file:./.dagger/clients/b","typescript":"5.9.3"}, "devDependencies": {"@types/node": "^24"}}`,
		},
		{
			name:        "a dropped client's dep is pruned, the user's own deps and keys survive",
			packageJSON: `{"name":"my-app","dependencies":{"lodash":"^4","@dagger.io/dagger":"file:old","@dagger.io/gone":"file:./.dagger/clients/gone","@dagger.io/b":"file:./.dagger/clients/b"}}`,
			coreRel:     ".dagger/core/typescript",
			clients:     []string{"b=./.dagger/clients/b"},
			expected:    `{"name":"my-app","dependencies":{"lodash":"^4","@dagger.io/dagger":"file:.dagger/core/typescript","@dagger.io/b":"file:./.dagger/clients/b","typescript":"5.9.3"},"type":"module", "devDependencies": {"@types/node": "^24"}}`,
		},
		{
			name:        "the user's typescript pin is left alone",
			packageJSON: `{"devDependencies":{"typescript":"5.0.0"}}`,
			coreRel:     ".dagger/core/typescript",
			clients:     nil,
			expected:    `{"devDependencies":{"typescript":"5.0.0","@types/node":"^24"},"type":"module","dependencies":{"@dagger.io/dagger":"file:.dagger/core/typescript"}}`,
		},
		{
			// The manifest `bun init` writes: the compiler is a peer dependency,
			// and that is the user's pin.
			name:        "a typescript peerDependency is the user's pin",
			packageJSON: `{"type":"module","peerDependencies":{"typescript":"^5"}}`,
			coreRel:     "./clients/dagger",
			clients:     []string{"b=./clients/b"},
			expected:    `{"type":"module","peerDependencies":{"typescript":"^5"},"dependencies":{"@dagger.io/dagger":"file:./clients/dagger","@dagger.io/b":"file:./clients/b"}, "devDependencies": {"@types/node": "^24"}}`,
		},
		{
			// A client scope's package.json is the user's; the SDK fills "type"
			// in only when it is missing.
			name:        "a scope without a type gets module",
			packageJSON: `{"name":"my-app"}`,
			coreRel:     "./clients/dagger",
			clients:     []string{"b=./clients/b"},
			expected:    `{"name":"my-app","type":"module","dependencies":{"@dagger.io/dagger":"file:./clients/dagger","@dagger.io/b":"file:./clients/b","typescript":"5.9.3"}, "devDependencies": {"@types/node": "^24"}}`,
		},
		{
			// An explicit value, commonjs included, is the user's choice: the
			// generated packages carry their own "type": "module" and load as
			// ESM regardless of what the scope's own code is.
			name:        "an explicit type is kept",
			packageJSON: `{"name":"my-app","type":"commonjs"}`,
			coreRel:     "./clients/dagger",
			clients:     []string{"b=./clients/b"},
			expected:    `{"name":"my-app","type":"commonjs","dependencies":{"@dagger.io/dagger":"file:./clients/dagger","@dagger.io/b":"file:./clients/b","typescript":"5.9.3"}, "devDependencies": {"@types/node": "^24"}}`,
		},
		{
			// A client the user installed from another scope for a self-call
			// (a file:../ path) is theirs; regeneration must not clobber it, even
			// though it is not one of this scope's recorded clients.
			name:        "a user-installed client from another scope is preserved",
			packageJSON: `{"dependencies":{"@dagger.io/test":"file:../../client/test"}}`,
			coreRel:     "../../.dagger/core/typescript",
			clients:     nil,
			expected:    `{"dependencies":{"@dagger.io/test":"file:../../client/test","@dagger.io/dagger":"file:../../.dagger/core/typescript","typescript":"5.9.3"},"type":"module", "devDependencies": {"@types/node": "^24"}}`,
		},
		{
			// The self client is generated but not installed by default: a
			// keep-only pair adds nothing when the user has not opted in.
			name:        "a keep-only client is not added",
			packageJSON: `{}`,
			coreRel:     "./clients/dagger",
			clients:     []string{"?test=./clients/test"},
			expected:    `{"type":"module","dependencies":{"@dagger.io/dagger":"file:./clients/dagger","typescript":"5.9.3"}, "devDependencies": {"@types/node": "^24"}}`,
		},
		{
			// ...but once the user installed it, the dep survives regeneration
			// and is refreshed to the generated location.
			name:        "a keep-only client the user installed is kept",
			packageJSON: `{"dependencies":{"@dagger.io/test":"file:./clients/test"}}`,
			coreRel:     "./clients/dagger",
			clients:     []string{"?test=./clients/test"},
			expected:    `{"dependencies":{"@dagger.io/test":"file:./clients/test","@dagger.io/dagger":"file:./clients/dagger","typescript":"5.9.3"},"type":"module", "devDependencies": {"@types/node": "^24"}}`,
		},
		{
			// A module under an entrypoint; client scopes, above, keep the
			// [runtime]'s pin.
			name:        "an entrypoint module gets the entrypoint's typescript as a devDependency",
			packageJSON: `{}`,
			coreRel:     "./clients/dagger",
			entrypoint:  true,
			expected:    `{"type":"module","dependencies":{"@dagger.io/dagger":"file:./clients/dagger"}, "devDependencies": {"typescript": "7.1.2", "@types/node": "^24"}}`,
		},
		{
			// The pin every module generated before the entrypoint default
			// changed carries: regeneration must not move it.
			name:        "an entrypoint module keeps the typescript it declares",
			packageJSON: `{"dependencies":{"typescript":"5.9.3"}}`,
			coreRel:     "./clients/dagger",
			entrypoint:  true,
			expected:    `{"type":"module","dependencies":{"@dagger.io/dagger":"file:./clients/dagger","typescript":"5.9.3"}, "devDependencies": {"@types/node": "^24"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			res, err := updateSharedDeps(removeJSONComments(tc.packageJSON), tc.coreRel, tc.clients, tc.entrypoint)
			require.NoError(t, err)
			require.JSONEq(t, tc.expected, res)
		})
	}
}

// TestUpdateSharedDeps_DependencyOrderIsIndependentOfInput pins the
// determinism committed generated output needs: a manifest `module init` seeded
// with the typescript pin and one wired from nothing have to come out the same
// way round, or deleting a generated package.json and regenerating it produces
// a diff.
func TestUpdateSharedDeps_DependencyOrderIsIndependentOfInput(t *testing.T) {
	seeded, err := updatePackageJSON(`{}`, false)
	require.NoError(t, err)

	wired, err := updateSharedDeps(seeded, "./clients/dagger", []string{"b=./clients/b"}, false)
	require.NoError(t, err)
	scratch, err := updateSharedDeps(`{}`, "./clients/dagger", []string{"b=./clients/b"}, false)
	require.NoError(t, err)

	require.Equal(t, scratch, wired)
	require.Equal(t,
		[]string{"@dagger.io/b", "@dagger.io/dagger", "typescript"},
		dependencyKeys(wired),
	)

	// The same for an entrypoint module, whose seeded pin is a devDependency:
	// init and a regeneration from nothing have to agree on it too.
	seededEntrypoint, err := updatePackageJSON(`{}`, true)
	require.NoError(t, err)
	wiredEntrypoint, err := updateSharedDeps(seededEntrypoint, "./clients/dagger", []string{"b=./clients/b"}, true)
	require.NoError(t, err)
	scratchEntrypoint, err := updateSharedDeps(`{}`, "./clients/dagger", []string{"b=./clients/b"}, true)
	require.NoError(t, err)
	require.Equal(t, scratchEntrypoint, wiredEntrypoint)

	// A dependency of the user's own is sorted in with the rest rather than kept
	// wherever it happened to sit.
	withUserDep, err := updateSharedDeps(`{"dependencies":{"lodash":"^4"}}`, "./clients/dagger", nil, false)
	require.NoError(t, err)
	require.Equal(t,
		[]string{"@dagger.io/dagger", "lodash", "typescript"},
		dependencyKeys(withUserDep),
	)
}

// dependencyKeys reads the dependency names in the order the document holds
// them, which is what require.JSONEq cannot see.
func dependencyKeys(packageJSON string) []string {
	var keys []string
	gjson.Get(packageJSON, "dependencies").ForEach(func(key, _ gjson.Result) bool {
		keys = append(keys, key.String())
		return true
	})
	return keys
}

func TestUpdateSharedDeps_RejectsMalformedClientSpec(t *testing.T) {
	for _, spec := range []string{"noequals", "=onlyrel", "name="} {
		_, err := updateSharedDeps(`{}`, "core", []string{spec}, false)
		require.Error(t, err, "spec %q must be rejected", spec)
	}
}

func TestUpdateDenoDeps(t *testing.T) {
	type testCase struct {
		name       string
		denoConfig string
		coreDir    string
		modules    []string
		expected   string
	}

	// What a scope with one client comes out as, and must come out as again
	// when wired a second time.
	wired := `{
  "imports": {
    "@dagger.io/dagger": "./clients/dagger/index.ts",
    "@dagger.io/dagger/telemetry": "./clients/dagger/telemetry.ts",
    "@dagger.io/client-app": "./clients/client-app/client-app.gen.ts"
  },
  "unstable": ["bare-node-builtins", "sloppy-imports", "node-globals", "byonm"]
}`

	for _, tc := range []testCase{
		{
			// A client scope needs the aliases and the flags and nothing a
			// module needs: no compiler import, no nodeModulesDir, and no
			// experimentalDecorators, which Deno warns about on every run.
			name:       "a fresh deno.json gets the aliases and the flags, nothing module-only",
			denoConfig: `{}`,
			coreDir:    "./clients/dagger",
			modules:    []string{"client-app"},
			expected:   wired,
		},
		{
			name:       "wiring is idempotent",
			denoConfig: wired,
			coreDir:    "./clients/dagger",
			modules:    []string{"client-app"},
			expected:   wired,
		},
		{
			name: "the user's own entries, flags and keys survive, and a client that left is pruned",
			denoConfig: `{
  "tasks": {"dev": "deno run main.ts"},
  "imports": {
    "@std/assert": "jsr:@std/assert@1",
    "@dagger.io/gone": "./clients/gone/gone.gen.ts"
  },
  "unstable": ["kv"]
}`,
			coreDir: "./clients/dagger",
			modules: []string{"kept"},
			expected: `{
  "tasks": {"dev": "deno run main.ts"},
  "imports": {
    "@std/assert": "jsr:@std/assert@1",
    "@dagger.io/dagger": "./clients/dagger/index.ts",
    "@dagger.io/dagger/telemetry": "./clients/dagger/telemetry.ts",
    "@dagger.io/kept": "./clients/kept/kept.gen.ts"
  },
  "unstable": ["kv", "bare-node-builtins", "sloppy-imports", "node-globals", "byonm"]
}`,
		},
		{
			// A registry scope has no facade: its layers are npm specifiers, and
			// the facade aliases an earlier generate wrote go.
			name:       "no facade with clients left maps the layers and drops the facade aliases",
			denoConfig: wired,
			coreDir:    "-",
			modules:    []string{"core=npm:@dagger.io/core@~1.0.0-beta.32", "client-app"},
			expected: `{
  "imports": {
    "@dagger.io/core": "npm:@dagger.io/core@~1.0.0-beta.32",
    "@dagger.io/client-app": "./clients/client-app/client-app.gen.ts"
  },
  "unstable": ["bare-node-builtins", "sloppy-imports", "node-globals", "byonm"]
}`,
		},
		{
			name: "the last client leaving takes the aliases and the flags, and leaves the user's",
			denoConfig: `{
  "tasks": {"dev": "deno run main.ts"},
  "imports": {
    "@std/assert": "jsr:@std/assert@1",
    "@dagger.io/dagger": "./clients/dagger/index.ts",
    "@dagger.io/dagger/telemetry": "./clients/dagger/telemetry.ts",
    "@dagger.io/client-app": "./clients/client-app/client-app.gen.ts"
  },
  "unstable": ["kv", "bare-node-builtins", "sloppy-imports", "node-globals", "byonm"]
}`,
			coreDir: "-",
			expected: `{
  "tasks": {"dev": "deno run main.ts"},
  "imports": {"@std/assert": "jsr:@std/assert@1"},
  "unstable": ["kv"]
}`,
		},
		{
			name: "an imports or unstable emptied by the removal goes with it",
			denoConfig: `{
  "tasks": {"dev": "deno run main.ts"},
  "imports": {
    "@dagger.io/dagger": "./clients/dagger/index.ts",
    "@dagger.io/dagger/telemetry": "./clients/dagger/telemetry.ts",
    "@dagger.io/client-app": "./clients/client-app/client-app.gen.ts"
  },
  "unstable": ["bare-node-builtins", "sloppy-imports", "node-globals", "byonm"]
}`,
			coreDir:  "-",
			expected: `{"tasks": {"dev": "deno run main.ts"}}`,
		},
		{
			name:       "removal on a deno.json that was never wired is a no-op",
			denoConfig: `{"tasks": {"dev": "deno run main.ts"}}`,
			coreDir:    "-",
			expected:   `{"tasks": {"dev": "deno run main.ts"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			res, err := updateDenoDeps(removeJSONComments(tc.denoConfig), tc.coreDir, "clients/", tc.modules)
			require.NoError(t, err)
			require.JSONEq(t, tc.expected, res)
		})
	}
}
