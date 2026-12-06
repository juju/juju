// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// sqlplaceholdercheck checks statically visible raw SQL at known database/sql
// and schema.MakePatch sinks and package-local forwarding wrappers.
// SQLite binds $N names in first-appearance order, not numeric order; repeated
// names share a binding. Number parameters $1, $2, ... in first-appearance
// order and supply arguments in that order to preserve positional binding.
//
// The checker uses syntactic sinks and wrappers rather than dataflow analysis.
// It resolves promoted helpers through same-package embedded types, but not
// through types in other packages. Dynamic queries and indirect callers may
// be missed. Prepare is a sink only with one argument, to exclude Sqlair's
// Prepare(query, types...) calls; calls to the Sqlair package are excluded.
// Prepared statements bind arguments later.
// Bind counts are checked only for queries with at least one $N, since
// unrelated methods can have the same names as database/sql methods.
// For an intentional exception, place a line comment of the form
// "// sqlplaceholdercheck:ignore <reason>" immediately before the call.
// The form without the space after // is also accepted. Unused directives and
// directives without a reason are reported.
//
// This is not a PostgreSQL parser: bracketed expressions are treated as
// SQLite quoted identifiers, so ARRAY and subscript placeholders are missed.
// JSONB ? operators and dollar-quoted bodies may be misidentified. SQLite's
// ?NNN form is not distinguished from anonymous ? placeholders.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func main() {
	paths := os.Args[1:]
	if len(paths) == 0 {
		paths = []string{"."}
	}
	found := false
	for _, root := range paths {
		dirs, err := goFiles(root)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		var directories []string
		for dir := range dirs {
			directories = append(directories, dir)
		}
		sort.Strings(directories)
		for _, dir := range directories {
			files := make(map[string][]byte)
			for _, path := range dirs[dir] {
				data, err := os.ReadFile(path)
				if err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(2)
				}
				files[path] = data
			}
			findings, err := checkFiles(files)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
			for _, finding := range findings {
				fmt.Println(finding)
				found = true
			}
		}
	}
	if found {
		os.Exit(1)
	}
}

func goFiles(root string) (map[string][]string, error) {
	dirs := make(map[string][]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && (strings.HasPrefix(entry.Name(), ".") ||
				entry.Name() == "_deps" || entry.Name() == "vendor" || entry.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) == ".go" {
			dirs[filepath.Dir(path)] = append(dirs[filepath.Dir(path)], path)
		}
		return nil
	})
	return dirs, err
}

func checkFile(path string, data []byte) ([]string, error) {
	return checkFiles(map[string][]byte{path: data})
}

type sourceFile struct {
	file        *ast.File
	data        []byte
	assignments map[*ast.Object]int
	sqlairNames map[string]bool
}

type wrapperKey struct {
	receiver string
	name     string
	closure  *ast.Object
}

type sink struct {
	index int
	count bool
}

type wrapper struct {
	key    wrapperKey
	params *ast.FieldList
	body   *ast.BlockStmt
	file   *sourceFile
}

type structInfo struct {
	fields   map[string]bool
	embedded []string
}

type packageInfo struct {
	wrappers map[wrapperKey]sink
	methods  map[string]map[string]bool
	structs  map[string]structInfo
	aliases  map[string]string
}

func checkFiles(sources map[string][]byte) ([]string, error) {
	fset := token.NewFileSet()
	var paths []string
	for path := range sources {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	packages := make(map[string][]*sourceFile)
	for _, path := range paths {
		file, err := parser.ParseFile(fset, path, sources[path], parser.ParseComments)
		if err != nil {
			return nil, err
		}
		sf := &sourceFile{
			file: file, data: sources[path], assignments: make(map[*ast.Object]int),
			sqlairNames: make(map[string]bool),
		}
		for _, imp := range file.Imports {
			name, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return nil, err
			}
			if name == "github.com/canonical/sqlair" {
				alias := "sqlair"
				if imp.Name != nil {
					alias = imp.Name.Name
				}
				sf.sqlairNames[alias] = true
			}
		}
		countAssignments(sf)
		key := filepath.Dir(path) + "\x00" + file.Name.Name
		packages[key] = append(packages[key], sf)
	}
	var findings []string
	var keys []string
	for key := range packages {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		findings = append(findings, checkPackage(fset, packages[key])...)
	}
	return findings, nil
}

