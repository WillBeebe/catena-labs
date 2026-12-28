// Package advanced implements the W06–W10 WriteAdvanced evaluation shard for
// the offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/provider dependencies, and independent differential
// oracles backed by pinned offline Fari 5 references and pure Go reference logic.
package advanced

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// F5Program is a parsed, type-checked subset of a Fari 5 application source.
type F5Program struct {
	Edition       int64
	ModuleName    string
	Profile       F5Profile
	Choices       map[string]F5Choice
	Records       map[string]F5Record
	Functions     map[string]F5Func
	ChoiceOrder   []string
	RecordOrder   []string
	FuncOrder     []string
	UsesFloat64   bool
	HasProfile    bool
	DeclaredFuncs int
}

// F5Profile holds compiler profile constraints extracted from Fari 5 source.
type F5Profile struct {
	Name          string
	MaxLoopSteps  int64
	MaxAllocBytes int64
	MaxCallDepth  int64
	AllowFloat64  *bool
}

// F5Choice represents a Fari 5 choice type declaration.
type F5Choice struct {
	Exported bool
	Name     string
	Variants []string
}

// F5Field represents a Fari 5 record field declaration.
type F5Field struct {
	Name string
	Type string
}

// F5Record represents a Fari 5 record type declaration.
type F5Record struct {
	Exported bool
	Name     string
	Fields   []F5Field
}

// F5Param represents a Fari 5 function parameter.
type F5Param struct {
	Name string
	Type string
}

// F5Func represents a parsed Fari 5 function definition.
type F5Func struct {
	Exported   bool
	Pure       bool
	Name       string
	Params     []F5Param
	ReturnType string
	Body       *f5Block
}

type tokKind uint8

const (
	tkEOF tokKind = iota
	tkNewline
	tkIdent
	tkInt
	tkStr
	tkSym
)

type token struct {
	kind tokKind
	val  string
	uVal uint64
	iVal int64
	isI  bool
	isU  bool
	line int
}

func lexFari5(src string) ([]token, error) {
	var toks []token
	line := 1
	i := 0
	for i < len(src) {
		c := src[i]
		if c == '\r' {
			i++
			continue
		}
		if c == '\n' {
			toks = append(toks, token{kind: tkNewline, val: "\n", line: line})
			line++
			i++
			continue
		}
		if c == ' ' || c == '\t' {
			i++
			continue
		}
		if c == '#' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '"' {
			i++
			var sb strings.Builder
			closed := false
			for i < len(src) {
				ch := src[i]
				if ch == '\\' && i+1 < len(src) {
					next := src[i+1]
					switch next {
					case 'n':
						sb.WriteByte('\n')
					case 't':
						sb.WriteByte('\t')
					case '"', '\\':
						sb.WriteByte(next)
					default:
						sb.WriteByte(next)
					}
					i += 2
					continue
				}
				if ch == '"' {
					closed = true
					i++
					break
				}
				if ch == '\n' {
					return nil, fmt.Errorf("fari5 lex line %d: unterminated string", line)
				}
				sb.WriteByte(ch)
				i++
			}
			if !closed {
				return nil, fmt.Errorf("fari5 lex line %d: unterminated string", line)
			}
			toks = append(toks, token{kind: tkStr, val: sb.String(), line: line})
			continue
		}
		if c >= '0' && c <= '9' {
			start := i
			for i < len(src) && src[i] >= '0' && src[i] <= '9' {
				i++
			}
			digits := src[start:i]
			var suf string
			if i < len(src) && (src[i] == 'u' || src[i] == 'i') {
				sufStart := i
				for i < len(src) && (unicode.IsLetter(rune(src[i])) || unicode.IsDigit(rune(src[i]))) {
					i++
				}
				suf = src[sufStart:i]
			} else if i < len(src) && (src[i] == '.' || src[i] == 'e' || src[i] == 'E') {
				if i+1 < len(src) && src[i] == '.' && src[i+1] == '.' {
					// range/spread not a float
				} else {
					return nil, fmt.Errorf("fari5 lex line %d: floating-point literal forbidden", line)
				}
			}
			t := token{kind: tkInt, val: digits + suf, line: line}
			switch suf {
			case "", "i64", "i32":
				v, err := strconv.ParseInt(digits, 10, 64)
				if err != nil {
					return nil, fmt.Errorf("fari5 lex line %d: invalid int %q: %w", line, digits+suf, err)
				}
				t.iVal = v
				t.isI = suf != ""
			case "u64", "u32":
				v, err := strconv.ParseUint(digits, 10, 64)
				if err != nil {
					return nil, fmt.Errorf("fari5 lex line %d: invalid uint %q: %w", line, digits+suf, err)
				}
				t.uVal = v
				t.isU = true
			default:
				return nil, fmt.Errorf("fari5 lex line %d: unsupported int suffix %q", line, suf)
			}
			toks = append(toks, t)
			continue
		}
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
			start := i
			for i < len(src) {
				ch := src[i]
				if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
					i++
				} else {
					break
				}
			}
			toks = append(toks, token{kind: tkIdent, val: src[start:i], line: line})
			continue
		}
		if i+1 < len(src) {
			two := src[i : i+2]
			switch two {
			case "->", "..", "==", "!=", "<=", ">=", "&&", "||", "<<", ">>":
				toks = append(toks, token{kind: tkSym, val: two, line: line})
				i += 2
				continue
			}
		}
		switch c {
		case '+', '-', '*', '/', '%', '!', '<', '>', '=', ':', ',', '.', '(', ')', '{', '}', '[', ']', '|', ';':
			toks = append(toks, token{kind: tkSym, val: string(c), line: line})
			i++
		default:
			return nil, fmt.Errorf("fari5 lex line %d: unexpected character %q", line, c)
		}
	}
	toks = append(toks, token{kind: tkEOF, line: line})
	return toks, nil
}

