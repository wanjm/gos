package astinfo

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/wanjm/gos/astbasic"
	"github.com/wanjm/gos/basic"
)

const goClientFileName = "gos_client.gen.go"

// GoClientGen exports server contracts for consumption by another Go project.
// It writes annotated RPC interfaces and the transitive DTO type closure.
type GoClientGen struct{}

// NewGoClientGen creates the project-level Go client exporter.
// It returns a stateless generator configured through Generation.GoPath.
func NewGoClientGen() *GoClientGen {
	return &GoClientGen{}
}

// GenerateCode exports the configured Go client package.
// It reports validation failures without replacing the previous generated file.
func (g *GoClientGen) GenerateCode(mp *MainProject) {
	if err := g.generate(mp); err != nil {
		fmt.Printf("go client export failed: %v\n", err)
	}
}

// generate validates, renders, and atomically writes one client contract file.
// It keeps all work in memory until formatting succeeds.
func (g *GoClientGen) generate(mp *MainProject) error {
	outDir := strings.TrimSpace(mp.Cfg.Generation.GoPath)
	if outDir == "" {
		return nil
	}
	outDir = filepath.Clean(outDir)
	packageName := filepath.Base(outDir)
	if !validPackageName(packageName) {
		return fmt.Errorf("Generation.GoPath base name %q is not a valid Go package name", packageName)
	}
	host := "Get" + astbasic.Capitalize(packageName) + "Host()"
	exporter, err := newGoClientExporter(mp, packageName, host)
	if err != nil {
		return err
	}
	content, err := exporter.render()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(outDir) {
		outDir = filepath.Join(basic.Argument.SourcePath, outDir)
	}
	return writeGeneratedFile(filepath.Join(outDir, goClientFileName), content)
}

type goClientSource struct {
	pkgPath  string
	pkgName  string
	filename string
	imports  map[string]string
}

type goClientTypeDecl struct {
	source *goClientSource
	spec   *ast.TypeSpec
}

type goClientConstDecl struct {
	source *goClientSource
	decl   *ast.GenDecl
}

type goClientService struct {
	structType *Struct
	clientType string
}

type goClientExporter struct {
	mp             *MainProject
	packageName    string
	host           string
	decls          map[string]*goClientTypeDecl
	selected       map[string]*goClientTypeDecl
	targetNames    map[string]string
	consts         []*goClientConstDecl
	services       []*goClientService
	external       map[string]string
	importAliases  map[string]string
	reservedNames  map[string]bool
	localModule    string
	collectingDone bool
}

// newGoClientExporter indexes source declarations and gathers exported services.
// It prepares deterministic lookup tables without writing output.
func newGoClientExporter(mp *MainProject, packageName, host string) (*goClientExporter, error) {
	e := &goClientExporter{
		mp:            mp,
		packageName:   packageName,
		host:          strings.TrimSpace(host),
		decls:         make(map[string]*goClientTypeDecl),
		selected:      make(map[string]*goClientTypeDecl),
		targetNames:   make(map[string]string),
		external:      make(map[string]string),
		importAliases: make(map[string]string),
		reservedNames: make(map[string]bool),
		localModule:   mp.CurrentProject.ModPath,
	}
	if err := e.indexDeclarations(); err != nil {
		return nil, err
	}
	if err := e.collectServices(); err != nil {
		return nil, err
	}
	return e, nil
}

// indexDeclarations records local type and const declarations with file imports.
// It scans source ASTs so emitted declarations retain exact Go syntax.
func (e *goClientExporter) indexDeclarations() error {
	var pkgNames []string
	for pkgPath := range e.mp.Packages {
		if e.isLocalPackage(pkgPath) {
			pkgNames = append(pkgNames, pkgPath)
		}
	}
	sort.Strings(pkgNames)
	for _, pkgPath := range pkgNames {
		pkg := e.mp.Packages[pkgPath]
		var filenames []string
		for filename := range pkg.Files {
			if !strings.HasSuffix(filename, "_test.go") {
				filenames = append(filenames, filename)
			}
		}
		sort.Strings(filenames)
		for _, filename := range filenames {
			file := pkg.Files[filename]
			source, err := newGoClientSource(e.mp, pkgPath, pkg.Name, filename, file)
			if err != nil {
				return err
			}
			for _, decl := range file.Decls {
				gen, ok := decl.(*ast.GenDecl)
				if !ok {
					continue
				}
				switch gen.Tok {
				case token.TYPE:
					for _, rawSpec := range gen.Specs {
						spec := rawSpec.(*ast.TypeSpec)
						key := typeKey(pkgPath, spec.Name.Name)
						e.decls[key] = &goClientTypeDecl{source: source, spec: spec}
					}
				case token.CONST:
					e.consts = append(e.consts, &goClientConstDecl{source: source, decl: gen})
				}
			}
		}
	}
	return nil
}

