package templates

import (
	"cmp"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"text/template"
	"unicode"

	"golang.org/x/mod/semver"

	"github.com/iancoleman/strcase"

	"codegen/generator"
	"codegen/introspection"
)

func TypescriptTemplateFuncs(
	schemaVersion string,
	fullSchema *introspection.Schema,
	selfModule string,
	cfg generator.Config,
	ids *Identifiers,
) template.FuncMap {
	return typescriptTemplateFuncs{
		cfg:           cfg,
		schemaVersion: schemaVersion,
		fullSchema:    fullSchema,
		selfModule:    selfModule,
		ids:           ids,
	}.FuncMap()
}

type typescriptTemplateFuncs struct {
	schemaVersion string
	cfg           generator.Config

	// ids is the engine's styling of the identifiers generated from schema
	// names (enum keys, client import aliases).
	ids *Identifiers

	// fullSchema is the complete, unfiltered schema (all dependency types
	// included). The per-file render data may carry a filtered schema (the
	// core schema for client.gen.ts, or a single dep's schema), so the
	// dependency-splitting helpers consult fullSchema to enumerate deps and
	// to decide which types belong to client.gen.ts vs. a per-dep file.
	fullSchema *introspection.Schema

	// selfModule is the name of the module the client is being generated for,
	// excluded from the module enumeration when set. Every current caller
	// passes "" — a module's own API splits into its own file like any
	// dependency's.
	selfModule string
}

// DependencyModules returns the schema's dependency module names with the
// module being generated for (self) removed: only dependencies are split into
// their own files. Names are compared kebab-cased to tolerate casing/separator
// differences between sourceMap module names and the configured name. This is
// the single source of truth shared by the generator (which filters the schema)
// and the templates (which enumerate the per-dep files).
func DependencyModules(schema *introspection.Schema, self string) []string {
	if schema == nil {
		return nil
	}
	all := schema.DependencyNames()
	out := make([]string, 0, len(all))
	for _, name := range all {
		if isSameModule(name, self) {
			continue
		}
		out = append(out, name)
	}
	return out
}

// dependencyNames returns the modules whose types are split into their own
// files: every module in the schema except the one being generated for.
func (funcs typescriptTemplateFuncs) dependencyNames() []string {
	return DependencyModules(funcs.fullSchema, funcs.selfModule)
}

// isSameModule compares two module names tolerant of casing/separator
// differences (sourceMap module names vs. the configured module name).
func isSameModule(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return strcase.ToKebab(a) == strcase.ToKebab(b)
}

func (funcs typescriptTemplateFuncs) FuncMap() template.FuncMap {
	formatTypeFunc := &FormatTypeFunc{
		formatNameFunc: funcs.formatName,
	}
	commonFunc := generator.NewCommonFunctions(funcs.schemaVersion, formatTypeFunc)
	return template.FuncMap{
		"FormatFieldOutputType":     funcs.formatFieldOutputType(commonFunc),
		"FormatFieldReturnType":     funcs.formatFieldReturnType(commonFunc),
		"CommentToLines":            funcs.commentToLines,
		"FormatDeprecation":         funcs.formatDeprecation,
		"FormatExperimental":        funcs.formatExperimental,
		"FormatReturnType":          commonFunc.FormatReturnType,
		"FormatInputType":           funcs.formatInputType(commonFunc),
		"FormatOutputType":          commonFunc.FormatOutputType,
		"FormatEnum":                funcs.formatEnum,
		"FormatName":                funcs.formatName,
		"FormatMemberName":          funcs.formatMemberName,
		"QueryToClient":             funcs.queryToClient,
		"GetOptionalArgs":           funcs.getOptionalArgs,
		"GetRequiredArgs":           funcs.getRequiredArgs,
		"HasPrefix":                 strings.HasPrefix,
		"PascalCase":                funcs.pascalCase,
		"IsArgOptional":             funcs.isArgOptional,
		"IsCustomScalar":            funcs.isCustomScalar,
		"IsEnum":                    funcs.isEnum,
		"IsKeyword":                 funcs.isKeyword,
		"ArgsHaveDescription":       funcs.argsHaveDescription,
		"SortInputFields":           funcs.sortInputFields,
		"SortEnumFields":            funcs.sortEnumFields,
		"ExtractEnumValue":          funcs.extractEnumValue,
		"GroupEnumByValue":          funcs.groupEnumByValue,
		"GetInputEnumValueType":     funcs.getInputEnumValueType,
		"Solve":                     funcs.solve,
		"Subtract":                  funcs.subtract,
		"ConvertID":                 commonFunc.ConvertID,
		"IsSelfChainable":           commonFunc.IsSelfChainable,
		"IsListOfObject":            commonFunc.IsListOfObject,
		"IsListOfInterface":         funcs.isListOfInterface,
		"IsNullableObject":          funcs.isNullableObject,
		"IsListOfEnum":              commonFunc.IsListOfEnum,
		"GetArrayField":             commonFunc.GetArrayField,
		"ToLowerCase":               commonFunc.ToLowerCase,
		"ToUpperCase":               commonFunc.ToUpperCase,
		"ToSingleType":              funcs.toSingleType,
		"GetEnumValues":             funcs.getEnumValues,
		"IsInterface":               funcs.isInterface,
		"IsInterfaceHandle":         funcs.isInterfaceHandle,
		"CheckVersionCompatibility": commonFunc.CheckVersionCompatibility,
		"ModuleRelPath":             funcs.moduleRelPath,
		"FormatProtected":           funcs.formatProtected,
		"LegacyTypeScriptSDKCompat": funcs.legacyTypeScriptSDKCompat,
		"LegacyIDableTypes":         funcs.legacyIDableTypes,
		"LegacyIDName":              funcs.legacyIDName,
		"LegacyLoadFromIDName":      funcs.legacyLoadFromIDName,
		// Module splitting: render each module's types into its own
		// <module>.gen.ts client file, and the entrypoint loader that maps a
		// type name to the generated class whichever file it lives in.
		"DependencyFiles":     funcs.dependencyFiles,
		"DepFileName":         funcs.depFileName,
		"CoreFile":            funcs.coreFile,
		"ClientImports":       funcs.clientImports,
		"ClientRuntimeImport": funcs.clientRuntimeImport,
		"ClientCoreImport":    funcs.clientCoreImport,
		"LoaderFiles":         funcs.loaderFiles,
		"RootClientType":      funcs.rootClientType,
		"IsExtendableType":    funcs.isExtendableType,
		// Backward compatibility: the shim that puts each module's root fields
		// back on the core `dag` for pre-1.0 source.
		"CompatClients":  funcs.compatClients,
		"CompatImports":  funcs.compatImports,
		"CompatOptsName": funcs.compatOptsName,
		"CompatFile":     funcs.compatFile,
		// Serve-on-use: a module client serves its own module before its first
		// query, so a client used outside the dispatcher still resolves. The
		// address it serves from comes off BoundModule itself.
		"JSString": jsString,
	}
}