type f5StmtKind uint8

const (
	stLet f5StmtKind = iota
	stAssign
	stReturn
	stExpr
)

type f5Stmt struct {
	kind    f5StmtKind
	name    string
	mutable bool
	typ     string
	expr    *f5Expr
}

type f5Block struct {
	stmts []f5Stmt
}

type f5ExprKind uint8

const (
	exBool f5ExprKind = iota
	exInt
	exStr
	exIdent
	exUnary
	exBin
	exField
	exCall
	exRecordLit
	exSeqLit
	exIf
	exMatch
	exFold
	exUnit
)

type f5MatchPat struct {
	wildcard bool
	varName  string
	typeName string
	variant  string
	subVar   string
	isSome   bool
	isNone   bool
	isOk     bool
	isErr    bool
	hasBool  bool
	bVal     bool
	hasInt   bool
	iVal     int64
}

type f5MatchArm struct {
	pat  f5MatchPat
	body *f5Block
}

type f5RecordFieldInit struct {
	name string
	val  *f5Expr
}

type f5Expr struct {
	kind      f5ExprKind
	bVal      bool
	uVal      uint64
	iVal      int64
	isU       bool
	isI       bool
	sVal      string
	op        string
	left      *f5Expr
	right     *f5Expr
	args      []*f5Expr
	spread    *f5Expr
	fields    []f5RecordFieldInit
	items     []*f5Expr
	cond      *f5Expr
	thenBlk   *f5Block
	elseBlk   *f5Block
	scrutinee *f5Expr
	arms      []f5MatchArm
	foldSeq   *f5Expr
	foldInit  *f5Expr
	foldMax   int64
	accName   string
	itemName  string
	idxName   string
	foldBody  *f5Block
}

type f5Parser struct {
	toks []token
	pos  int
	prog *F5Program
}

func (p *f5Parser) peek() token {
	if p.pos >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[p.pos]
}

func (p *f5Parser) next() token {
	t := p.peek()
	if p.pos < len(p.toks)-1 {
		p.pos++
	}
	return t
}