func countAssignments(sf *sourceFile) {
	ast.Inspect(sf.file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			for _, expr := range node.Lhs {
				if id, ok := expr.(*ast.Ident); ok && id.Obj != nil {
					sf.assignments[id.Obj]++
				}
			}
		case *ast.ValueSpec:
			if len(node.Values) != 0 {
				for _, id := range node.Names {
					if id.Obj != nil {
						sf.assignments[id.Obj]++
					}
				}
			}
		case *ast.IncDecStmt:
			if id, ok := node.X.(*ast.Ident); ok && id.Obj != nil {
				sf.assignments[id.Obj]++
			}
		}
		return true
	})
}

func checkPackage(fset *token.FileSet, files []*sourceFile) []string {
	var candidates []wrapper
	info := &packageInfo{
		wrappers: make(map[wrapperKey]sink),
		methods:  make(map[string]map[string]bool),
		structs:  make(map[string]structInfo),
		aliases:  make(map[string]string),
	}
	for _, sf := range files {
		info.addTypes(sf.file)
	}
	for _, sf := range files {
		ast.Inspect(sf.file, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncDecl:
				key := wrapperKey{name: node.Name.Name}
				if node.Recv != nil {
					key.receiver = info.canonicalType(typeName(node.Recv.List[0].Type))
					if key.receiver == "" {
						break
					}
					if info.methods[key.receiver] == nil {
						info.methods[key.receiver] = make(map[string]bool)
					}
					info.methods[key.receiver][key.name] = true
				}
				if node.Body == nil {
					break
				}
				candidates = append(candidates, wrapper{key, node.Type.Params, node.Body, sf})
			case *ast.AssignStmt:
				if len(node.Lhs) != len(node.Rhs) {
					break
				}
				for i, lhs := range node.Lhs {
					id, ok := lhs.(*ast.Ident)
					lit, litOK := node.Rhs[i].(*ast.FuncLit)
					if ok && litOK && id.Obj != nil && sf.assignments[id.Obj] == 1 {
						candidates = append(candidates, wrapper{wrapperKey{closure: id.Obj}, lit.Type.Params, lit.Body, sf})
					}
				}
			case *ast.ValueSpec:
				if len(node.Names) != len(node.Values) {
					break
				}
				for i, id := range node.Names {
					lit, ok := node.Values[i].(*ast.FuncLit)
					if ok && id.Obj != nil && sf.assignments[id.Obj] == 1 {
						candidates = append(candidates, wrapper{wrapperKey{closure: id.Obj}, lit.Type.Params, lit.Body, sf})
					}
				}
			}
			return true
		})
	}
	inferWrappers(candidates, info)
	var findings []string
	for _, sf := range files {
		findings = append(findings, checkSource(fset, sf, info)...)
	}
	return findings
}

func (info *packageInfo) addTypes(file *ast.File) {
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			node := spec.(*ast.TypeSpec)
			if node.Assign.IsValid() {
				if name := typeName(node.Type); name != "" {
					info.aliases[node.Name.Name] = name
				}
			}
			if typ, ok := node.Type.(*ast.StructType); ok {
				fields := structInfo{fields: make(map[string]bool)}
				for _, field := range typ.Fields.List {
					if len(field.Names) == 0 {
						name := typeName(field.Type)
						if name != "" {
							fields.fields[name] = true
							fields.embedded = append(fields.embedded, name)
						}
					}
					for _, name := range field.Names {
						fields.fields[name.Name] = true
					}
				}
				info.structs[node.Name.Name] = fields
			}
		}
	}
}

func (info *packageInfo) canonicalType(name string) string {
	visited := make(map[string]bool)
	for info.aliases[name] != "" {
		if visited[name] {
			return ""
		}
		visited[name] = true
		name = info.aliases[name]
	}
	return name
}

