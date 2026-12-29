package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var buildError = regexp.MustCompile(`(?m)^(?:vet: )?(\S+_test\.go):(\d+):\d+: (.*)$`)

// prune empties the test functions named in compile errors, so one test of a
// new function does not hide the others. An emptied test passes, so it can
// never count as a failure. It reports false when an error lies anywhere else,
// such as in a shared helper: emptying that could make other tests fail.
func prune(dir, log string) (bool, error) {
	type fault struct {
		line   int
		unused bool
	}
	faults := map[string][]fault{}
	for _, match := range buildError.FindAllStringSubmatch(log, -1) {
		line, err := strconv.Atoi(match[2])
		if err != nil {
			return false, err
		}
		name := filepath.Join(dir, match[1])
		faults[name] = append(faults[name], fault{line, strings.Contains(match[3], "imported and not used") || strings.Contains(match[3], "imported as")})
	}
	if len(faults) == 0 {
		return false, nil
	}
	for name, found := range faults {
		source, err := os.ReadFile(name)
		if err != nil {
			return false, nil // the error names a file outside this module
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, name, source, parser.SkipObjectResolution)
		if err != nil {
			return false, nil
		}
		type edit struct {
			from, to int
			text     string
		}
		edits := map[int]edit{}
		at := func(p token.Pos) int { return set.Position(p).Offset }
		for _, f := range found {
			fixed := false
			for _, d := range file.Decls {
				if f.line < set.Position(d.Pos()).Line || f.line > set.Position(d.End()).Line {
					continue
				}
				switch d := d.(type) {
				case *ast.FuncDecl:
					if d.Recv == nil && d.Body != nil && strings.HasPrefix(d.Name.Name, "Test") && d.Name.Name != "TestMain" && f.line >= set.Position(d.Body.Pos()).Line {
						edits[at(d.Body.Pos())] = edit{at(d.Body.Pos()), at(d.Body.End()), "{}"}
						fixed = true
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						if i, ok := spec.(*ast.ImportSpec); ok && f.unused && set.Position(i.Pos()).Line == f.line {
							edits[at(i.Pos())] = edit{at(i.Pos()), at(i.End()), "_ " + i.Path.Value}
							fixed = true
						}
					}
				}
			}
			if !fixed {
				return false, nil
			}
		}
		var ordered []edit
		for _, e := range edits {
			ordered = append(ordered, e)
		}
		slices.SortFunc(ordered, func(a, b edit) int { return b.from - a.from })
		for _, e := range ordered {
			source = slices.Concat(source[:e.from], []byte(e.text), source[e.to:])
		}
		if err := os.WriteFile(name, source, 0o644); err != nil {
			return false, err
		}
	}
	return true, nil
}