func (p *f5Parser) skipNL() {
	for p.peek().kind == tkNewline || (p.peek().kind == tkSym && p.peek().val == ";") {
		p.next()
	}
}

func (p *f5Parser) isIdent(val string) bool {
	t := p.peek()
	return t.kind == tkIdent && t.val == val
}

func (p *f5Parser) isSym(val string) bool {
	t := p.peek()
	return t.kind == tkSym && t.val == val
}

func (p *f5Parser) expectIdent(val string) error {
	t := p.next()
	if t.kind != tkIdent || (val != "" && t.val != val) {
		return fmt.Errorf("line %d: expected %q, got %q", t.line, val, t.val)
	}
	return nil
}

func (p *f5Parser) expectAnyIdent() (string, error) {
	t := p.next()
	if t.kind != tkIdent {
		return "", fmt.Errorf("line %d: expected identifier, got %q", t.line, t.val)
	}
	return t.val, nil
}

func (p *f5Parser) expectSym(val string) error {
	t := p.next()
	if t.kind != tkSym || t.val != val {
		return fmt.Errorf("line %d: expected %q, got %q", t.line, val, t.val)
	}
	return nil
}

// ParseFari5 parses a bounded Fari 5 application source into an F5Program.
func ParseFari5(src string) (*F5Program, error) {
	if len(src) == 0 || len(src) > 65536 {
		return nil, errors.New("fari5: source empty or exceeds 64 KiB")
	}
	toks, err := lexFari5(src)
	if err != nil {
		return nil, err
	}
	prog := &F5Program{
		Choices:   make(map[string]F5Choice),
		Records:   make(map[string]F5Record),
		Functions: make(map[string]F5Func),
	}
	p := &f5Parser{toks: toks, prog: prog}
	p.skipNL()
	if err := p.expectIdent("fari"); err != nil {
		return nil, fmt.Errorf("fari5 header: %w", err)
	}
	verTok := p.next()
	if verTok.kind != tkInt || verTok.iVal != 5 {
		return nil, fmt.Errorf("fari5 header: expected edition 5, got %q", verTok.val)
	}
	prog.Edition = verTok.iVal

	p.skipNL()
	if err := p.expectIdent("export"); err != nil {
		return nil, fmt.Errorf("fari5 module header: %w", err)
	}
	if err := p.expectIdent("application"); err != nil {
		return nil, fmt.Errorf("fari5 module header: %w", err)
	}
	modName, err := p.expectAnyIdent()
	if err != nil {
		return nil, fmt.Errorf("fari5 module name: %w", err)
	}
	prog.ModuleName = modName

	for {
		p.skipNL()
		if p.peek().kind == tkEOF {
			break
		}
		if p.isIdent("profile") {
			if err := p.parseProfile(); err != nil {
				return nil, err
			}
			continue
		}
		exported := false
		if p.isIdent("export") {
			p.next()
			exported = true
		}
		switch {
		case p.isIdent("choice"):
			if err := p.parseChoice(exported); err != nil {
				return nil, err
			}
		case p.isIdent("record"):
			if err := p.parseRecord(exported); err != nil {
				return nil, err
			}
		case p.isIdent("pure") || p.isIdent("fn"):
			if err := p.parseFunc(exported); err != nil {
				return nil, err
			}
		default:
			t := p.peek()
			return nil, fmt.Errorf("line %d: unexpected top-level token %q", t.line, t.val)
		}
	}
	return prog, nil
}