// legacyTypeScriptSDKCompatCutoverVersion is the first engine version whose
// TypeScript SDK surface is generated with unified ID-only re-entry and
// first-class interface client types. The -0 prerelease floor intentionally
// treats v0.21.0 dev builds as post-cutover while keeping v0.20.x modules in
// legacy mode.
const legacyTypeScriptSDKCompatCutoverVersion = "v0.21.0-0"

func (funcs typescriptTemplateFuncs) legacyTypeScriptSDKCompat() bool {
	if funcs.schemaVersion == "" || !semver.IsValid(funcs.schemaVersion) {
		return false
	}
	return semver.Compare(funcs.schemaVersion, legacyTypeScriptSDKCompatCutoverVersion) < 0
}

func (funcs typescriptTemplateFuncs) supportsNullableObjects() bool {
	return generator.SupportsNullableObjects(funcs.schemaVersion)
}

// isInterface checks if the type is a GraphQL interface.
func (funcs typescriptTemplateFuncs) isInterface(t *introspection.Type) bool {
	return t.Kind == introspection.TypeKindInterface
}

// An interface result needs its concrete client class. A template can
// render a method of its own interface without a full schema.
func (funcs typescriptTemplateFuncs) isInterfaceHandle(field introspection.Field) bool {
	name := generator.IDHandleType(field)
	if field.ParentObject != nil && name == field.ParentObject.Name {
		return funcs.isInterface(field.ParentObject)
	}
	if funcs.fullSchema == nil {
		return false
	}
	t := funcs.fullSchema.Types.Get(name)
	return t != nil && funcs.isInterface(t)
}

// formatInputType returns a function that formats input values.
func (funcs typescriptTemplateFuncs) formatInputType(
	commonFunc *generator.CommonFunctions,
) func(arg introspection.InputValue, scopes ...string) (string, error) {
	return func(arg introspection.InputValue, scopes ...string) (string, error) {
		if expectedType := arg.Directives.ExpectedType(); expectedType != "" {
			if arg.Name == "id" && funcs.legacyTypeScriptSDKCompat() && expectedType != "Node" && !strings.HasPrefix(expectedType, "_") {
				representation := funcs.scoped(scopes...) + funcs.legacyIDName(expectedType)
				if arg.TypeRef != nil && arg.TypeRef.IsList() {
					representation += "[]"
				}
				return representation, nil
			}
			representation := funcs.scoped(scopes...) + funcs.formatName(expectedType)
			if arg.TypeRef != nil && arg.TypeRef.IsList() {
				representation += "[]"
			}
			return representation, nil
		}
		if arg.Name == "id" {
			return commonFunc.FormatOutputType(arg.TypeRef, scopes...)
		}
		return commonFunc.FormatInputType(arg.TypeRef, scopes...)
	}
}

func (funcs typescriptTemplateFuncs) isListOfInterface(t *introspection.TypeRef) bool {
	if t == nil || !t.IsList() {
		return false
	}
	for ref := t; ref != nil; ref = ref.OfType {
		switch ref.Kind {
		case introspection.TypeKindNonNull, introspection.TypeKindList:
			continue
		default:
			return ref.Kind == introspection.TypeKindInterface
		}
	}
	return false
}

// formatFieldOutputType returns the raw response value type for a field. Legacy
// ID fields use old FooID aliases so generated caches/constructors match the
// pre-cutover public surface.
func (funcs typescriptTemplateFuncs) formatFieldOutputType(
	commonFunc *generator.CommonFunctions,
) func(field introspection.Field, scopes ...string) (string, error) {
	return func(field introspection.Field, scopes ...string) (string, error) {
		if funcs.legacyTypeScriptSDKCompat() && field.TypeRef.IsScalar() {
			if expectedType := funcs.fieldExpectedIDType(field); expectedType != "" {
				return funcs.scoped(scopes...) + funcs.legacyIDName(expectedType), nil
			}
		}
		return commonFunc.FormatOutputType(field.TypeRef, scopes...)
	}
}

// formatFieldReturnType returns the public method return type for a field. ID
// fields that are object re-entry points remain converted to their object type;
// plain ID fields use legacy FooID aliases only in legacy mode.
func (funcs typescriptTemplateFuncs) formatFieldReturnType(
	commonFunc *generator.CommonFunctions,
) func(field introspection.Field, scopes ...string) (string, error) {
	return func(field introspection.Field, scopes ...string) (string, error) {
		if commonFunc.ConvertID(field) {
			return commonFunc.FormatReturnType(field, scopes...)
		}
		if funcs.legacyTypeScriptSDKCompat() && field.TypeRef.IsScalar() {
			if expectedType := funcs.fieldExpectedIDType(field); expectedType != "" {
				return funcs.scoped(scopes...) + funcs.legacyIDName(expectedType), nil
			}
		}
		return commonFunc.FormatReturnType(field, scopes...)
	}
}

func (funcs typescriptTemplateFuncs) scoped(scopes ...string) string {
	scope := strings.Join(scopes, "")
	if scope != "" {
		scope += "."
	}
	return scope
}

func (funcs typescriptTemplateFuncs) fieldExpectedIDType(field introspection.Field) string {
	if !field.TypeRef.IsScalar() {
		return ""
	}
	ref := field.TypeRef
	if ref.Kind == introspection.TypeKindNonNull {
		ref = ref.OfType
	}
	if ref.Kind != introspection.TypeKindScalar || ref.Name != "ID" {
		return ""
	}
	if expectedType := field.Directives.ExpectedType(); expectedType != "" && expectedType != "Node" && !strings.HasPrefix(expectedType, "_") {
		return expectedType
	}
	if field.Name == "id" && field.ParentObject != nil && field.ParentObject.Name != "Node" && !strings.HasPrefix(field.ParentObject.Name, "_") {
		return field.ParentObject.Name
	}
	return ""
}

