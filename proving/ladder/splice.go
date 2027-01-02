package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	fence    = regexp.MustCompile("(?ms)^[ \t]*```[a-zA-Z]*[ \t]*\n(.*?)^[ \t]*```")
	fileLine = regexp.MustCompile(`(?m)^\s*//\s*[Ff]ile:\s*(\S+)\s*$`)
)

var errNoCode = errors.New("the reply has no Go code")

// codeBlocks returns the fenced code in a reply, or all of it if nothing is fenced.
func codeBlocks(reply string) []string {
	var blocks []string
	for _, m := range fence.FindAllStringSubmatch(reply, -1) {
		blocks = append(blocks, m[1])
	}
	if len(blocks) == 0 && strings.Contains(reply, "func ") {
		blocks = []string{reply}
	}
	return blocks
}

// edit applies a reply to the files. Each block names a file and holds complete
// declarations, which replace those with the same name or are added at the end.
func edit(reply string, files map[string]string) (map[string]string, error) {
	edited := map[string]string{}
	for _, block := range codeBlocks(reply) {
		name := ""
		if m := fileLine.FindStringSubmatch(block); m != nil {
			for f := range files {
				if f == m[1] || path.Base(f) == path.Base(m[1]) {
					name = f
				}
			}
		} else if len(files) == 1 {
			for f := range files {
				name = f
			}
		}
		if name == "" {
			continue // an explanation or a file it may not change
		}
		text, ok := edited[name]
		if !ok {
			text = files[name]
		}
		text, err := splice(text, block)
		if err != nil {
			return nil, err
		}
		edited[name] = text
	}
	if len(edited) == 0 {
		return nil, errNoCode
	}
	return edited, nil
}

type change struct {
	from, to int
	text     string
}

func splice(source, block string) (string, error) {
	fset := token.NewFileSet()
	old, err := parser.ParseFile(fset, "", source, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return "", err
	}
	if !regexp.MustCompile(`(?m)^package\s`).MatchString(block) {
		block = "package p\n" + block
	}
	added, err := parser.ParseFile(fset, "", block, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return "", fmt.Errorf("the code does not parse: %w", err)
	}
	offset := func(p token.Pos) int { return fset.Position(p).Offset }
	blockText := func(d ast.Node, doc *ast.CommentGroup) string { return block[offset(start(d, doc)):offset(d.End())] }
	var changes []change
	var extra []string
	imports := map[string]bool{}
	for _, d := range added.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if found := findFunc(old, funcName(d)); found != nil {
				doc := found.Doc
				if d.Doc == nil { // the comment stays unless it is replaced
					doc = nil
				}
				changes = append(changes, change{offset(start(found, doc)), offset(found.End()), blockText(d, d.Doc)})
			} else {
				extra = append(extra, blockText(d, d.Doc))
			}
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				for _, spec := range d.Specs {
					imports[block[offset(spec.Pos()):offset(spec.End())]] = true
				}
				continue
			}
			found := findGen(old, d)
			if found == nil {
				extra = append(extra, blockText(d, d.Doc))
				continue
			}
			if covers(d, found) {
				changes = append(changes, change{offset(found.Pos()), offset(found.End()), blockText(d, nil)})
				continue
			}
			for _, spec := range d.Specs { // part of a group: replace only these
				text := block[offset(spec.Pos()):offset(spec.End())]
				i := slices.IndexFunc(found.Specs, func(s ast.Spec) bool { return overlap(specNames(s), specNames(spec)) })
				if i < 0 {
					extra = append(extra, d.Tok.String()+" "+text)
					continue
				}
				s := found.Specs[i]
				changes = append(changes, change{offset(s.Pos()), offset(s.End()), text})
			}
		}
	}
	if len(changes)+len(extra) == 0 {
		return "", errNoCode
	}
	slices.SortFunc(changes, func(a, b change) int { return b.from - a.from })
	for i, c := range changes {
		if i > 0 && c.to > changes[i-1].from {
			return "", errors.New("the reply changes one declaration twice")
		}
		source = source[:c.from] + c.text + source[c.to:]
	}
	for _, text := range extra {
		source += "\n\n" + text + "\n"
	}
	return fixImports(source, sorted(imports))
}

// common holds standard packages that a reply may use without an import. Any
// pipeline can add those, so leaving one out does not count against a model.
var common = func() map[string]string {
	all := map[string]string{}
	for _, name := range strings.Fields("bufio bytes context encoding/base64 encoding/hex encoding/json errors fmt io maps math " +
		"net/http net/http/httptest net/url os os/exec path/filepath reflect regexp slices sort strconv strings sync sync/atomic testing time") {
		all[path.Base(name)] = name
	}
	return all
}()