func (p *f5Parser) parseProfile() error {
	p.next() // profile
	p.prog.HasProfile = true
	hasNewlineAfterProfile := p.peek().kind == tkNewline
	for {
		if hasNewlineAfterProfile {
			p.skipNL()
			if p.isIdent("end") {
				p.next()
				return nil
			}
		} else if p.peek().kind == tkNewline || p.peek().kind == tkEOF {
			return nil
		} else if p.isIdent("end") {
			p.next()
			return nil
		}
		if p.peek().kind == tkEOF {
			return errors.New("profile: missing 'end'")
		}
		key, err := p.expectAnyIdent()
		if err != nil {
			return err
		}
		switch key {
		case "name":
			t := p.next()
			if t.kind != tkStr {
				return fmt.Errorf("profile name: expected string, got %q", t.val)
			}
			p.prog.Profile.Name = t.val
		case "max_loop_steps":
			t := p.next()
			if t.kind != tkInt {
				return fmt.Errorf("profile max_loop_steps: expected int, got %q", t.val)
			}
			p.prog.Profile.MaxLoopSteps = t.iVal
		case "max_alloc_bytes":
			t := p.next()
			if t.kind != tkInt {
				return fmt.Errorf("profile max_alloc_bytes: expected int, got %q", t.val)
			}
			p.prog.Profile.MaxAllocBytes = t.iVal
		case "max_call_depth":
			t := p.next()
			if t.kind != tkInt {
				return fmt.Errorf("profile max_call_depth: expected int, got %q", t.val)
			}
			p.prog.Profile.MaxCallDepth = t.iVal
		case "allow_float64":
			t := p.next()
			if t.kind != tkIdent || (t.val != "true" && t.val != "false") {
				return fmt.Errorf("profile allow_float64: expected bool, got %q", t.val)
			}
			b := t.val == "true"
			p.prog.Profile.AllowFloat64 = &b
		default:
			p.next()
		}
	}
}

func (p *f5Parser) parseChoice(exported bool) error {
	p.next() // choice
	name, err := p.expectAnyIdent()
	if err != nil {
		return err
	}
	if _, dup := p.prog.Choices[name]; dup {
		return fmt.Errorf("duplicate choice %q", name)
	}
	var variants []string
	for {
		p.skipNL()
		if p.isIdent("end") {
			p.next()
			break
		}
		if p.peek().kind == tkEOF {
			return fmt.Errorf("choice %q missing 'end'", name)
		}
		v, err := p.expectAnyIdent()
		if err != nil {
			return err
		}
		variants = append(variants, v)
	}
	p.prog.Choices[name] = F5Choice{Exported: exported, Name: name, Variants: variants}
	p.prog.ChoiceOrder = append(p.prog.ChoiceOrder, name)
	return nil
}

func (p *f5Parser) parseTypeExpr() (string, error) {
	name, err := p.expectAnyIdent()
	if err != nil {
		return "", err
	}
	if name == "Float64" || name == "float64" {
		p.prog.UsesFloat64 = true
	}
	if p.isSym("<") {
		p.next()
		var args []string
		for !p.isSym(">") && !p.isSym(">>") && p.peek().kind != tkEOF {
			if p.peek().kind == tkInt {
				t := p.next()
				args = append(args, t.val)
			} else {
				sub, err := p.parseTypeExpr()
				if err != nil {
					return "", err
				}
				args = append(args, sub)
			}
			if p.isSym(",") {
				p.next()
			}
		}
		if p.isSym(">>") {
			p.toks[p.pos].val = ">"
		} else if err := p.expectSym(">"); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s<%s>", name, strings.Join(args, ", ")), nil
	}
	return name, nil
}

func (p *f5Parser) parseRecord(exported bool) error {
	p.next() // record
	name, err := p.expectAnyIdent()
	if err != nil {
		return err
	}
	if _, dup := p.prog.Records[name]; dup {
		return fmt.Errorf("duplicate record %q", name)
	}
	var fields []F5Field
	for {
		p.skipNL()
		if p.isIdent("end") {
			p.next()
			break
		}
		if p.peek().kind == tkEOF {
			return fmt.Errorf("record %q missing 'end'", name)
		}
		fn, err := p.expectAnyIdent()
		if err != nil {
			return err
		}
		if err := p.expectSym(":"); err != nil {
			return err
		}
		ft, err := p.parseTypeExpr()
		if err != nil {
			return err
		}
		fields = append(fields, F5Field{Name: fn, Type: ft})
	}
	p.prog.Records[name] = F5Record{Exported: exported, Name: name, Fields: fields}
	p.prog.RecordOrder = append(p.prog.RecordOrder, name)
	return nil
}