// newGoClientSource captures package and import information for one parsed file.
// It rejects dot imports because selector rewriting cannot make them unambiguous.
func newGoClientSource(mp *MainProject, pkgPath, pkgName, filename string, file *ast.File) (*goClientSource, error) {
	source := &goClientSource{
		pkgPath:  pkgPath,
		pkgName:  pkgName,
		filename: filename,
		imports:  make(map[string]string),
	}
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid import %s", filename, spec.Path.Value)
		}
		alias := path.Base(importPath)
		if spec.Name != nil {
			alias = spec.Name.Name
		} else if imported := mp.Packages[importPath]; imported != nil && imported.Name != "" {
			alias = imported.Name
		}
		if alias == "." {
			return nil, fmt.Errorf("%s: dot imports are not supported by Go client export", filename)
		}
		if alias != "_" {
			source.imports[alias] = importPath
		}
	}
	return source, nil
}

// collectServices validates server methods and gathers their contract types.
// It maps servlet receivers to srpc and restful receivers to restrpc.
func (e *goClientExporter) collectServices() error {
	var pkgNames []string
	for pkgPath := range e.mp.Packages {
		if e.isLocalPackage(pkgPath) {
			pkgNames = append(pkgNames, pkgPath)
		}
	}
	sort.Strings(pkgNames)
	for _, pkgPath := range pkgNames {
		pkg := e.mp.Packages[pkgPath]
		var structNames []string
		for name := range pkg.Structs {
			structNames = append(structNames, name)
		}
		sort.Strings(structNames)
		for _, name := range structNames {
			service := pkg.Structs[name]
			clientType := ""
			switch service.Comment.serverType {
			case Servlet:
				clientType = Srpc
			case "restful":
				clientType = Restrpc
			default:
				continue
			}
			if len(service.MethodManager.Server) == 0 {
				continue
			}
			if !ast.IsExported(service.StructName) {
				return fmt.Errorf("%s: service %s must be exported", service.GoSource.Path, service.StructName)
			}
			interfaceName := service.StructName + "Client"
			if previous, exists := e.targetNames[interfaceName]; exists {
				return fmt.Errorf("generated interface %s collides between %s and %s", interfaceName, previous, service.IDName())
			}
			e.targetNames[interfaceName] = service.IDName()
			e.reservedNames[interfaceName] = true
			methods := append([]*Method(nil), service.MethodManager.Server...)
			sort.Slice(methods, func(i, j int) bool {
				return methods[i].Name < methods[j].Name
			})
			for _, method := range methods {
				if err := e.collectMethod(service, clientType, method); err != nil {
					return err
				}
			}
			e.services = append(e.services, &goClientService{structType: service, clientType: clientType})
		}
	}
	if len(e.services) == 0 {
		e.collectingDone = true
		return nil
	}
	if err := e.collectTypedConstants(); err != nil {
		return err
	}
	e.buildImportAliases()
	e.collectingDone = true
	return nil
}

// collectMethod checks one exported RPC-compatible method signature.
// It adds request and response type dependencies to the DTO closure.
func (e *goClientExporter) collectMethod(service *Struct, clientType string, method *Method) error {
	location := method.GoSource.Path + ":" + method.Name
	if !ast.IsExported(method.Name) {
		return fmt.Errorf("%s: client method must be exported", location)
	}
	params := method.funcDecl.Type.Params
	if params == nil || expandedFieldCount(params.List) < 1 || expandedFieldCount(params.List) > 2 {
		return fmt.Errorf("%s: signature must have context.Context and at most one request", location)
	}
	paramFields, err := expandedFields(params.List)
	if err != nil {
		return fmt.Errorf("%s: %w", location, err)
	}
	if !isContextType(paramFields[0].Type, method.GoSource) {
		return fmt.Errorf("%s: first parameter must be context.Context", location)
	}
	results := method.funcDecl.Type.Results
	if results == nil {
		return fmt.Errorf("%s: signature must end with error", location)
	}
	resultFields, err := expandedFields(results.List)
	if err != nil {
		return fmt.Errorf("%s: %w", location, err)
	}
	if len(resultFields) < 1 || len(resultFields) > 2 || !isErrorType(resultFields[len(resultFields)-1].Type) {
		return fmt.Errorf("%s: signature must return error or (response, error)", location)
	}
	if clientType == Srpc && method.Comment.Method != "" && method.Comment.Method != POST {
		return fmt.Errorf("%s: servlet export supports POST only, got %s", location, method.Comment.Method)
	}
	source := sourceFromGosource(method.GoSource)
	e.addExternal("context", "context")
	if len(paramFields) == 2 {
		if err := e.collectExpr(paramFields[1].Type, source, nil); err != nil {
			return fmt.Errorf("%s request: %w", location, err)
		}
	}
	if len(resultFields) == 2 {
		if err := e.collectExpr(resultFields[0].Type, source, nil); err != nil {
			return fmt.Errorf("%s response: %w", location, err)
		}
	}
	return nil
}