// pascalCase is the engine's PascalCase styling of a schema name (Identifiers),
// for the identifiers the bindings derive from one: a field's
// `<Parent><Field>Opts` type and an enum's `<Enum>ValueToName`/`NameToValue`
// converters. Their declarations, imports and call sites all spell them
// through it, so they cannot disagree.
func (funcs typescriptTemplateFuncs) pascalCase(name string) (string, error) {
	return funcs.ids.Pascal(name)
}

// solve checks if a field is solvable.
func (funcs typescriptTemplateFuncs) solve(field introspection.Field) bool {
	if field.TypeRef == nil {
		return false
	}
	return field.TypeRef.IsScalar() || field.TypeRef.IsList() || funcs.isNullableObject(field.TypeRef)
}

func (funcs typescriptTemplateFuncs) isNullableObject(ref *introspection.TypeRef) bool {
	return funcs.supportsNullableObjects() && ref != nil && ref.IsOptional() && (ref.IsObject() || ref.IsInterface())
}

// subtract subtract integer a with integer b.
func (funcs typescriptTemplateFuncs) subtract(a, b int) int {
	return a - b
}

// commentToLines split a string by line breaks to be used in comments
func (funcs typescriptTemplateFuncs) commentToLines(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return []string{}
	}

	// Escape */ to prevent premature closure of JSDoc block comments
	s = strings.ReplaceAll(s, "*/", `*\/`)

	split := strings.Split(s, "\n")
	return split
}

// format the deprecation reason
// Example: `Replaced by @foo.` -> `// Replaced by Foo\n`
func (funcs typescriptTemplateFuncs) formatDeprecation(s string) []string {
	return funcs.formatHelper("deprecated", s)
}

func (funcs typescriptTemplateFuncs) formatExperimental(_ string) []string {
	return funcs.formatHelper("experimental", "")
}

func (funcs typescriptTemplateFuncs) formatHelper(name string, s string) []string {
	r := regexp.MustCompile("`[a-zA-Z0-9_]+`")
	matches := r.FindAllString(s, -1)
	for _, match := range matches {
		replacement := strings.TrimPrefix(match, "`")
		replacement = strings.TrimSuffix(replacement, "`")
		replacement = funcs.formatName(replacement)
		s = strings.ReplaceAll(s, match, replacement)
	}
	return funcs.commentToLines("@" + name + " " + s)
}

// isCustomScalar checks if the type is actually custom.
func (funcs typescriptTemplateFuncs) isCustomScalar(t *introspection.Type) bool {
	switch introspection.Scalar(t.Name) {
	case introspection.ScalarString, introspection.ScalarInt, introspection.ScalarFloat, introspection.ScalarBoolean:
		return false
	default:
		return t.Kind == introspection.TypeKindScalar
	}
}

// isEnum checks if the type is actually custom.
func (funcs typescriptTemplateFuncs) isEnum(t *introspection.Type) bool {
	return t.Kind == introspection.TypeKindEnum &&
		// We ignore the internal GraphQL enums
		!strings.HasPrefix(t.Name, "_")
}

func (funcs typescriptTemplateFuncs) isKeyword(s string) bool {
	_, isKeyword := jsKeywords[strings.ToLower(s)]

	return isKeyword
}

// formatName formats a GraphQL name (e.g. object, field, arg) into a TS
// equivalent, avoiding collisions with reserved words.
func (funcs typescriptTemplateFuncs) formatName(s string) string {
	if _, isKeyword := jsKeywords[strings.ToLower(s)]; isKeyword {
		// NB: this is case-insensitive; in JS, both function and Function cause
		// problems (one straight up doesn't parse, the other causes lint errors)
		return s + "_"
	}
	return s
}

// formatMemberName renders a schema field as a TypeScript member. Fields are
// camelCase by convention and this is a no-op for them, but a module whose name
// starts with an underscore gets a capitalised field, and the binding for it
// would then be the one member of the API not shaped like the rest. The wire
// name is rendered separately from the raw field, so lowering the first letter
// here changes what the caller writes, not what is selected.
func (funcs typescriptTemplateFuncs) formatMemberName(s string) string {
	if s == "" {
		return s
	}
	runes := []rune(s)
	runes[0] = unicode.ToLower(runes[0])
	return funcs.formatName(string(runes))
}

func (funcs typescriptTemplateFuncs) queryToClient(s string) string {
	if s == generator.QueryStructName {
		return generator.QueryStructClientName
	}
	return s
}

// all words to avoid collisions with, whether they're reserved or not
//
// in practice, many of these work just fine as e.g. method
// names, like 'export' and 'from'.
var jsKeywords = map[string]struct{}{
	"arguments": {},
	"await":     {},
	"break":     {},
	"case":      {},
	"catch":     {},
	"class":     {},
	"const":     {},
	"continue":  {},
	"debugger":  {},
	"default":   {},
	"delete":    {},
	"do":        {},
	"else":      {},
	"enum":      {},
	// "export":     {}, // containr.export
	"extends":    {},
	"false":      {},
	"finally":    {},
	"for":        {},
	"function":   {},
	"if":         {},
	"implements": {},
	"import":     {},
	"in":         {},
	"instanceof": {},
	"interface":  {},
	"new":        {},
	"null":       {},
	"package":    {},
	"private":    {},
	"protected":  {},
	"public":     {},
	"return":     {},
	"super":      {},
	"switch":     {},
	"this":       {},
	"throw":      {},
	"true":       {},
	"try":        {},
	"typeof":     {},
	"var":        {},
	"void":       {},
	"while":      {},
	// "with":        {},
	"yield":       {},
	"as":          {},
	"let":         {},
	"static":      {},
	"any":         {},
	"boolean":     {},
	"constructor": {},
	"declare":     {},
	// "get":         {},
	"module":  {},
	"require": {},
	"number":  {},
	"set":     {},
	"string":  {},
	"symbol":  {},
	"type":    {},
	// "from":        {}, // container.from
	// "of":        {},
	"async":     {},
	"namespace": {},
}

// formatEnum is an enum member's key: the engine's PascalCase styling of its
// name (Identifiers).
func (funcs typescriptTemplateFuncs) formatEnum(s string) (string, error) {
	return funcs.ids.Pascal(s)
}