func (p *f5Parser) parseFunc(exported bool) error {
	pure := false
	if p.isIdent("pure") {
		p.next()
		pure = true
	}
	if err := p.expectIdent("fn"); err != nil {
		return err
	}
	name, err := p.expectAnyIdent()
	if err != nil {
		return err
	}
	if _, dup := p.prog.Functions[name]; dup {
		return fmt.Errorf("duplicate function %q", name)
	}
	if err := p.expectSym("("); err != nil {
		return err
	}
	var params []F5Param
	for !p.isSym(")") && p.peek().kind != tkEOF {
		pn, err := p.expectAnyIdent()
		if err != nil {
			return err
		}
		if err := p.expectSym(":"); err != nil {
			return err
		}
		pt, err := p.parseTypeExpr()
		if err != nil {
			return err
		}
		params = append(params, F5Param{Name: pn, Type: pt})
		if p.isSym(",") {
			p.next()
		}
	}
	if err := p.expectSym(")"); err != nil {
		return err
	}
	if err := p.expectSym("->"); err != nil {
		return err
	}
	retType, err := p.parseTypeExpr()
	if err != nil {
		return err
	}
	if p.isSym("!") {
		p.next()
		if p.isSym("{") {
			p.next()
			for !p.isSym("}") && p.peek().kind != tkEOF {
				p.next()
			}
			if err := p.expectSym("}"); err != nil {
				return err
			}
		}
	}
	p.skipNL()
	blk, err := p.parseBlock("end")
	if err != nil {
		return fmt.Errorf("fn %s: %w", name, err)
	}
	if err := p.expectIdent("end"); err != nil {
		return fmt.Errorf("fn %s: %w", name, err)
	}
	p.prog.Functions[name] = F5Func{
		Exported:   exported,
		Pure:       pure,
		Name:       name,
		Params:     params,
		ReturnType: retType,
		Body:       blk,
	}
	p.prog.FuncOrder = append(p.prog.FuncOrder, name)
	p.prog.DeclaredFuncs++
	return nil
}

func (p *f5Parser) parseBlock(stops ...string) (*f5Block, error) {
	blk := &f5Block{}
	isStop := func() bool {
		if p.peek().kind == tkEOF {
			return true
		}
		if p.peek().kind == tkIdent {
			return slices.Contains(stops, p.peek().val)
		}
		return false
	}
	for {
		p.skipNL()
		if isStop() {
			break
		}
		st, err := p.parseStmt()
		if err != nil {
			return nil, err
		}
		blk.stmts = append(blk.stmts, st)
	}
	return blk, nil
}

func (p *f5Parser) parseStmt() (f5Stmt, error) {
	if p.isIdent("let") {
		p.next()
		mut := false
		if p.isIdent("mut") {
			p.next()
			mut = true
		}
		name, err := p.expectAnyIdent()
		if err != nil {
			return f5Stmt{}, err
		}
		typ := ""
		if p.isSym(":") {
			p.next()
			typ, err = p.parseTypeExpr()
			if err != nil {
				return f5Stmt{}, err
			}
		}
		if err := p.expectSym("="); err != nil {
			return f5Stmt{}, err
		}
		ex, err := p.parseExpr()
		if err != nil {
			return f5Stmt{}, err
		}
		return f5Stmt{kind: stLet, name: name, mutable: mut, typ: typ, expr: ex}, nil
	}
	if p.isIdent("return") {
		p.next()
		ex, err := p.parseExpr()
		if err != nil {
			return f5Stmt{}, err
		}
		return f5Stmt{kind: stReturn, expr: ex}, nil
	}
	if p.peek().kind == tkIdent && p.pos+1 < len(p.toks) && p.toks[p.pos+1].kind == tkSym && p.toks[p.pos+1].val == "=" {
		name := p.next().val
		p.next() // =
		ex, err := p.parseExpr()
		if err != nil {
			return f5Stmt{}, err
		}
		return f5Stmt{kind: stAssign, name: name, expr: ex}, nil
	}
	ex, err := p.parseExpr()
	if err != nil {
		return f5Stmt{}, err
	}
	return f5Stmt{kind: stExpr, expr: ex}, nil
}