func inferWrappers(candidates []wrapper, info *packageInfo) {
	ambiguous := make(map[wrapperKey]bool)
	for changed := true; changed; {
		changed = false
		reset := false
		for _, candidate := range candidates {
			if ambiguous[candidate.key] {
				continue
			}
			params := parameters(candidate.params)
			ast.Inspect(candidate.body, func(node ast.Node) bool {
				if reset {
					return false
				}
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				target, ok := callSink(call, candidate.file, info)
				if !ok {
					return true
				}
				arg, ok := call.Args[target.index].(*ast.Ident)
				if !ok || arg.Obj == nil {
					return true
				}
				for i, param := range params {
					if param.id != nil && param.id.Obj == arg.Obj && param.isString &&
						candidate.file.assignments[param.id.Obj] == 0 {
						result := sink{index: i, count: forwardsBindings(call, target, params, i, candidate.file.assignments)}
						if old, exists := info.wrappers[candidate.key]; exists {
							if old.index != result.index {
								ambiguous[candidate.key] = true
								reset = true
								return false
							}
							result.count = old.count && result.count
							if old == result {
								return false
							}
						}
						info.wrappers[candidate.key] = result
						changed = true
						return false
					}
				}
				return true
			})
			if reset {
				// Discard dependent inferences when a wrapper becomes ambiguous.
				info.wrappers = make(map[wrapperKey]sink)
				changed = true
				break
			}
		}
	}
}

type parameter struct {
	id       *ast.Ident
	isString bool
	variadic bool
}

func parameters(fields *ast.FieldList) []parameter {
	var result []parameter
	if fields == nil {
		return nil
	}
	for _, field := range fields.List {
		ident, isIdent := field.Type.(*ast.Ident)
		_, variadic := field.Type.(*ast.Ellipsis)
		if len(field.Names) == 0 {
			result = append(result, parameter{})
		}
		for _, name := range field.Names {
			result = append(result, parameter{name, isIdent && ident.Name == "string", variadic})
		}
	}
	return result
}

func forwardsBindings(call *ast.CallExpr, target sink, params []parameter, queryIndex int, assignments map[*ast.Object]int) bool {
	if !target.count || len(call.Args)-target.index-1 != len(params)-queryIndex-1 {
		return false
	}
	for i, param := range params[queryIndex+1:] {
		arg, ok := call.Args[target.index+1+i].(*ast.Ident)
		if !ok || param.id == nil || arg.Obj != param.id.Obj || arg.Obj == nil || assignments[arg.Obj] != 0 {
			return false
		}
		if param.variadic != (call.Ellipsis.IsValid() && i == len(params)-queryIndex-2) {
			return false
		}
	}
	return true
}

func typeName(expr ast.Expr) string {
	switch expr := expr.(type) {
	case *ast.Ident:
		return expr.Name
	case *ast.StarExpr:
		return typeName(expr.X)
	case *ast.IndexExpr:
		return typeName(expr.X)
	case *ast.IndexListExpr:
		return typeName(expr.X)
	}
	return ""
}

func callSink(call *ast.CallExpr, sf *sourceFile, info *packageInfo) (sink, bool) {
	var result sink
	var ok bool
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		if fun.Name == "MakePatch" && sf.file.Name.Name == "schema" &&
			(fun.Obj == nil || fun.Obj.Kind == ast.Fun) {
			result, ok = sink{0, true}, true
			break
		}
		if fun.Obj != nil {
			result, ok = info.wrappers[wrapperKey{closure: fun.Obj}]
			if ok {
				break
			}
			if fun.Obj.Kind != ast.Fun {
				return sink{}, false
			}
		}
		result, ok = info.wrappers[wrapperKey{name: fun.Name}]
	case *ast.SelectorExpr:
		if id, isIdent := fun.X.(*ast.Ident); isIdent {
			if sf.sqlairNames[id.Name] && id.Obj == nil {
				return sink{}, false
			}
			if id.Name == "schema" && id.Obj == nil && fun.Sel.Name == "MakePatch" {
				result, ok = sink{0, true}, true
				break
			}
			if id.Obj != nil {
				if field, isField := id.Obj.Decl.(*ast.Field); isField {
					result, ok = info.methodSink(typeName(field.Type), fun.Sel.Name)
					if ok {
						break
					}
				}
			}
		}
		switch fun.Sel.Name {
		case "Exec", "Query", "QueryRow":
			result, ok = sink{0, true}, true
		case "ExecContext", "QueryContext", "QueryRowContext":
			result, ok = sink{1, true}, true
		case "PrepareContext":
			result, ok = sink{1, false}, true
		case "Prepare":
			result, ok = sink{0, false}, len(call.Args) == 1
		}
	}
	return result, ok && result.index < len(call.Args)
}