// fixImports adds the imports a reply asks for or forgets, and drops the ones it
// leaves unused.
func fixImports(source string, wanted []string) (string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", source, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return "", fmt.Errorf("the result does not parse: %w", err)
	}
	used, declared := map[string]bool{}, map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		var names []*ast.Ident
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := n.X.(*ast.Ident); ok {
				used[id.Name] = true
			}
		case *ast.ValueSpec:
			names = n.Names
		case *ast.Field:
			names = n.Names
		case *ast.AssignStmt:
			for _, e := range n.Lhs {
				if id, ok := e.(*ast.Ident); ok && n.Tok == token.DEFINE {
					names = append(names, id)
				}
			}
		}
		for _, id := range names {
			declared[id.Name] = true
		}
		return true
	})
	have := map[string]bool{}
	var drop []change
	for _, spec := range file.Imports {
		have[spec.Path.Value] = true
		declared[importName(spec)] = true
		// Guess the package name only to drop an import that is clearly unused.
		if name := importName(spec); name != "_" && name != "." && !used[name] && standard(spec) {
			drop = append(drop, change{fset.Position(spec.Pos()).Offset, fset.Position(spec.End()).Offset, ""})
		}
	}
	for _, d := range file.Decls { // the whole line goes with its only import
		if d, ok := d.(*ast.GenDecl); ok && d.Tok == token.IMPORT && !d.Lparen.IsValid() {
			for i := range drop {
				if drop[i].from >= fset.Position(d.Pos()).Offset && drop[i].to <= fset.Position(d.End()).Offset {
					drop[i].from = fset.Position(d.Pos()).Offset
				}
			}
		}
	}
	slices.Reverse(drop)
	for _, c := range drop {
		source = source[:c.from] + source[c.to:]
	}
	var lines []string
	for _, text := range wanted {
		quoted := text[strings.IndexByte(text, '"'):]
		spec := &ast.ImportSpec{Path: &ast.BasicLit{Value: quoted}}
		if name, _, ok := strings.Cut(text, " "); ok && !strings.HasPrefix(text, `"`) {
			spec.Name = ast.NewIdent(name)
		}
		if !have[quoted] && used[importName(spec)] {
			lines = append(lines, "import "+text)
			declared[importName(spec)] = true
		}
	}
	for _, name := range sorted(used) {
		if common[name] != "" && !declared[name] {
			lines = append(lines, "import "+strconv.Quote(common[name]))
		}
	}
	if len(lines) > 0 {
		at := fset.Position(file.Name.End()).Offset
		source = source[:at] + "\n\n" + strings.Join(lines, "\n") + source[at:]
	}
	out, err := format.Source([]byte(source))
	if err != nil {
		return "", fmt.Errorf("the result does not parse: %w", err)
	}
	return string(out), nil
}

func standard(spec *ast.ImportSpec) bool {
	first, _, _ := strings.Cut(strings.Trim(spec.Path.Value, `"`), "/")
	return !strings.Contains(first, ".")
}

func importName(spec *ast.ImportSpec) string {
	if spec.Name != nil {
		return spec.Name.Name
	}
	p, err := strconv.Unquote(spec.Path.Value)
	if err != nil {
		return ""
	}
	base := path.Base(p)
	if regexp.MustCompile(`^v[0-9]+$`).MatchString(base) {
		base = path.Base(path.Dir(p))
	}
	return base
}

func start(n ast.Node, doc *ast.CommentGroup) token.Pos {
	if doc != nil {
		return doc.Pos()
	}
	return n.Pos()
}

// funcName includes the receiver type, so methods do not collide.
func funcName(f *ast.FuncDecl) string {
	if f.Recv == nil || len(f.Recv.List) == 0 {
		return f.Name.Name
	}
	t := f.Recv.List[0].Type
	for {
		switch u := t.(type) {
		case *ast.StarExpr:
			t = u.X
		case *ast.IndexExpr:
			t = u.X
		case *ast.IndexListExpr:
			t = u.X
		case *ast.Ident:
			return u.Name + "." + f.Name.Name
		default:
			return f.Name.Name
		}
	}
}

func findFunc(file *ast.File, name string) *ast.FuncDecl {
	if name == "init" || name == "_" {
		return nil
	}
	for _, d := range file.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && funcName(f) == name {
			return f
		}
	}
	return nil
}

func specNames(s ast.Spec) []string {
	switch s := s.(type) {
	case *ast.TypeSpec:
		return []string{s.Name.Name}
	case *ast.ValueSpec:
		var names []string
		for _, n := range s.Names {
			names = append(names, n.Name)
		}
		return names
	}
	return nil
}

func genNames(d *ast.GenDecl) []string {
	var names []string
	for _, s := range d.Specs {
		names = append(names, specNames(s)...)
	}
	return names
}

func findGen(file *ast.File, want *ast.GenDecl) *ast.GenDecl {
	for _, d := range file.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok != token.IMPORT && overlap(genNames(g), genNames(want)) {
			return g
		}
	}
	return nil
}

func covers(a, b *ast.GenDecl) bool {
	names := genNames(a)
	for _, name := range genNames(b) {
		if !slices.Contains(names, name) {
			return false
		}
	}
	return true
}

func overlap(a, b []string) bool {
	return slices.ContainsFunc(a, func(name string) bool { return name != "_" && slices.Contains(b, name) })
}