func (p *f5Parser) parseExpr() (*f5Expr, error) {
	return p.parseOr()
}

func (p *f5Parser) parseOr() (*f5Expr, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.isSym("||") {
		p.next()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = &f5Expr{kind: exBin, op: "||", left: left, right: right}
	}
	return left, nil
}

func (p *f5Parser) parseAnd() (*f5Expr, error) {
	left, err := p.parseCmp()
	if err != nil {
		return nil, err
	}
	for p.isSym("&&") {
		p.next()
		right, err := p.parseCmp()
		if err != nil {
			return nil, err
		}
		left = &f5Expr{kind: exBin, op: "&&", left: left, right: right}
	}
	return left, nil
}

func (p *f5Parser) parseCmp() (*f5Expr, error) {
	left, err := p.parseShift()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind == tkSym && (t.val == "==" || t.val == "!=" || t.val == "<" || t.val == "<=" || t.val == ">" || t.val == ">=") {
			op := p.next().val
			right, err := p.parseShift()
			if err != nil {
				return nil, err
			}
			left = &f5Expr{kind: exBin, op: op, left: left, right: right}
			continue
		}
		break
	}
	return left, nil
}

func (p *f5Parser) parseShift() (*f5Expr, error) {
	left, err := p.parseAdd()
	if err != nil {
		return nil, err
	}
	for p.isSym("<<") || p.isSym(">>") {
		op := p.next().val
		right, err := p.parseAdd()
		if err != nil {
			return nil, err
		}
		left = &f5Expr{kind: exBin, op: op, left: left, right: right}
	}
	return left, nil
}

func (p *f5Parser) parseAdd() (*f5Expr, error) {
	left, err := p.parseMul()
	if err != nil {
		return nil, err
	}
	for p.isSym("+") || p.isSym("-") {
		op := p.next().val
		right, err := p.parseMul()
		if err != nil {
			return nil, err
		}
		left = &f5Expr{kind: exBin, op: op, left: left, right: right}
	}
	return left, nil
}

func (p *f5Parser) parseMul() (*f5Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.isSym("*") || p.isSym("/") || p.isSym("%") {
		op := p.next().val
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = &f5Expr{kind: exBin, op: op, left: left, right: right}
	}
	return left, nil
}

func (p *f5Parser) parseUnary() (*f5Expr, error) {
	if p.isSym("!") || p.isSym("-") {
		op := p.next().val
		sub, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &f5Expr{kind: exUnary, op: op, left: sub}, nil
	}
	return p.parsePostfix()
}

func (p *f5Parser) parsePostfix() (*f5Expr, error) {
	expr, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	for {
		if p.isSym(".") {
			p.next()
			field, err := p.expectAnyIdent()
			if err != nil {
				return nil, err
			}
			expr = &f5Expr{kind: exField, left: expr, sVal: field}
			continue
		}
		if p.isSym("(") {
			p.next()
			var args []*f5Expr
			for !p.isSym(")") && p.peek().kind != tkEOF {
				a, err := p.parseExpr()
				if err != nil {
					return nil, err
				}
				args = append(args, a)
				if p.isSym(",") {
					p.next()
				}
			}
			if err := p.expectSym(")"); err != nil {
				return nil, err
			}
			expr = &f5Expr{kind: exCall, left: expr, args: args}
			continue
		}
		break
	}
	return expr, nil
}