// isArgOptional checks if some arg are optional.
// They are, if all of there InputValues are optional.
func (funcs typescriptTemplateFuncs) isArgOptional(values introspection.InputValues) bool {
	for _, v := range values {
		if !v.IsOptional() {
			return false
		}
	}
	return true
}

func (funcs typescriptTemplateFuncs) splitRequiredOptionalArgs(values introspection.InputValues) (required introspection.InputValues, optionals introspection.InputValues) {
	for i, v := range values {
		if !v.IsOptional() {
			continue
		}

		return values[:i], values[i:]
	}
	return values, nil
}

func (funcs typescriptTemplateFuncs) getEnumValues(values introspection.InputValues) introspection.InputValues {
	enums := introspection.InputValues{}

	for _, v := range values {
		if v.TypeRef != nil && v.TypeRef.Kind == introspection.TypeKindEnum {
			enums = append(enums, v)
		}

		// Check parent if the parent is an enum (for instance with TypeDefKind)
		if v.TypeRef.OfType != nil && v.TypeRef.OfType.Kind == introspection.TypeKindEnum {
			enums = append(enums, v)
		}
	}

	return enums
}

func (funcs typescriptTemplateFuncs) getInputEnumValueType(enum introspection.InputValue) string {
	if enum.TypeRef.OfType != nil && enum.TypeRef.OfType.Kind == introspection.TypeKindEnum {
		return enum.TypeRef.OfType.Name
	}

	return enum.TypeRef.Name
}

func (funcs typescriptTemplateFuncs) getRequiredArgs(values introspection.InputValues) introspection.InputValues {
	required, _ := funcs.splitRequiredOptionalArgs(values)
	return required
}

func (funcs typescriptTemplateFuncs) getOptionalArgs(values introspection.InputValues) introspection.InputValues {
	_, optional := funcs.splitRequiredOptionalArgs(values)
	return optional
}

func (funcs typescriptTemplateFuncs) sortInputFields(s []introspection.InputValue) []introspection.InputValue {
	sort.SliceStable(s, func(i, j int) bool {
		return s[i].Name < s[j].Name
	})
	return s
}

// sortEnumFields orders an enum's members by key, keeping one member per key:
// a view that serves a member under two names the engine styles alike would
// otherwise declare the key twice.
func (funcs typescriptTemplateFuncs) sortEnumFields(s []introspection.EnumValue) ([]introspection.EnumValue, error) {
	keys := map[string]string{}
	for _, v := range s {
		key, err := funcs.formatEnum(v.Name)
		if err != nil {
			return nil, err
		}
		keys[v.Name] = key
	}

	copy := slices.Clone(s)

	slices.SortStableFunc(copy, func(x, y introspection.EnumValue) int {
		return cmp.Compare(keys[x.Name], keys[y.Name])
	})

	copy = slices.CompactFunc(copy, func(x, y introspection.EnumValue) bool {
		return keys[x.Name] == keys[y.Name]
	})

	return copy, nil
}

func (funcs typescriptTemplateFuncs) extractEnumValue(enum introspection.EnumValue) string {
	return enum.Directives.EnumValue()
}

// groupEnumByValue returns a list of lists of enums, grouped by similar enum value.
//
// Additionally, enum names within a single value that share a key are removed
// (which would result in duplicate codegen).
func (funcs typescriptTemplateFuncs) groupEnumByValue(s []introspection.EnumValue) ([][]introspection.EnumValue, error) {
	keys := map[string]string{}
	for _, v := range s {
		key, err := funcs.formatEnum(v.Name)
		if err != nil {
			return nil, err
		}
		keys[v.Name] = key
	}

	m := map[string][]introspection.EnumValue{}
	for _, v := range s {
		value := cmp.Or(v.Directives.EnumValue(), v.Name)
		if !slices.ContainsFunc(m[value], func(other introspection.EnumValue) bool {
			return keys[v.Name] == keys[other.Name]
		}) {
			m[value] = append(m[value], v)
		}
	}

	var result [][]introspection.EnumValue
	for _, v := range s {
		value := cmp.Or(v.Directives.EnumValue(), v.Name)
		if res, ok := m[value]; ok {
			result = append(result, res)
			delete(m, value)
		}
	}

	return result, nil
}

func (funcs typescriptTemplateFuncs) argsHaveDescription(values introspection.InputValues) bool {
	for _, o := range values {
		if strings.TrimSpace(o.Description) != "" {
			return true
		}
	}

	return false
}

func (funcs typescriptTemplateFuncs) toSingleType(value string) string {
	return value[:len(value)-2]
}

// moduleRelPath rewrites a source-map filelink to be relative to the generated
// file that mentions it, so the trailing `// <module> (<file>)` comment stays
// clickable.
//
// The engine stamps a filename relative to the workspace root — the context the
// module was loaded from — for every module in the workspace, its dependencies
// and the one being generated for alike. So the breadcrumb has to climb back out
// to that root: once per segment of the directory the clients are written into,
// plus one more for the per-client package directory the packaged layout nests
// each of them in. A single hop, which is what this did before, only ever
// resolved for a module sitting at the workspace root.
func (funcs typescriptTemplateFuncs) moduleRelPath(path string) string {
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}

	cfg := funcs.cfg.ModuleConfig
	if cfg == nil {
		return path
	}

	hops := 0
	if dir := filepath.Clean(cfg.ClientsDir); dir != "." && dir != "/" {
		hops = strings.Count(strings.Trim(dir, "/"), "/") + 1
	}
	if cfg.PackagedClients {
		hops++
	}
	if hops == 0 {
		return path
	}

	return filepath.Join(strings.Repeat("../", hops), path)
}

func (funcs typescriptTemplateFuncs) formatProtected(s string) string {
	return strings.TrimSuffix(s, "_")
}

func (funcs typescriptTemplateFuncs) legacyIDName(typeName string) string {
	return typeName + "ID"
}

func (funcs typescriptTemplateFuncs) legacyLoadFromIDName(typeName string) string {
	return funcs.formatName("load" + typeName + "FromID")
}