func (info *packageInfo) methodSink(receiver, name string) (sink, bool) {
	type path struct {
		receiver string
		visited  map[string]bool
	}
	level := []path{{receiver: receiver, visited: map[string]bool{receiver: true}}}
	for len(level) > 0 {
		var next []path
		var result sink
		matches := 0
		found := false
		for _, current := range level {
			for info.aliases[current.receiver] != "" {
				target := info.aliases[current.receiver]
				if current.visited[target] {
					current.receiver = ""
					break
				}
				current.visited[target] = true
				current.receiver = target
			}
			fields := info.structs[current.receiver]
			if info.methods[current.receiver][name] {
				matches++
				result, found = info.wrappers[wrapperKey{receiver: current.receiver, name: name}]
			}
			if fields.fields[name] {
				matches++
				found = false
			}
			for _, embedded := range fields.embedded {
				if current.visited[embedded] {
					continue
				}
				visited := make(map[string]bool, len(current.visited)+1)
				for key := range current.visited {
					visited[key] = true
				}
				visited[embedded] = true
				next = append(next, path{receiver: embedded, visited: visited})
			}
		}
		if matches != 0 {
			return result, matches == 1 && found
		}
		level = next
	}
	return sink{}, false
}

func checkSource(fset *token.FileSet, sf *sourceFile, info *packageInfo) []string {
	type directive struct {
		comment    *ast.Comment
		valid      bool
		standalone bool
		used       bool
	}
	directives := make(map[int]*directive)
	for _, group := range sf.file.Comments {
		for _, comment := range group.List {
			if !strings.HasPrefix(comment.Text, "//") {
				continue
			}
			text := strings.TrimSpace(strings.TrimPrefix(comment.Text, "//"))
			const prefix = "sqlplaceholdercheck:ignore"
			if text == prefix || strings.HasPrefix(text, prefix+" ") || strings.HasPrefix(text, prefix+"\t") {
				offset := fset.Position(comment.Pos()).Offset
				lineStart := strings.LastIndexByte(string(sf.data[:offset]), '\n') + 1
				directives[fset.Position(comment.Pos()).Line] = &directive{
					comment:    comment,
					valid:      strings.TrimSpace(strings.TrimPrefix(text, prefix)) != "",
					standalone: strings.TrimSpace(string(sf.data[lineStart:offset])) == "",
				}
			}
		}
	}
	var findings []string
	ast.Inspect(sf.file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		target, ok := callSink(call, sf, info)
		if !ok {
			return true
		}
		arg := call.Args[target.index]
		query, ok := staticString(arg, sf.assignments, make(map[*ast.Object]bool))
		if !ok {
			return true
		}
		messages, count, anonymous := analyzeSQL(query)
		if target.count && !call.Ellipsis.IsValid() && !anonymous && count > 0 && count != len(call.Args)-target.index-1 {
			messages = append(messages, fmt.Sprintf("query has %d distinct $N parameters but %d bind arguments", count, len(call.Args)-target.index-1))
		}
		if len(messages) == 0 {
			return true
		}
		if d := directives[fset.Position(call.Pos()).Line-1]; d != nil && d.valid && d.standalone {
			d.used = true
			return true
		}
		definition := ""
		if id, ok := arg.(*ast.Ident); ok && id.Obj != nil {
			definition = fmt.Sprintf(" (query defined at %s)", fset.Position(id.Obj.Pos()))
		}
		for _, message := range messages {
			findings = append(findings, fmt.Sprintf("%s: %s%s (sqlplaceholdercheck)", fset.Position(arg.Pos()), message, definition))
		}
		return true
	})
	var lines []int
	for line := range directives {
		lines = append(lines, line)
	}
	sort.Ints(lines)
	for _, line := range lines {
		d := directives[line]
		if !d.valid {
			findings = append(findings, fmt.Sprintf("%s: ignore directive requires a reason (sqlplaceholdercheck)", fset.Position(d.comment.Pos())))
		} else if !d.standalone {
			findings = append(findings, fmt.Sprintf("%s: ignore directive must be on its own line (sqlplaceholdercheck)", fset.Position(d.comment.Pos())))
		} else if !d.used {
			findings = append(findings, fmt.Sprintf("%s: unused ignore directive (sqlplaceholdercheck)", fset.Position(d.comment.Pos())))
		}
	}
	return findings
}