func (p *f5Parser) parsePrimary() (*f5Expr, error) {
	t := p.peek()
	switch {
	case p.isIdent("if"):
		return p.parseIf()
	case p.isIdent("match"):
		return p.parseMatch()
	case p.isIdent("fold"):
		return p.parseFold()
	case p.isIdent("true"):
		p.next()
		return &f5Expr{kind: exBool, bVal: true}, nil
	case p.isIdent("false"):
		p.next()
		return &f5Expr{kind: exBool, bVal: false}, nil
	case t.kind == tkInt:
		p.next()
		return &f5Expr{kind: exInt, uVal: t.uVal, iVal: t.iVal, isU: t.isU, isI: t.isI}, nil
	case t.kind == tkStr:
		p.next()
		return &f5Expr{kind: exStr, sVal: t.val}, nil
	case p.isSym("("):
		p.next()
		if p.isSym(")") {
			p.next()
			return &f5Expr{kind: exUnit}, nil
		}
		ex, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if err := p.expectSym(")"); err != nil {
			return nil, err
		}
		return ex, nil
	case p.isSym("["):
		p.next()
		var items []*f5Expr
		for !p.isSym("]") && p.peek().kind != tkEOF {
			it, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			items = append(items, it)
			if p.isSym(",") {
				p.next()
			}
		}
		if err := p.expectSym("]"); err != nil {
			return nil, err
		}
		return &f5Expr{kind: exSeqLit, items: items}, nil
	case t.kind == tkIdent:
		name := p.next().val
		if p.isSym("{") {
			return p.parseRecordLit(name)
		}
		return &f5Expr{kind: exIdent, sVal: name}, nil
	default:
		return nil, fmt.Errorf("line %d: unexpected token %q in expression", t.line, t.val)
	}
}

func (p *f5Parser) parseRecordLit(typeName string) (*f5Expr, error) {
	p.next() // {
	var spread *f5Expr
	var fields []f5RecordFieldInit
	for {
		p.skipNL()
		if p.isSym("}") {
			p.next()
			break
		}
		if p.peek().kind == tkEOF {
			return nil, fmt.Errorf("record %q literal missing '}'", typeName)
		}
		if p.isSym("..") {
			p.next()
			sp, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			spread = sp
			if p.isSym(",") {
				p.next()
			}
			continue
		}
		fn, err := p.expectAnyIdent()
		if err != nil {
			return nil, err
		}
		if err := p.expectSym(":"); err != nil {
			return nil, err
		}
		val, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		fields = append(fields, f5RecordFieldInit{name: fn, val: val})
		if p.isSym(",") {
			p.next()
		}
	}
	return &f5Expr{kind: exRecordLit, sVal: typeName, spread: spread, fields: fields}, nil
}

func (p *f5Parser) parseIf() (*f5Expr, error) {
	p.next() // if
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if err := p.expectIdent("then"); err != nil {
		return nil, err
	}
	thenBlk, err := p.parseBlock("else", "end")
	if err != nil {
		return nil, err
	}
	var elseBlk *f5Block
	if p.isIdent("else") {
		p.next()
		elseBlk, err = p.parseBlock("end")
		if err != nil {
			return nil, err
		}
	}
	if err := p.expectIdent("end"); err != nil {
		return nil, err
	}
	return &f5Expr{kind: exIf, cond: cond, thenBlk: thenBlk, elseBlk: elseBlk}, nil
}

func (p *f5Parser) parseMatch() (*f5Expr, error) {
	p.next() // match
	scrut, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	var arms []f5MatchArm
	for {
		p.skipNL()
		if p.isIdent("end") {
			p.next()
			break
		}
		if p.peek().kind == tkEOF {
			return nil, errors.New("match missing 'end'")
		}
		pat, err := p.parseMatchPat()
		if err != nil {
			return nil, err
		}
		if err := p.expectSym("->"); err != nil {
			return nil, err
		}
		var body *f5Block
		if p.peek().kind == tkNewline {
			p.skipNL()
			body, err = p.parseBlock("end")
			if err != nil {
				return nil, err
			}
			if err := p.expectIdent("end"); err != nil {
				return nil, err
			}
		} else {
			ex, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			body = &f5Block{stmts: []f5Stmt{{kind: stExpr, expr: ex}}}
		}
		arms = append(arms, f5MatchArm{pat: pat, body: body})
	}
	return &f5Expr{kind: exMatch, scrutinee: scrut, arms: arms}, nil
}