// legacyIDableTypes returns, for the file currently being rendered, the types
// whose <Name>ID alias must be declared (legacy mode only). It is scoped to the
// file's own types so each <dep>.gen.ts emits only its dependency's ID aliases:
// reading the global schema instead would re-emit every core <Name>ID in every
// dep file, duplicating client.gen.ts's aliases (TS2308 via `export *`).
func (funcs typescriptTemplateFuncs) legacyIDableTypes(fileTypes []*introspection.Type) []*introspection.Type {
	if !funcs.legacyTypeScriptSDKCompat() {
		return nil
	}
	schema := generator.GetSchema()
	if schema == nil {
		return nil
	}
	var types []*introspection.Type
	for _, t := range fileTypes {
		if t == nil || t.Name == "Node" || strings.HasPrefix(t.Name, "_") {
			continue
		}
		if t.Kind != introspection.TypeKindObject && t.Kind != introspection.TypeKindInterface {
			continue
		}
		idName := funcs.legacyIDName(t.Name)
		if schema.Types.Get(idName) != nil {
			continue
		}
		if !slices.ContainsFunc(t.Fields, func(field *introspection.Field) bool {
			return field.Name == "id" && field.TypeRef != nil && field.TypeRef.IsScalar()
		}) {
			continue
		}
		types = append(types, t)
	}
	return types
}

// depFileName converts a module name to the kebab-cased basename used for its
// generated file, e.g. "myDep" -> "my-dep" (file "my-dep.gen.ts").
func (funcs typescriptTemplateFuncs) depFileName(moduleName string) string {
	return strcase.ToKebab(moduleName)
}

// coreFile is the basename (no extension) of the core generated file the
// client files import the runtime classes from: always client.gen, the
// vendored library's bindings.
func (funcs typescriptTemplateFuncs) coreFile() string {
	return "client.gen"
}

// isExtendableType reports whether the type is one of the core extendable
// types (Query) whose module-contributed fields become each module file's own
// Client rather than part of the module's regular classes.
func (funcs typescriptTemplateFuncs) isExtendableType(t *introspection.Type) bool {
	if t == nil {
		return false
	}
	return slices.Contains(introspection.ExtendableTypes, t.Name)
}

// dependencyFiles returns the per-dep generated filenames (kebab-cased, no
// extension), sorted by dependency name.
func (funcs typescriptTemplateFuncs) dependencyFiles() []string {
	if funcs.fullSchema == nil {
		return nil
	}
	deps := funcs.dependencyNames()
	out := make([]string, len(deps))
	for i, d := range deps {
		out[i] = funcs.depFileName(d)
	}
	return out
}

// isBuiltinScalar reports whether name is a GraphQL builtin scalar that maps to
// a native TS type (string/number/float/boolean) and is therefore never
// imported or exported by name.
func isBuiltinScalar(name string) bool {
	switch introspection.Scalar(name) {
	case introspection.ScalarString, introspection.ScalarInt,
		introspection.ScalarFloat, introspection.ScalarBoolean:
		return true
	}
	return false
}

// isExportableType reports whether the generated client surfaces this type by
// name — i.e. whether it can appear in a per-dep file's import and in
// client.gen.ts's re-export. It is the single predicate shared by the importing
// side (coreTypeNames/coreValueNames) and the exporting side
// so the two can't drift. It excludes internal (_-prefixed) types, builtin
// scalars, and the extendable types (each module renders its own Client, so
// the type is never imported).
func (funcs typescriptTemplateFuncs) isExportableType(t *introspection.Type) bool {
	if t == nil || strings.HasPrefix(t.Name, "_") {
		return false
	}
	if slices.Contains(introspection.ExtendableTypes, t.Name) {
		return false
	}
	return !isBuiltinScalar(t.Name)
}

// collectReferencedNames returns every type name appearing in the dependency
// surface (field return types, argument types, and input fields).
//
// An object-typed argument or input field is encoded in the schema as an `ID`
// scalar carrying an `@expectedType(name: "X")` directive, and the renderer
// resolves it to `X` (formatInputType). So the referenced type is the expected
// type, not the raw `ID` the TypeRef names — miss it and an object passed only
// as an argument (e.g. a constructor's `ws: Workspace`) renders in the
// signature but is never imported.
func (funcs typescriptTemplateFuncs) collectReferencedNames(depTypes []*introspection.Type) map[string]struct{} {
	referenced := map[string]struct{}{}
	visit := func(ref *introspection.TypeRef) {
		for ; ref != nil; ref = ref.OfType {
			if ref.Name != "" {
				referenced[ref.Name] = struct{}{}
			}
		}
	}
	visitInput := func(directives introspection.Directives, ref *introspection.TypeRef) {
		if et := directives.ExpectedType(); et != "" {
			referenced[et] = struct{}{}
		}
		visit(ref)
	}
	for _, t := range depTypes {
		for _, f := range t.Fields {
			visit(f.TypeRef)
			if name := generator.IDHandleType(*f); name != "" {
				referenced[name] = struct{}{}
			}
			for _, a := range f.Args {
				visitInput(a.Directives, a.TypeRef)
			}
		}
		for _, in := range t.InputFields {
			visitInput(in.Directives, in.TypeRef)
		}
	}
	return referenced
}

// addLegacyIDRefs adds, in legacy mode, the <Object>ID alias names referenced
// by the dependency surface. An object's `id` field (and id-typed args) render
// as the per-type alias <Object>ID rather than the generic ID scalar, so the
// dep file imports those aliases from client.gen.ts.
func (funcs typescriptTemplateFuncs) addLegacyIDRefs(depTypes []*introspection.Type, referenced map[string]struct{}) {
	if !funcs.legacyTypeScriptSDKCompat() {
		return
	}
	objectNames := map[string]struct{}{}
	for _, t := range depTypes {
		if t.Kind == introspection.TypeKindObject {
			objectNames[t.Name] = struct{}{}
		}
	}
	for name := range referenced {
		if t := funcs.fullSchema.Types.Get(name); t != nil && t.Kind == introspection.TypeKindObject {
			objectNames[name] = struct{}{}
		}
	}
	for name := range objectNames {
		idName := funcs.legacyIDName(name)
		if funcs.fullSchema.Types.Get(idName) != nil {
			referenced[idName] = struct{}{}
		}
	}
}

// typeOwner returns the module a type is contributed by, "" for core types.
func typeOwner(t *introspection.Type) string {
	if sm := t.Directives.SourceMap(); sm != nil {
		return sm.Module
	}
	return ""
}