func staticString(expr ast.Expr, assignments map[*ast.Object]int, visiting map[*ast.Object]bool) (string, bool) {
	switch expr := expr.(type) {
	case *ast.BasicLit:
		if expr.Kind != token.STRING {
			return "", false
		}
		value, err := strconv.Unquote(expr.Value)
		return value, err == nil
	case *ast.BinaryExpr:
		if expr.Op != token.ADD {
			return "", false
		}
		left, leftOK := staticString(expr.X, assignments, visiting)
		right, rightOK := staticString(expr.Y, assignments, visiting)
		return left + right, leftOK && rightOK
	case *ast.ParenExpr:
		return staticString(expr.X, assignments, visiting)
	case *ast.Ident:
		obj := expr.Obj
		if obj == nil || assignments[obj] != 1 || visiting[obj] {
			return "", false
		}
		visiting[obj] = true
		defer delete(visiting, obj)
		switch decl := obj.Decl.(type) {
		case *ast.AssignStmt:
			if len(decl.Lhs) == len(decl.Rhs) {
				for i, lhs := range decl.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Obj == obj {
						return staticString(decl.Rhs[i], assignments, visiting)
					}
				}
			}
		case *ast.ValueSpec:
			if len(decl.Names) == len(decl.Values) {
				for i, id := range decl.Names {
					if id.Obj == obj {
						return staticString(decl.Values[i], assignments, visiting)
					}
				}
			}
		}
		return "", false
	default:
		return "", false
	}
}

func checkSQL(query string) []string {
	findings, _, _ := analyzeSQL(query)
	return findings
}

func analyzeSQL(query string) ([]string, int, bool) {
	var findings []string
	seen := make(map[string]bool)
	next := 1
	anonymous := false
	for i := 0; i < len(query); i++ {
		switch query[i] {
		case '\'', '"', '`', '[':
			quote := query[i]
			if quote == '[' {
				quote = ']'
			}
			for i++; i < len(query); i++ {
				if query[i] == quote {
					if quote != ']' && i+1 < len(query) && query[i+1] == quote {
						i++
						continue
					}
					break
				}
			}
		case '-':
			if i+1 < len(query) && query[i+1] == '-' {
				i += 2
				for i < len(query) && query[i] != '\n' {
					i++
				}
			}
		case '/':
			if i+1 < len(query) && query[i+1] == '*' {
				i += 2
				for i+1 < len(query) && !(query[i] == '*' && query[i+1] == '/') {
					i++
				}
				i++
			}
		case '?':
			anonymous = true
			findings = append(findings, "anonymous SQL placeholder; use $N numbered by first appearance")
		case '$':
			if i > 0 && isIdentifierByte(query[i-1]) {
				continue
			}
			end := i + 1
			for end < len(query) && query[end] >= '0' && query[end] <= '9' {
				end++
			}
			if end == i+1 {
				continue
			}
			name := query[i:end]
			if !seen[name] {
				want := fmt.Sprintf("$%d", next)
				if name != want {
					findings = append(findings, fmt.Sprintf("%s appears before %s; SQLite binds $N parameters by first appearance, so number them $1, $2, ... in order of appearance", name, want))
				}
				seen[name] = true
				next++
			}
			i = end - 1
		}
	}
	return findings, len(seen), anonymous
}

func isIdentifierByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
		c >= '0' && c <= '9' || c == '_' || c == '$' || c >= 0x80
}