// collectExpr traverses one type or constant expression for local dependencies.
// It records external imports and recursively selects project-local named types.
func (e *goClientExporter) collectExpr(expr ast.Expr, source *goClientSource, typeParams map[string]bool) error {
	switch value := expr.(type) {
	case *ast.Ident:
		if isPredeclared(value.Name) || typeParams[value.Name] {
			return nil
		}
		decl := e.decls[typeKey(source.pkgPath, value.Name)]
		if decl == nil {
			return fmt.Errorf("%s: cannot resolve local type %s", source.filename, value.Name)
		}
		return e.collectType(decl)
	case *ast.SelectorExpr:
		pkgIdent, ok := value.X.(*ast.Ident)
		if !ok {
			return fmt.Errorf("%s: unsupported selector expression", source.filename)
		}
		importPath := source.imports[pkgIdent.Name]
		if importPath == "" {
			return fmt.Errorf("%s: cannot resolve import alias %s", source.filename, pkgIdent.Name)
		}
		if e.isLocalPackage(importPath) {
			decl := e.decls[typeKey(importPath, value.Sel.Name)]
			if decl == nil {
				return fmt.Errorf("%s: cannot resolve local type %s.%s", source.filename, pkgIdent.Name, value.Sel.Name)
			}
			return e.collectType(decl)
		}
		e.addExternal(importPath, pkgIdent.Name)
	case *ast.StarExpr:
		return e.collectExpr(value.X, source, typeParams)
	case *ast.ArrayType:
		if value.Len != nil {
			if err := e.collectConstExpr(value.Len, source); err != nil {
				return err
			}
		}
		return e.collectExpr(value.Elt, source, typeParams)
	case *ast.MapType:
		if err := e.collectExpr(value.Key, source, typeParams); err != nil {
			return err
		}
		return e.collectExpr(value.Value, source, typeParams)
	case *ast.ChanType:
		return e.collectExpr(value.Value, source, typeParams)
	case *ast.Ellipsis:
		return e.collectExpr(value.Elt, source, typeParams)
	case *ast.ParenExpr:
		return e.collectExpr(value.X, source, typeParams)
	case *ast.IndexExpr:
		if err := e.collectExpr(value.X, source, typeParams); err != nil {
			return err
		}
		return e.collectExpr(value.Index, source, typeParams)
	case *ast.IndexListExpr:
		if err := e.collectExpr(value.X, source, typeParams); err != nil {
			return err
		}
		for _, index := range value.Indices {
			if err := e.collectExpr(index, source, typeParams); err != nil {
				return err
			}
		}
	case *ast.StructType:
		for _, field := range value.Fields.List {
			if !fieldIsExported(field) {
				continue
			}
			if err := e.collectExpr(field.Type, source, typeParams); err != nil {
				return err
			}
		}
	case *ast.InterfaceType:
		for _, field := range value.Methods.List {
			if err := e.collectExpr(field.Type, source, typeParams); err != nil {
				return err
			}
		}
	case *ast.FuncType:
		if err := e.collectFieldList(value.TypeParams, source, typeParams); err != nil {
			return err
		}
		if err := e.collectFieldList(value.Params, source, typeParams); err != nil {
			return err
		}
		return e.collectFieldList(value.Results, source, typeParams)
	case *ast.BasicLit:
		return nil
	case *ast.UnaryExpr:
		return e.collectExpr(value.X, source, typeParams)
	case *ast.BinaryExpr:
		if err := e.collectExpr(value.X, source, typeParams); err != nil {
			return err
		}
		return e.collectExpr(value.Y, source, typeParams)
	case *ast.CallExpr:
		if err := e.collectExpr(value.Fun, source, typeParams); err != nil {
			return err
		}
		for _, arg := range value.Args {
			if err := e.collectExpr(arg, source, typeParams); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("%s: unsupported expression %T", source.filename, expr)
	}
	return nil
}

// collectFieldList traverses field types while respecting generic parameters.
// It extends the type-parameter scope before collecting constraints and fields.
func (e *goClientExporter) collectFieldList(fields *ast.FieldList, source *goClientSource, inherited map[string]bool) error {
	if fields == nil {
		return nil
	}
	typeParams := cloneNameSet(inherited)
	for _, field := range fields.List {
		for _, name := range field.Names {
			typeParams[name.Name] = true
		}
	}
	for _, field := range fields.List {
		if err := e.collectExpr(field.Type, source, typeParams); err != nil {
			return err
		}
	}
	return nil
}

// collectType adds one exported local declaration and its dependencies.
// It rejects target-package name collisions instead of silently renaming types.
func (e *goClientExporter) collectType(decl *goClientTypeDecl) error {
	key := typeKey(decl.source.pkgPath, decl.spec.Name.Name)
	if e.selected[key] != nil {
		return nil
	}
	if !ast.IsExported(decl.spec.Name.Name) {
		return fmt.Errorf("%s: required type %s must be exported", decl.source.filename, decl.spec.Name.Name)
	}
	if previous, exists := e.targetNames[decl.spec.Name.Name]; exists && previous != key {
		return fmt.Errorf("target type %s collides between %s and %s", decl.spec.Name.Name, previous, key)
	}
	e.selected[key] = decl
	e.targetNames[decl.spec.Name.Name] = key
	e.reservedNames[decl.spec.Name.Name] = true
	typeParams := make(map[string]bool)
	if decl.spec.TypeParams != nil {
		for _, field := range decl.spec.TypeParams.List {
			for _, name := range field.Names {
				typeParams[name.Name] = true
			}
		}
		if err := e.collectFieldList(decl.spec.TypeParams, decl.source, typeParams); err != nil {
			return err
		}
	}
	return e.collectExpr(decl.spec.Type, decl.source, typeParams)
}

// collectTypedConstants selects const blocks explicitly typed with copied types.
// It keeps complete blocks so inherited expressions and iota values remain stable.
func (e *goClientExporter) collectTypedConstants() error {
	for _, item := range e.consts {
		selected := false
		for _, rawSpec := range item.decl.Specs {
			spec := rawSpec.(*ast.ValueSpec)
			if spec.Type != nil && e.exprReferencesSelected(spec.Type, item.source) {
				selected = true
				break
			}
		}
		if !selected {
			continue
		}
		for _, rawSpec := range item.decl.Specs {
			spec := rawSpec.(*ast.ValueSpec)
			for _, name := range spec.Names {
				if name.Name == "_" {
					continue
				}
				key := item.source.pkgPath + ".const." + name.Name
				if previous, exists := e.targetNames[name.Name]; exists && previous != key {
					return fmt.Errorf("target identifier %s collides between %s and %s", name.Name, previous, key)
				}
				e.targetNames[name.Name] = key
				e.reservedNames[name.Name] = true
			}
			if spec.Type != nil {
				if err := e.collectExpr(spec.Type, item.source, nil); err != nil {
					return fmt.Errorf("%s const type: %w", item.source.filename, err)
				}
			}
			for _, value := range spec.Values {
				if err := e.collectConstExpr(value, item.source); err != nil {
					return fmt.Errorf("%s const value: %w", item.source.filename, err)
				}
			}
		}
	}
	return nil
}

// collectConstExpr records imports and type conversions used by constant values.
// Plain identifiers are constants, while calls may introduce named type dependencies.
func (e *goClientExporter) collectConstExpr(expr ast.Expr, source *goClientSource) error {
	switch value := expr.(type) {
	case *ast.Ident, *ast.BasicLit:
		return nil
	case *ast.SelectorExpr:
		pkgIdent, ok := value.X.(*ast.Ident)
		if !ok {
			return fmt.Errorf("%s: unsupported constant selector", source.filename)
		}
		importPath := source.imports[pkgIdent.Name]
		if importPath == "" {
			return fmt.Errorf("%s: cannot resolve import alias %s", source.filename, pkgIdent.Name)
		}
		if !e.isLocalPackage(importPath) {
			e.addExternal(importPath, pkgIdent.Name)
		}
		return nil
	case *ast.ParenExpr:
		return e.collectConstExpr(value.X, source)
	case *ast.UnaryExpr:
		return e.collectConstExpr(value.X, source)
	case *ast.BinaryExpr:
		if err := e.collectConstExpr(value.X, source); err != nil {
			return err
		}
		return e.collectConstExpr(value.Y, source)
	case *ast.CallExpr:
		if err := e.collectExpr(value.Fun, source, nil); err != nil {
			return err
		}
		for _, arg := range value.Args {
			if err := e.collectConstExpr(arg, source); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("%s: unsupported constant expression %T", source.filename, expr)
	}
}

// exprReferencesSelected reports whether an expression names a selected local type.
// It resolves both same-package identifiers and imported project selectors.
func (e *goClientExporter) exprReferencesSelected(expr ast.Expr, source *goClientSource) bool {
	switch value := expr.(type) {
	case *ast.Ident:
		return e.selected[typeKey(source.pkgPath, value.Name)] != nil
	case *ast.SelectorExpr:
		pkgIdent, ok := value.X.(*ast.Ident)
		if !ok {
			return false
		}
		return e.selected[typeKey(source.imports[pkgIdent.Name], value.Sel.Name)] != nil
	case *ast.StarExpr:
		return e.exprReferencesSelected(value.X, source)
	case *ast.ArrayType:
		return e.exprReferencesSelected(value.Elt, source)
	case *ast.IndexExpr:
		return e.exprReferencesSelected(value.X, source)
	case *ast.IndexListExpr:
		return e.exprReferencesSelected(value.X, source)
	}
	return false
}

// render builds and formats the complete generated Go source.
// It emits declarations before interfaces and uses deterministic ordering.
func (e *goClientExporter) render() ([]byte, error) {
	if !e.collectingDone {
		return nil, fmt.Errorf("Go client exporter was not fully collected")
	}
	var body strings.Builder
	body.WriteString("// Code generated by github.com/wanjm/gos DO NOT EDIT.\n")
	fmt.Fprintf(&body, "package %s\n\n", e.packageName)
	e.writeImports(&body)

	var typeKeys []string
	for key := range e.selected {
		typeKeys = append(typeKeys, key)
	}
	sort.Strings(typeKeys)
	for _, key := range typeKeys {
		if err := e.writeType(&body, e.selected[key]); err != nil {
			return nil, err
		}
		body.WriteString("\n")
	}
	if err := e.writeConstants(&body); err != nil {
		return nil, err
	}
	for _, service := range e.services {
		if err := e.writeService(&body, service); err != nil {
			return nil, err
		}
		body.WriteString("\n")
	}
	formatted, err := format.Source([]byte(body.String()))
	if err != nil {
		return nil, fmt.Errorf("format generated Go client: %w\n%s", err, body.String())
	}
	return formatted, nil
}

// writeImports emits stable aliases for all external package references.
// It omits the import block when the generated contract needs no imports.
func (e *goClientExporter) writeImports(body *strings.Builder) {
	var paths []string
	for importPath := range e.importAliases {
		paths = append(paths, importPath)
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return
	}
	body.WriteString("import (\n")
	for _, importPath := range paths {
		fmt.Fprintf(body, "\t%s %q\n", e.importAliases[importPath], importPath)
	}
	body.WriteString(")\n\n")
}

// writeType emits one copied named type with rewritten local references.
// It preserves the exact underlying type syntax and struct tags.
func (e *goClientExporter) writeType(body *strings.Builder, decl *goClientTypeDecl) error {
	if doc := cleanDoc(decl.spec.Doc); doc != "" {
		for _, line := range strings.Split(doc, "\n") {
			fmt.Fprintf(body, "// %s\n", line)
		}
	}
	fmt.Fprintf(body, "type %s", decl.spec.Name.Name)
	if decl.spec.TypeParams != nil {
		fields, err := e.rewriteFieldList(decl.spec.TypeParams, decl.source, true)
		if err != nil {
			return err
		}
		text, err := printFieldList(fields, "[", "]")
		if err != nil {
			return err
		}
		body.WriteString(text)
	}
	if decl.spec.Assign.IsValid() {
		body.WriteString(" =")
	}
	rewritten, err := e.rewriteExpr(decl.spec.Type, decl.source)
	if err != nil {
		return err
	}
	text, err := printNode(rewritten)
	if err != nil {
		return err
	}
	fmt.Fprintf(body, " %s\n", text)
	return nil
}

// writeConstants emits selected typed enum blocks.
// It strips source annotations while retaining names, values, and iota layout.
func (e *goClientExporter) writeConstants(body *strings.Builder) error {
	for _, item := range e.consts {
		selected := false
		for _, rawSpec := range item.decl.Specs {
			spec := rawSpec.(*ast.ValueSpec)
			if spec.Type != nil && e.exprReferencesSelected(spec.Type, item.source) {
				selected = true
				break
			}
		}
		if !selected {
			continue
		}
		body.WriteString("const (\n")
		for _, rawSpec := range item.decl.Specs {
			spec := rawSpec.(*ast.ValueSpec)
			body.WriteString("\t")
			for i, name := range spec.Names {
				if i > 0 {
					body.WriteString(", ")
				}
				body.WriteString(name.Name)
			}
			if spec.Type != nil {
				rewritten, err := e.rewriteExpr(spec.Type, item.source)
				if err != nil {
					return err
				}
				text, err := printNode(rewritten)
				if err != nil {
					return err
				}
				body.WriteString(" " + text)
			}
			if len(spec.Values) > 0 {
				body.WriteString(" = ")
				for i, value := range spec.Values {
					if i > 0 {
						body.WriteString(", ")
					}
					rewritten, err := e.rewriteExpr(value, item.source)
					if err != nil {
						return err
					}
					text, err := printNode(rewritten)
					if err != nil {
						return err
					}
					body.WriteString(text)
				}
			}
			body.WriteString("\n")
		}
		body.WriteString(")\n\n")
	}
	return nil
}

// writeService emits one annotated RPC client interface.
// It preserves method names and rewrites copied DTO references to local names.
func (e *goClientExporter) writeService(body *strings.Builder, service *goClientService) error {
	structType := service.structType
	interfaceName := structType.StructName + "Client"
	fmt.Fprintf(body, "// %s calls the exported %s endpoints.\n", interfaceName, structType.StructName)
	fmt.Fprintf(body, "// It exposes generated definitions for the target project's RPC client generator.\n")
	fmt.Fprintf(body, "// @gos type=%s; host=%s\n", service.clientType, e.host)
	fmt.Fprintf(body, "type %s interface {\n", interfaceName)
	methods := append([]*Method(nil), structType.MethodManager.Server...)
	sort.Slice(methods, func(i, j int) bool {
		return methods[i].Name < methods[j].Name
	})
	for _, method := range methods {
		fullURL := path.Join(structType.Comment.Url, method.Comment.Url)
		if !strings.HasPrefix(fullURL, "/") {
			fullURL = "/" + fullURL
		}
		fmt.Fprintf(body, "\t// %s calls the %s endpoint.\n", method.Name, fullURL)
		fmt.Fprintf(body, "\t// It sends the declared request and returns the endpoint response.\n")
		fmt.Fprintf(body, "\t// @gos url=%s", strconv.Quote(fullURL))
		if service.clientType == Restrpc {
			httpMethod := method.Comment.Method
			if httpMethod == "" {
				httpMethod = POST
			}
			fmt.Fprintf(body, "; method=%s", httpMethod)
		}
		body.WriteString("\n\t")
		body.WriteString(method.Name)
		signature, err := e.renderMethodSignature(method)
		if err != nil {
			return err
		}
		body.WriteString(signature)
		body.WriteString("\n")
	}
	body.WriteString("}\n")
	return nil
}

// renderMethodSignature rewrites one validated server signature for the target package.
// It keeps parameter names while dropping the receiver.
func (e *goClientExporter) renderMethodSignature(method *Method) (string, error) {
	source := sourceFromGosource(method.GoSource)
	params, err := e.rewriteFieldList(method.funcDecl.Type.Params, source, true)
	if err != nil {
		return "", err
	}
	results, err := e.rewriteFieldList(method.funcDecl.Type.Results, source, true)
	if err != nil {
		return "", err
	}
	paramText, err := printFieldList(params, "(", ")")
	if err != nil {
		return "", err
	}
	resultText, err := printFieldList(results, "(", ")")
	if err != nil {
		return "", err
	}
	return paramText + " " + resultText, nil
}

// rewriteExpr clones an expression and rewrites package selectors.
// Project-local selectors become local names and external selectors use stable aliases.
func (e *goClientExporter) rewriteExpr(expr ast.Expr, source *goClientSource) (ast.Expr, error) {
	text, err := printNode(expr)
	if err != nil {
		return nil, err
	}
	cloned, err := parser.ParseExpr(text)
	if err != nil {
		return nil, fmt.Errorf("%s: clone expression: %w", source.filename, err)
	}
	return e.rewriteClonedExpr(cloned, source)
}

// rewriteClonedExpr recursively transforms one cloned AST expression.
// It also removes unexported struct fields from copied DTO declarations.
func (e *goClientExporter) rewriteClonedExpr(expr ast.Expr, source *goClientSource) (ast.Expr, error) {
	switch value := expr.(type) {
	case *ast.Ident, *ast.BasicLit:
		return expr, nil
	case *ast.SelectorExpr:
		pkgIdent, ok := value.X.(*ast.Ident)
		if !ok {
			return nil, fmt.Errorf("%s: unsupported selector expression", source.filename)
		}
		importPath := source.imports[pkgIdent.Name]
		if e.isLocalPackage(importPath) {
			return ast.NewIdent(value.Sel.Name), nil
		}
		alias := e.importAliases[importPath]
		if alias == "" {
			return nil, fmt.Errorf("%s: missing generated import for %s", source.filename, importPath)
		}
		value.X = ast.NewIdent(alias)
		return value, nil
	case *ast.StarExpr:
		rewritten, err := e.rewriteClonedExpr(value.X, source)
		value.X = rewritten
		return value, err
	case *ast.ArrayType:
		if value.Len != nil {
			rewritten, err := e.rewriteClonedExpr(value.Len, source)
			if err != nil {
				return nil, err
			}
			value.Len = rewritten
		}
		rewritten, err := e.rewriteClonedExpr(value.Elt, source)
		value.Elt = rewritten
		return value, err
	case *ast.MapType:
		key, err := e.rewriteClonedExpr(value.Key, source)
		if err != nil {
			return nil, err
		}
		val, err := e.rewriteClonedExpr(value.Value, source)
		value.Key, value.Value = key, val
		return value, err
	case *ast.ChanType:
		rewritten, err := e.rewriteClonedExpr(value.Value, source)
		value.Value = rewritten
		return value, err
	case *ast.Ellipsis:
		rewritten, err := e.rewriteClonedExpr(value.Elt, source)
		value.Elt = rewritten
		return value, err
	case *ast.ParenExpr:
		rewritten, err := e.rewriteClonedExpr(value.X, source)
		value.X = rewritten
		return value, err
	case *ast.IndexExpr:
		base, err := e.rewriteClonedExpr(value.X, source)
		if err != nil {
			return nil, err
		}
		index, err := e.rewriteClonedExpr(value.Index, source)
		value.X, value.Index = base, index
		return value, err
	case *ast.IndexListExpr:
		base, err := e.rewriteClonedExpr(value.X, source)
		if err != nil {
			return nil, err
		}
		value.X = base
		for i, index := range value.Indices {
			rewritten, err := e.rewriteClonedExpr(index, source)
			if err != nil {
				return nil, err
			}
			value.Indices[i] = rewritten
		}
		return value, nil
	case *ast.StructType:
		fields, err := e.rewriteFieldList(value.Fields, source, false)
		value.Fields = fields
		return value, err
	case *ast.InterfaceType:
		fields, err := e.rewriteFieldList(value.Methods, source, false)
		value.Methods = fields
		return value, err
	case *ast.FuncType:
		typeParams, err := e.rewriteFieldList(value.TypeParams, source, true)
		if err != nil {
			return nil, err
		}
		params, err := e.rewriteFieldList(value.Params, source, true)
		if err != nil {
			return nil, err
		}
		results, err := e.rewriteFieldList(value.Results, source, true)
		value.TypeParams, value.Params, value.Results = typeParams, params, results
		return value, err
	case *ast.UnaryExpr:
		rewritten, err := e.rewriteClonedExpr(value.X, source)
		value.X = rewritten
		return value, err
	case *ast.BinaryExpr:
		left, err := e.rewriteClonedExpr(value.X, source)
		if err != nil {
			return nil, err
		}
		right, err := e.rewriteClonedExpr(value.Y, source)
		value.X, value.Y = left, right
		return value, err
	case *ast.CallExpr:
		fun, err := e.rewriteClonedExpr(value.Fun, source)
		if err != nil {
			return nil, err
		}
		value.Fun = fun
		for i, arg := range value.Args {
			rewritten, err := e.rewriteClonedExpr(arg, source)
			if err != nil {
				return nil, err
			}
			value.Args[i] = rewritten
		}
		return value, nil
	default:
		return nil, fmt.Errorf("%s: unsupported expression %T", source.filename, expr)
	}
}

// rewriteFieldList clones field names, tags, and rewritten types.
// It can retain generic parameter names while filtering unexported DTO fields.
func (e *goClientExporter) rewriteFieldList(fields *ast.FieldList, source *goClientSource, keepAllFields bool) (*ast.FieldList, error) {
	if fields == nil {
		return nil, nil
	}
	result := &ast.FieldList{}
	for _, field := range fields.List {
		if !keepAllFields && !fieldIsExported(field) {
			continue
		}
		rewritten, err := e.rewriteExpr(field.Type, source)
		if err != nil {
			return nil, err
		}
		cloned := &ast.Field{Type: rewritten}
		for _, name := range field.Names {
			if keepAllFields || ast.IsExported(name.Name) {
				cloned.Names = append(cloned.Names, ast.NewIdent(name.Name))
			}
		}
		if field.Tag != nil {
			cloned.Tag = &ast.BasicLit{Kind: field.Tag.Kind, Value: field.Tag.Value}
		}
		result.List = append(result.List, cloned)
	}
	return result, nil
}

// buildImportAliases assigns deterministic, collision-free import names.
// It reserves generated type and interface names before choosing aliases.
func (e *goClientExporter) buildImportAliases() {
	var paths []string
	for importPath := range e.external {
		paths = append(paths, importPath)
	}
	sort.Strings(paths)
	used := cloneNameSet(e.reservedNames)
	for _, importPath := range paths {
		base := e.external[importPath]
		if !validPackageName(base) || base == "_" || base == "." {
			base = path.Base(importPath)
		}
		alias := base
		for index := 2; used[alias]; index++ {
			alias = fmt.Sprintf("%s%d", base, index)
		}
		used[alias] = true
		e.importAliases[importPath] = alias
	}
}

// addExternal records one imported package and its preferred source alias.
// The first deterministic encounter supplies the preferred name.
func (e *goClientExporter) addExternal(importPath, preferred string) {
	if importPath == "" || e.isLocalPackage(importPath) {
		return
	}
	if _, exists := e.external[importPath]; !exists {
		e.external[importPath] = preferred
	}
}

// isLocalPackage reports whether a package belongs to the source module.
// It excludes similarly prefixed modules by requiring a path boundary.
func (e *goClientExporter) isLocalPackage(pkgPath string) bool {
	return pkgPath == e.localModule || strings.HasPrefix(pkgPath, e.localModule+"/")
}

// sourceFromGosource adapts parsed source metadata for AST rewriting.
// It copies imports so generator helpers cannot mutate parser state.
func sourceFromGosource(source *Gosourse) *goClientSource {
	imports := make(map[string]string, len(source.Imports))
	for alias, importPath := range source.Imports {
		imports[alias] = importPath
	}
	return &goClientSource{
		pkgPath:  source.Pkg.ModPath,
		pkgName:  source.Pkg.Name,
		filename: source.Path,
		imports:  imports,
	}
}

// writeGeneratedFile atomically replaces a generated file when content changed.
// It leaves the previous file intact on validation, formatting, or write failures.
func writeGeneratedFile(filename string, content []byte) error {
	if previous, err := os.ReadFile(filename); err == nil && bytes.Equal(previous, content) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		return fmt.Errorf("create Go client directory: %w", err)
	}
	temp, err := os.CreateTemp(filepath.Dir(filename), ".gos-client-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary Go client file: %w", err)
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if _, err := temp.Write(content); err != nil {
		temp.Close()
		return fmt.Errorf("write temporary Go client file: %w", err)
	}
	if err := temp.Chmod(0644); err != nil {
		temp.Close()
		return fmt.Errorf("set Go client file mode: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary Go client file: %w", err)
	}
	if err := os.Rename(tempName, filename); err != nil {
		return fmt.Errorf("replace Go client file: %w", err)
	}
	return nil
}

// expandedFields returns one AST field per declared parameter or result.
// It rejects unnamed multi-value shorthand that cannot be reproduced safely.
func expandedFields(fields []*ast.Field) ([]*ast.Field, error) {
	var result []*ast.Field
	for _, field := range fields {
		if len(field.Names) == 0 {
			result = append(result, field)
			continue
		}
		for _, name := range field.Names {
			result = append(result, &ast.Field{Names: []*ast.Ident{name}, Type: field.Type})
		}
	}
	return result, nil
}

// expandedFieldCount counts logical fields rather than AST field groups.
// It treats an unnamed field as one parameter or result.
func expandedFieldCount(fields []*ast.Field) int {
	count := 0
	for _, field := range fields {
		if len(field.Names) == 0 {
			count++
		} else {
			count += len(field.Names)
		}
	}
	return count
}

// isContextType recognizes context.Context through the source import table.
// It requires the standard context package rather than a same-named local type.
func isContextType(expr ast.Expr, source *Gosourse) bool {
	selector, ok := expr.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Context" {
		return false
	}
	ident, ok := selector.X.(*ast.Ident)
	return ok && source.Imports[ident.Name] == "context"
}