// ClientImport groups the identifiers a per-module client file imports from
// one other generated file: the core file, or a sibling module's. Values are
// runtime imports — object classes the bodies construct (`new X(ctx)`) and the
// enum converters they call; a type-only import used as a value is a hard tsc
// error (TS1361) and, erased under ESM, a runtime ReferenceError. Types cover
// everything that only appears in signatures and are erased at compile time.
type ClientImport struct {
	// From is the specifier the names are imported from, e.g.
	// "@dagger.io/dagger" for the core library or "./my-dep.gen.js" for a
	// sibling module client.
	From   string
	Values []string
	Types  []string
}

// clientRuntimeImport is the specifier a client file imports Context and
// BaseClient from. A scope's client files (module or standalone) reach the
// runtime through the @dagger.io/dagger package (resolved to the vendored sdk/
// by a tsconfig/import-map alias); the library's own bindings reach it through
// @dagger.io/session, the package they will be published alongside. Inside the
// library that specifier resolves to src/session/index.ts through tsconfig
// paths, so it needs no build step — see design/package-split.md.
func (funcs typescriptTemplateFuncs) clientRuntimeImport() string {
	if funcs.cfg.ModuleConfig == nil {
		return "@dagger.io/session"
	}
	// Without the aggregated client there is no facade to reach, so a client
	// names the published packages it needs. session exports both Context and
	// BaseClient, so this one specifier still covers the pair.
	if funcs.cfg.SplitClients {
		return "@dagger.io/session"
	}
	return "@dagger.io/dagger"
}

// clientCoreImport is where a *packaged* client file imports core types and
// values from. It differs from coreImportSpec because the compat shim is not a
// package: it sits flat in clients/ and resolves through the module's own
// dependency on the facade, which stays either way.
func (funcs typescriptTemplateFuncs) clientCoreImport() string {
	if funcs.cfg.ModuleConfig != nil && funcs.cfg.SplitClients {
		return "@dagger.io/core"
	}
	return funcs.coreImportSpec()
}

// coreImportSpec is where a client file imports core types and values from: the
// @dagger.io/dagger package, aliased to the vendored library's sdk/ directory.
func (funcs typescriptTemplateFuncs) coreImportSpec() string {
	if funcs.cfg.ModuleConfig != nil {
		return "@dagger.io/dagger"
	}
	return "./" + funcs.coreFile() + ".js"
}

// siblingImportSpec is where a client file imports another module's types from.
// A module client reaches a sibling through its own package specifier
// (@dagger.io/<module>) — the same name a user writes and the tsconfig/import-map
// alias resolves — so the clients are forward-compatible with being published
// one package per module. A standalone client keeps its siblings relative, since
// they share one package directory.
func (funcs typescriptTemplateFuncs) siblingImportSpec(owner string) string {
	if funcs.cfg.ModuleConfig != nil {
		return "@dagger.io/" + funcs.depFileName(owner)
	}
	return "./" + funcs.depFileName(owner) + ".gen.js"
}

// clientImports plans a per-module client file's imports of the types it does
// not own: each referenced type resolves to the specifier of the file that
// declares it — the core library for core types, a sibling <module>.gen file
// otherwise. selfName is the module the file is rendered for; its own types are
// declared locally and never imported. The import direction is strictly module
// file -> core, so no ESM cycle; a sibling value import is only ever
// dereferenced inside a method body, after both files have evaluated, so a
// mutual reference between two modules is safe too.
func (funcs typescriptTemplateFuncs) clientImports(fileTypes []*introspection.Type, selfName string) ([]ClientImport, error) {
	if funcs.fullSchema == nil {
		return nil, nil
	}

	referenced := funcs.collectReferencedNames(fileTypes)
	funcs.addLegacyIDRefs(fileTypes, referenced)

	coreSpec := funcs.clientCoreImport()
	type group struct {
		values map[string]struct{}
		types  map[string]struct{}
	}
	groups := map[string]*group{}
	groupFor := func(spec string) *group {
		g, ok := groups[spec]
		if !ok {
			g = &group{values: map[string]struct{}{}, types: map[string]struct{}{}}
			groups[spec] = g
		}
		return g
	}
	// ownerSpec resolves a type to the import specifier of the file that
	// declares it, or "" when the type is the rendered module's own and needs
	// no import.
	ownerSpec := func(t *introspection.Type) string {
		owner := typeOwner(t)
		switch {
		case owner == "":
			return coreSpec
		case isSameModule(owner, selfName):
			return ""
		default:
			return funcs.siblingImportSpec(owner)
		}
	}

	for name := range referenced {
		// The Float scalar is the one builtin that renders as a TS alias
		// (`float`) declared in the core file rather than a native type, so it
		// is imported from there.
		if introspection.Scalar(name) == introspection.ScalarFloat {
			groupFor(coreSpec).types["float"] = struct{}{}
			continue
		}
		t := funcs.fullSchema.Types.Get(name)
		if t == nil || !funcs.isExportableType(t) {
			continue
		}
		spec := ownerSpec(t)
		if spec == "" {
			continue
		}
		if t.Kind == introspection.TypeKindObject {
			// A value import covers both `new X(ctx)` in bodies and X used as
			// a signature type. A fieldless object never renders a class, so
			// there is nothing to import for it.
			if len(t.Fields) > 0 {
				groupFor(spec).values[funcs.exportedTypeName(t)] = struct{}{}
			}
			continue
		}
		groupFor(spec).types[funcs.exportedTypeName(t)] = struct{}{}
	}

	// Enum converters, imported only in the direction actually used
	// (NameToValue for enum return values, ValueToName for enum arguments) so
	// the import is never unused. A converter is declared beside its enum, in
	// the enum owner's file.
	addEnumConverters := func(ref *introspection.TypeRef, suffix string) error {
		for ; ref != nil; ref = ref.OfType {
			if ref.Name == "" {
				continue
			}
			t := funcs.fullSchema.Types.Get(ref.Name)
			if t == nil || t.Kind != introspection.TypeKindEnum || !funcs.isExportableType(t) {
				continue
			}
			spec := ownerSpec(t)
			if spec == "" {
				continue
			}
			name, err := funcs.pascalCase(t.Name)
			if err != nil {
				return err
			}
			groupFor(spec).values[name+suffix] = struct{}{}
		}
		return nil
	}
	for _, t := range fileTypes {
		for _, f := range t.Fields {
			// The interface is a type import. The class that loads its ID
			// must also be available at runtime.
			if name := generator.IDHandleType(*f); name != "" {
				if target := funcs.fullSchema.Types.Get(name); target != nil && funcs.isInterface(target) {
					if spec := ownerSpec(target); spec != "" {
						groupFor(spec).values["_"+funcs.exportedTypeName(target)+"Client"] = struct{}{}
					}
				}
			}
			if err := addEnumConverters(f.TypeRef, "NameToValue"); err != nil {
				return nil, err
			}
			for _, a := range f.Args {
				if err := addEnumConverters(a.TypeRef, "ValueToName"); err != nil {
					return nil, err
				}
			}
		}
	}

	specs := make([]string, 0, len(groups))
	for spec := range groups {
		specs = append(specs, spec)
	}
	sort.Slice(specs, func(i, j int) bool {
		if (specs[i] == coreSpec) != (specs[j] == coreSpec) {
			return specs[i] == coreSpec
		}
		return specs[i] < specs[j]
	})

	out := make([]ClientImport, 0, len(specs))
	for _, spec := range specs {
		g := groups[spec]
		out = append(out, ClientImport{
			From:   spec,
			Values: sortedNames(g.values),
			Types:  sortedNames(g.types),
		})
	}
	return out, nil
}