func (p *f5Parser) parseMatchPat() (f5MatchPat, error) {
	t := p.peek()
	if p.isIdent("_") {
		p.next()
		return f5MatchPat{wildcard: true}, nil
	}
	if p.isIdent("true") || p.isIdent("false") {
		v := p.next().val == "true"
		return f5MatchPat{hasBool: true, bVal: v}, nil
	}
	if t.kind == tkInt {
		p.next()
		return f5MatchPat{hasInt: true, iVal: t.iVal}, nil
	}
	id, err := p.expectAnyIdent()
	if err != nil {
		return f5MatchPat{}, err
	}
	switch id {
	case "None":
		return f5MatchPat{isNone: true}, nil
	case "Some":
		if err := p.expectSym("("); err != nil {
			return f5MatchPat{}, err
		}
		sub, err := p.expectAnyIdent()
		if err != nil {
			return f5MatchPat{}, err
		}
		if err := p.expectSym(")"); err != nil {
			return f5MatchPat{}, err
		}
		return f5MatchPat{isSome: true, subVar: sub}, nil
	case "Ok":
		if err := p.expectSym("("); err != nil {
			return f5MatchPat{}, err
		}
		sub, err := p.expectAnyIdent()
		if err != nil {
			return f5MatchPat{}, err
		}
		if err := p.expectSym(")"); err != nil {
			return f5MatchPat{}, err
		}
		return f5MatchPat{isOk: true, subVar: sub}, nil
	case "Err":
		if err := p.expectSym("("); err != nil {
			return f5MatchPat{}, err
		}
		sub, err := p.expectAnyIdent()
		if err != nil {
			return f5MatchPat{}, err
		}
		if err := p.expectSym(")"); err != nil {
			return f5MatchPat{}, err
		}
		return f5MatchPat{isErr: true, subVar: sub}, nil
	}
	if p.isSym(".") {
		p.next()
		variant, err := p.expectAnyIdent()
		if err != nil {
			return f5MatchPat{}, err
		}
		return f5MatchPat{typeName: id, variant: variant}, nil
	}
	return f5MatchPat{varName: id}, nil
}

func (p *f5Parser) parseFold() (*f5Expr, error) {
	p.next() // fold
	seqEx, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if err := p.expectIdent("init"); err != nil {
		return nil, err
	}
	initEx, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if err := p.expectIdent("max_steps"); err != nil {
		return nil, err
	}
	maxTok := p.next()
	if maxTok.kind != tkInt || maxTok.iVal <= 0 {
		return nil, fmt.Errorf("fold max_steps must be positive integer, got %q", maxTok.val)
	}
	if err := p.expectSym("|"); err != nil {
		return nil, err
	}
	accName, err := p.expectAnyIdent()
	if err != nil {
		return nil, err
	}
	if err := p.expectSym(","); err != nil {
		return nil, err
	}
	itemName, err := p.expectAnyIdent()
	if err != nil {
		return nil, err
	}
	if err := p.expectSym(","); err != nil {
		return nil, err
	}
	idxName, err := p.expectAnyIdent()
	if err != nil {
		return nil, err
	}
	if err := p.expectSym("|"); err != nil {
		return nil, err
	}
	p.skipNL()
	body, err := p.parseBlock("end")
	if err != nil {
		return nil, err
	}
	if err := p.expectIdent("end"); err != nil {
		return nil, err
	}
	return &f5Expr{
		kind:     exFold,
		foldSeq:  seqEx,
		foldInit: initEx,
		foldMax:  maxTok.iVal,
		accName:  accName,
		itemName: itemName,
		idxName:  idxName,
		foldBody: body,
	}, nil
}