// isErrorType recognizes the predeclared error result.
// It accepts only the unqualified built-in identifier.
func isErrorType(expr ast.Expr) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == "error"
}

// fieldIsExported reports whether a copied struct field is client-visible.
// Anonymous fields are checked by their embedded base type name.
func fieldIsExported(field *ast.Field) bool {
	if len(field.Names) > 0 {
		for _, name := range field.Names {
			if ast.IsExported(name.Name) {
				return true
			}
		}
		return false
	}
	name := embeddedTypeName(field.Type)
	return name == "" || ast.IsExported(name)
}

// embeddedTypeName extracts the named part of an anonymous embedded field.
// It unwraps pointers, selectors, and generic instantiations.
func embeddedTypeName(expr ast.Expr) string {
	switch value := expr.(type) {
	case *ast.Ident:
		return value.Name
	case *ast.SelectorExpr:
		return value.Sel.Name
	case *ast.StarExpr:
		return embeddedTypeName(value.X)
	case *ast.IndexExpr:
		return embeddedTypeName(value.X)
	case *ast.IndexListExpr:
		return embeddedTypeName(value.X)
	}
	return ""
}

// printNode renders one AST node without modifying the source tree.
// It is used as the cloning boundary before selector rewriting.
func printNode(node any) (string, error) {
	var output bytes.Buffer
	if err := printer.Fprint(&output, token.NewFileSet(), node); err != nil {
		return "", err
	}
	return output.String(), nil
}