func sortedNames(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// LoaderFile is one generated client file the entrypoint loader imports, with
// the object classes it contributes to the type-name map.
type LoaderFile struct {
	// Alias is the namespace binding the loader imports the file under.
	Alias string
	// From is the specifier the loader imports the file from: the package for
	// the core library, a relative sibling for each module client (the loader
	// sits under clients/ beside them).
	From    string
	Entries []LoaderEntry
}

// LoaderEntry maps one schema type name to the class its owning file exports —
// the two differ when formatName renames a reserved word (e.g. Module ->
// Module_).
type LoaderEntry struct {
	TypeName  string
	ClassName string
}

// clientFileSpec is where a generated file sitting beside the module clients —
// the loader, the compat shim — imports one of them from.
//
// Packaged clients are reached by relative path, not by package name: both
// readers must resolve every client at dispatch time, and a client package the
// module has not installed (the default self client) has no node_modules entry
// to resolve a bare specifier through. A flat client is reached through its own
// @dagger.io/<module> specifier, resolved by the tsconfig/import-map alias.
func (funcs typescriptTemplateFuncs) clientFileSpec(owner string) string {
	if funcs.cfg.ModuleConfig != nil && funcs.cfg.ModuleConfig.PackagedClients {
		return "./" + funcs.depFileName(owner) + "/" + funcs.depFileName(owner) + ".gen.js"
	}
	return funcs.siblingImportSpec(owner)
}

// loaderFiles enumerates, per generated module client file, the object classes
// the entrypoint loader can instantiate from an ID: every exportable object
// type with fields, keyed by its schema type name. The map is explicit rather
// than searched so two modules exporting the same class name cannot resolve by
// import order. The loader is generated only for module codegen, and the module
// clients are relative siblings.
//
// Core types are left out on purpose: the loader resolves them on the library
// itself at run time. Listed here they would name whatever the engine serves at
// generation, and a core type the engine gained since the library was built
// would put a class in the map that the library beside it does not export.
func (funcs typescriptTemplateFuncs) loaderFiles() ([]LoaderFile, error) {
	if funcs.fullSchema == nil {
		return nil, nil
	}

	byOwner := map[string][]LoaderEntry{}
	for _, t := range funcs.fullSchema.Types {
		if t.Kind != introspection.TypeKindObject || len(t.Fields) == 0 || !funcs.isExportableType(t) {
			continue
		}
		owner := typeOwner(t)
		if owner == "" {
			continue
		}
		byOwner[owner] = append(byOwner[owner], LoaderEntry{
			TypeName:  t.Name,
			ClassName: funcs.exportedTypeName(t),
		})
	}

	owners := make([]string, 0, len(byOwner))
	for owner := range byOwner {
		owners = append(owners, owner)
	}
	sort.Strings(owners)

	out := make([]LoaderFile, 0, len(owners))
	for _, owner := range owners {
		entries := byOwner[owner]
		sort.Slice(entries, func(a, b int) bool { return entries[a].TypeName < entries[b].TypeName })
		// "__core" is the library's alias, so a module named "core"
		// ("__modCore") cannot collide with it.
		alias, err := funcs.clientAlias("__mod", owner)
		if err != nil {
			return nil, err
		}
		out = append(out, LoaderFile{
			Alias:   alias,
			From:    funcs.clientFileSpec(owner),
			Entries: entries,
		})
	}
	return out, nil
}

// clientAlias is the local name a generated file imports a module's client
// under: prefix, then the engine's PascalCase styling of the module's file
// name (Identifiers).
func (funcs typescriptTemplateFuncs) clientAlias(prefix, module string) (string, error) {
	name, err := funcs.ids.Pascal(funcs.depFileName(module))
	if err != nil {
		return "", err
	}
	return prefix + name, nil
}

// CompatClient is one module client the compat shim puts back on the core
// `dag`, so pre-1.0 source written as `dag.<module>()` keeps resolving.
type CompatClient struct {
	// Module is the module's name as the schema records it.
	Module string
	// Package is the specifier a 1.0 caller imports instead, named in the
	// deprecation note. Always the bare @dagger.io/<module> name the user would
	// write — not From, which is how the shim itself reaches the file.
	Package string
	// From is where the shim imports this client's dag from.
	From string
	// DagAlias is the local name that dag is bound to, one per module.
	DagAlias string
	// Fields are the client's root fields that get a core `dag` method: every
	// one it contributes to Query, minus the skips (see compatClients).
	Fields []*introspection.Field
}

// compatClients enumerates the module clients the compat shim re-attaches to
// the core Client, with the root fields each contributes.
//
// Two kinds of field are skipped, and both are reachable through the module's
// own client either way:
//
//   - a name that is a TS keyword, matching what _client.ts.gtpl already does
//     for its top-level functions — a keyword cannot be a member name here
//     either;
//   - a name a core Query field already has, because the shim would otherwise
//     replace a core method on Client.prototype with a module's.
//
// A module left with no installable field is dropped entirely: there is nothing
// to attach, so its dag is not imported either.
func (funcs typescriptTemplateFuncs) compatClients() ([]CompatClient, error) {
	if funcs.fullSchema == nil {
		return nil, nil
	}
	// The loader imports the shim for its side effect behind `if CompatClients`,
	// so this is also what stops it importing a file that was never rendered.
	if funcs.cfg.SplitClients {
		return nil, nil
	}

	coreFields := funcs.coreRootFieldNames()

	var out []CompatClient
	for _, module := range funcs.dependencyNames() {
		root := funcs.rootClientType(funcs.fullSchema.Include(module).Types)
		if root == nil {
			continue
		}
		var fields []*introspection.Field
		for _, field := range root.Fields {
			if funcs.isKeyword(field.Name) {
				continue
			}
			if _, core := coreFields[field.Name]; core {
				continue
			}
			fields = append(fields, field)
		}
		if len(fields) == 0 {
			continue
		}
		alias, err := funcs.clientAlias("__dag", module)
		if err != nil {
			return nil, err
		}
		out = append(out, CompatClient{
			Module:   module,
			Package:  "@dagger.io/" + funcs.depFileName(module),
			From:     funcs.clientFileSpec(module),
			DagAlias: alias,
			Fields:   fields,
		})
	}
	return out, nil
}

// coreRootFieldNames returns the root fields core declares itself — the ones
// already on the core Client, which a module's field may not shadow.
func (funcs typescriptTemplateFuncs) coreRootFieldNames() map[string]struct{} {
	names := map[string]struct{}{}
	for _, t := range funcs.fullSchema.Types {
		if !funcs.isExtendableType(t) {
			continue
		}
		for _, field := range t.Fields {
			if sm := field.Directives.SourceMap(); sm != nil && sm.Module != "" {
				continue
			}
			names[field.Name] = struct{}{}
		}
	}
	return names
}

// compatFile is the compat shim's filename as its one importer, the loader,
// spells it: the two are generated into the same directory in both layouts.
func (funcs typescriptTemplateFuncs) compatFile() string {
	return "compat.gen.js"
}

// compatOptsName is the options type a root field's optional arguments render
// as, declared beside the field's own Client in the module's client file.
func (funcs typescriptTemplateFuncs) compatOptsName(field *introspection.Field) (string, error) {
	name, err := funcs.pascalCase(field.Name)
	if err != nil {
		return "", err
	}
	return generator.QueryStructClientName + name + "Opts", nil
}

// compatImports plans the compat shim's type imports: everything the re-attached
// signatures name, resolved to the file that declares it.
//
// All type-only. The shim's own statements construct nothing — it declares the
// signatures and installs delegating methods — so every name here appears in a
// type position, and a type-only import cannot add a runtime edge to a client
// the shim is already importing a value from.
func (funcs typescriptTemplateFuncs) compatImports() ([]ClientImport, error) {
	clients, err := funcs.compatClients()
	if err != nil || len(clients) == 0 {
		return nil, err
	}

	coreSpec := funcs.coreImportSpec()
	groups := map[string]map[string]struct{}{}
	add := func(spec, name string) {
		if groups[spec] == nil {
			groups[spec] = map[string]struct{}{}
		}
		groups[spec][name] = struct{}{}
	}

	for _, client := range clients {
		// A field's optional arguments are named by its Client<Field>Opts type
		// rather than one by one, so that is what the signature references —
		// and only the field's own client file declares it, a synthesized type
		// no schema walk reaches. Its members' types are that file's import
		// problem, which is why the walk below sees required arguments only.
		signatures := make([]*introspection.Field, 0, len(client.Fields))
		for _, field := range client.Fields {
			if len(funcs.getOptionalArgs(field.Args)) > 0 {
				name, err := funcs.compatOptsName(field)
				if err != nil {
					return nil, err
				}
				add(client.From, name)
			}
			trimmed := *field
			trimmed.Args = funcs.getRequiredArgs(field.Args)
			signatures = append(signatures, &trimmed)
		}

		// Wrapping them in a throwaway type reuses the same walk the client
		// files plan their imports with, so the shim cannot disagree with them
		// about what a signature references.
		holder := []*introspection.Type{{Kind: introspection.TypeKindObject, Fields: signatures}}
		referenced := funcs.collectReferencedNames(holder)
		funcs.addLegacyIDRefs(holder, referenced)
		for name := range referenced {
			if introspection.Scalar(name) == introspection.ScalarFloat {
				add(coreSpec, "float")
				continue
			}
			t := funcs.fullSchema.Types.Get(name)
			if t == nil || !funcs.isExportableType(t) {
				continue
			}
			owner := typeOwner(t)
			if owner == "" {
				add(coreSpec, funcs.exportedTypeName(t))
				continue
			}
			add(funcs.clientFileSpec(owner), funcs.exportedTypeName(t))
		}
	}

	specs := make([]string, 0, len(groups))
	for spec := range groups {
		specs = append(specs, spec)
	}
	sort.Slice(specs, func(i, j int) bool {
		if (specs[i] == coreSpec) != (specs[j] == coreSpec) {
			return specs[i] == coreSpec
		}
		return specs[i] < specs[j]
	})

	out := make([]ClientImport, 0, len(specs))
	for _, spec := range specs {
		out = append(out, ClientImport{From: spec, Types: sortedNames(groups[spec])})
	}
	return out, nil
}

// rootClientType returns the extendable root type (Query) among the file's
// types; its module-contributed fields become the file's own Client class.
func (funcs typescriptTemplateFuncs) rootClientType(types []*introspection.Type) *introspection.Type {
	for _, t := range types {
		if funcs.isExtendableType(t) {
			return t
		}
	}
	return nil
}

// exportedTypeName returns the TS identifier under which a type is exported,
// matching the per-kind naming used by the templates: objects go through
// QueryToClient+FormatName, interfaces/inputs through FormatName, while scalars
// and enums keep their raw schema name.
func (funcs typescriptTemplateFuncs) exportedTypeName(t *introspection.Type) string {
	switch t.Kind {
	case introspection.TypeKindObject:
		return funcs.formatName(funcs.queryToClient(t.Name))
	case introspection.TypeKindInterface, introspection.TypeKindInputObject:
		return funcs.formatName(t.Name)
	default:
		return t.Name
	}
}