// printFieldList renders parameters, results, or generic type parameters.
// It handles ast.FieldList explicitly because go/printer accepts only its fields.
func printFieldList(fields *ast.FieldList, open, close string) (string, error) {
	if fields == nil {
		return "", nil
	}
	var output strings.Builder
	output.WriteString(open)
	for index, field := range fields.List {
		if index > 0 {
			output.WriteString(", ")
		}
		for nameIndex, name := range field.Names {
			if nameIndex > 0 {
				output.WriteString(", ")
			}
			output.WriteString(name.Name)
		}
		if len(field.Names) > 0 {
			output.WriteString(" ")
		}
		text, err := printNode(field.Type)
		if err != nil {
			return "", err
		}
		output.WriteString(text)
	}
	output.WriteString(close)
	return output.String(), nil
}

// cleanDoc keeps human documentation and drops generator annotations.
// It returns plain text ready to be emitted as line comments.
func cleanDoc(doc *ast.CommentGroup) string {
	if doc == nil {
		return ""
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(doc.Text()), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.Contains(line, TagPrefix) {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// validPackageName checks that a configured package is a non-keyword identifier.
// It rejects empty values and names that go/parser cannot accept.
func validPackageName(name string) bool {
	return token.IsIdentifier(name) && token.Lookup(name) == token.IDENT
}

// isPredeclared recognizes built-in types and constant identifiers.
// It prevents false local-type resolution errors during AST traversal.
func isPredeclared(name string) bool {
	switch name {
	case "any", "bool", "byte", "comparable", "complex64", "complex128", "error",
		"float32", "float64", "int", "int8", "int16", "int32", "int64", "rune",
		"string", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"true", "false", "iota", "nil":
		return true
	}
	return false
}

// cloneNameSet copies a string set and tolerates nil input.
// Callers use it to extend type and import scopes without mutation.
func cloneNameSet(source map[string]bool) map[string]bool {
	result := make(map[string]bool, len(source))
	for name, present := range source {
		result[name] = present
	}
	return result
}

// typeKey forms the globally unique key for one named source type.
// It keeps collision diagnostics and selected-type lookup deterministic.
func typeKey(pkgPath, name string) string {
	return pkgPath + "." + name
}
