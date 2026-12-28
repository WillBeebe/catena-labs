package advanced

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// F5ValKind tags runtime values inside the bounded Fari 5 AST evaluator.
type F5ValKind uint8

const (
	ValUnit F5ValKind = iota
	ValBool
	ValU64
	ValI64
	ValString
	ValChoice
	ValRecord
	ValSeq
	ValOption
	ValResult
	ValFoldCtrl
)

// F5Value represents an immutable runtime value produced by the Fari 5 AST evaluator.
type F5Value struct {
	Kind      F5ValKind
	B         bool
	U         uint64
	I         int64
	S         string
	TypeName  string
	Variant   string
	Fields    map[string]F5Value
	Items     []F5Value
	Some      bool
	Inner     *F5Value
	Ok        bool
	FoldBreak bool
}

func VUnit() F5Value               { return F5Value{Kind: ValUnit} }
func VBool(b bool) F5Value         { return F5Value{Kind: ValBool, B: b} }
func VU64(u uint64) F5Value        { return F5Value{Kind: ValU64, U: u} }
func VI64(i int64) F5Value         { return F5Value{Kind: ValI64, I: i} }
func VString(s string) F5Value     { return F5Value{Kind: ValString, S: s} }
func VChoice(t, v string) F5Value  { return F5Value{Kind: ValChoice, TypeName: t, Variant: v} }
func VSeq(items []F5Value) F5Value { return F5Value{Kind: ValSeq, Items: slices.Clone(items)} }
func VNone() F5Value               { return F5Value{Kind: ValOption, Some: false} }
func VSome(v F5Value) F5Value      { return F5Value{Kind: ValOption, Some: true, Inner: &v} }
func VOk(v F5Value) F5Value        { return F5Value{Kind: ValResult, Ok: true, Inner: &v} }
func VErr(v F5Value) F5Value       { return F5Value{Kind: ValResult, Ok: false, Inner: &v} }
func VRecord(t string, fields map[string]F5Value) F5Value {
	cp := make(map[string]F5Value, len(fields))
	for k, v := range fields {
		cp[k] = v
	}
	return F5Value{Kind: ValRecord, TypeName: t, Fields: cp}
}

// f5Env executes parsed Fari 5 functions with strict step and depth bounds.
type f5Env struct {
	prog     *F5Program
	steps    int64
	maxSteps int64
	maxDepth int64
	depth    int64
}

// Eval invokes fnName on p with args under the program's step and call-depth profile caps.
func (p *F5Program) Eval(fnName string, args ...F5Value) (F5Value, int64, error) {
	maxSteps := p.Profile.MaxLoopSteps
	if maxSteps <= 0 {
		maxSteps = 128
	}
	maxDepth := p.Profile.MaxCallDepth
	if maxDepth <= 0 {
		maxDepth = 8
	}
	env := &f5Env{
		prog:     p,
		maxSteps: maxSteps,
		maxDepth: maxDepth,
	}
	val, err := env.callFunc(fnName, args)
	return val, env.steps, err
}

func (e *f5Env) step() error {
	e.steps++
	if e.steps > e.maxSteps {
		return fmt.Errorf("fari5 runtime: step count %d exceeded max_loop_steps %d", e.steps, e.maxSteps)
	}
	return nil
}

func (e *f5Env) callFunc(name string, args []F5Value) (F5Value, error) {
	fn, ok := e.prog.Functions[name]
	if !ok {
		return F5Value{}, fmt.Errorf("fari5 runtime: unknown function %q", name)
	}
	if len(args) != len(fn.Params) {
		return F5Value{}, fmt.Errorf("fari5 runtime: fn %s expects %d args, got %d", name, len(fn.Params), len(args))
	}
	if e.depth >= e.maxDepth {
		return F5Value{}, fmt.Errorf("fari5 runtime: call depth exceeded %d", e.maxDepth)
	}
	e.depth++
	defer func() { e.depth-- }()

	scope := make(map[string]F5Value, len(fn.Params))
	for i, prm := range fn.Params {
		scope[prm.Name] = args[i]
	}
	val, _, err := e.evalBlock(fn.Body, scope)
	if err != nil {
		return F5Value{}, err
	}
	return val, nil
}

func cloneScope(parent map[string]F5Value) map[string]F5Value {
	cp := make(map[string]F5Value, len(parent))
	for k, v := range parent {
		cp[k] = v
	}
	return cp
}

func (e *f5Env) evalBlock(blk *f5Block, scope map[string]F5Value) (F5Value, bool, error) {
	local := cloneScope(scope)
	last := VUnit()
	for _, st := range blk.stmts {
		switch st.kind {
		case stLet:
			v, err := e.evalExpr(st.expr, local)
			if err != nil {
				return F5Value{}, false, err
			}
			local[st.name] = v
			last = v
		case stAssign:
			v, err := e.evalExpr(st.expr, local)
			if err != nil {
				return F5Value{}, false, err
			}
			if _, exists := scope[st.name]; exists {
				scope[st.name] = v
			}
			local[st.name] = v
			last = v
		case stReturn:
			v, err := e.evalExpr(st.expr, local)
			if err != nil {
				return F5Value{}, false, err
			}
			return v, true, nil
		case stExpr:
			v, err := e.evalExpr(st.expr, local)
			if err != nil {
				return F5Value{}, false, err
			}
			last = v
		}
	}
	return last, false, nil
}

func (e *f5Env) evalExpr(ex *f5Expr, scope map[string]F5Value) (F5Value, error) {
	switch ex.kind {
	case exUnit:
		return VUnit(), nil
	case exBool:
		return VBool(ex.bVal), nil
	case exStr:
		return VString(ex.sVal), nil
	case exInt:
		if ex.isU {
			return VU64(ex.uVal), nil
		}
		return VI64(ex.iVal), nil
	case exIdent:
		if v, ok := scope[ex.sVal]; ok {
			return v, nil
		}
		if ex.sVal == "None" {
			return VNone(), nil
		}
		return F5Value{}, fmt.Errorf("fari5 runtime: unbound identifier %q", ex.sVal)
	case exUnary:
		v, err := e.evalExpr(ex.left, scope)
		if err != nil {
			return F5Value{}, err
		}
		switch ex.op {
		case "!":
			if v.Kind != ValBool {
				return F5Value{}, errors.New("fari5 runtime: '!' requires Bool")
			}
			return VBool(!v.B), nil
		case "-":
			if v.Kind != ValI64 {
				return F5Value{}, errors.New("fari5 runtime: unary '-' requires Int64")
			}
			return VI64(-v.I), nil
		}
	case exBin:
		if ex.op == "&&" {
			l, err := e.evalExpr(ex.left, scope)
			if err != nil {
				return F5Value{}, err
			}
			if !l.B {
				return VBool(false), nil
			}
			r, err := e.evalExpr(ex.right, scope)
			if err != nil {
				return F5Value{}, err
			}
			return VBool(r.B), nil
		}
		if ex.op == "||" {
			l, err := e.evalExpr(ex.left, scope)
			if err != nil {
				return F5Value{}, err
			}
			if l.B {
				return VBool(true), nil
			}
			r, err := e.evalExpr(ex.right, scope)
			if err != nil {
				return F5Value{}, err
			}
			return VBool(r.B), nil
		}
		l, err := e.evalExpr(ex.left, scope)
		if err != nil {
			return F5Value{}, err
		}
		r, err := e.evalExpr(ex.right, scope)
		if err != nil {
			return F5Value{}, err
		}
		return evalBinary(ex.op, l, r)
	case exField:
		if ex.left.kind == exIdent {
			if ch, ok := e.prog.Choices[ex.left.sVal]; ok {
				if !slices.Contains(ch.Variants, ex.sVal) {
					return F5Value{}, fmt.Errorf("fari5 runtime: unknown variant %s.%s", ex.left.sVal, ex.sVal)
				}
				return VChoice(ch.Name, ex.sVal), nil
			}
		}
		v, err := e.evalExpr(ex.left, scope)
		if err != nil {
			return F5Value{}, err
		}
		if v.Kind != ValRecord {
			return F5Value{}, fmt.Errorf("fari5 runtime: field %q access on non-record", ex.sVal)
		}
		fv, ok := v.Fields[ex.sVal]
		if !ok {
			return F5Value{}, fmt.Errorf("fari5 runtime: missing field %q on %s", ex.sVal, v.TypeName)
		}
		return fv, nil
	case exRecordLit:
		fields := make(map[string]F5Value)
		if ex.spread != nil {
			base, err := e.evalExpr(ex.spread, scope)
			if err != nil {
				return F5Value{}, err
			}
			if base.Kind != ValRecord {
				return F5Value{}, errors.New("fari5 runtime: spread base must be record")
			}
			for k, v := range base.Fields {
				fields[k] = v
			}
		}
		for _, fi := range ex.fields {
			val, err := e.evalExpr(fi.val, scope)
			if err != nil {
				return F5Value{}, err
			}
			fields[fi.name] = val
		}
		return VRecord(ex.sVal, fields), nil
	case exSeqLit:
		items := make([]F5Value, 0, len(ex.items))
		for _, it := range ex.items {
			v, err := e.evalExpr(it, scope)
			if err != nil {
				return F5Value{}, err
			}
			items = append(items, v)
		}
		return VSeq(items), nil
	case exIf:
		cond, err := e.evalExpr(ex.cond, scope)
		if err != nil {
			return F5Value{}, err
		}
		if cond.Kind != ValBool {
			return F5Value{}, errors.New("fari5 runtime: if condition must be Bool")
		}
		if cond.B {
			v, _, err := e.evalBlock(ex.thenBlk, scope)
			return v, err
		}
		if ex.elseBlk != nil {
			v, _, err := e.evalBlock(ex.elseBlk, scope)
			return v, err
		}
		return VUnit(), nil
	case exMatch:
		scrut, err := e.evalExpr(ex.scrutinee, scope)
		if err != nil {
			return F5Value{}, err
		}
		for _, arm := range ex.arms {
			if matched, bindings := matchPattern(arm.pat, scrut); matched {
				subScope := cloneScope(scope)
				for k, v := range bindings {
					subScope[k] = v
				}
				v, _, err := e.evalBlock(arm.body, subScope)
				return v, err
			}
		}
		return F5Value{}, errors.New("fari5 runtime: non-exhaustive match")
	case exFold:
		seqVal, err := e.evalExpr(ex.foldSeq, scope)
		if err != nil {
			return F5Value{}, err
		}
		if seqVal.Kind != ValSeq {
			return F5Value{}, errors.New("fari5 runtime: fold target must be Seq")
		}
		acc, err := e.evalExpr(ex.foldInit, scope)
		if err != nil {
			return F5Value{}, err
		}
		limit := ex.foldMax
		for idx := 0; idx < len(seqVal.Items); idx++ {
			if int64(idx) >= limit {
				return F5Value{}, fmt.Errorf("fari5 runtime: fold iterations exceeded max_steps %d", limit)
			}
			if err := e.step(); err != nil {
				return F5Value{}, err
			}
			subScope := cloneScope(scope)
			subScope[ex.accName] = acc
			subScope[ex.itemName] = seqVal.Items[idx]
			subScope[ex.idxName] = VU64(uint64(idx))
			res, _, err := e.evalBlock(ex.foldBody, subScope)
			if err != nil {
				return F5Value{}, err
			}
			if res.Kind == ValFoldCtrl {
				if res.Inner != nil {
					acc = *res.Inner
				}
				if res.FoldBreak {
					break
				}
				continue
			}
			acc = res
		}
		return acc, nil
	case exCall:
		if ex.left.kind != exIdent {
			return F5Value{}, errors.New("fari5 runtime: call target must be identifier")
		}
		fnName := ex.left.sVal
		args := make([]F5Value, len(ex.args))
		for i, a := range ex.args {
			v, err := e.evalExpr(a, scope)
			if err != nil {
				return F5Value{}, err
			}
			args[i] = v
		}
		return e.evalBuiltinOrCall(fnName, args)
	}
	return F5Value{}, errors.New("fari5 runtime: unsupported expression")
}

func (e *f5Env) evalBuiltinOrCall(name string, args []F5Value) (F5Value, error) {
	switch name {
	case "fold_continue":
		if len(args) != 1 {
			return F5Value{}, errors.New("fold_continue requires 1 arg")
		}
		v := args[0]
		return F5Value{Kind: ValFoldCtrl, FoldBreak: false, Inner: &v}, nil
	case "fold_break":
		if len(args) != 1 {
			return F5Value{}, errors.New("fold_break requires 1 arg")
		}
		v := args[0]
		return F5Value{Kind: ValFoldCtrl, FoldBreak: true, Inner: &v}, nil
	case "Some":
		if len(args) != 1 {
			return F5Value{}, errors.New("Some requires 1 arg")
		}
		return VSome(args[0]), nil
	case "Ok":
		if len(args) != 1 {
			return F5Value{}, errors.New("Ok requires 1 arg")
		}
		return VOk(args[0]), nil
	case "Err":
		if len(args) != 1 {
			return F5Value{}, errors.New("Err requires 1 arg")
		}
		return VErr(args[0]), nil
	case "seq_len":
		if len(args) != 1 || args[0].Kind != ValSeq {
			return F5Value{}, errors.New("seq_len requires 1 Seq arg")
		}
		return VU64(uint64(len(args[0].Items))), nil
	case "seq_get":
		if len(args) != 2 || args[0].Kind != ValSeq || args[1].Kind != ValU64 {
			return F5Value{}, errors.New("seq_get requires (Seq, UInt64)")
		}
		idx := args[1].U
		if idx >= uint64(len(args[0].Items)) {
			return VNone(), nil
		}
		return VSome(args[0].Items[idx]), nil
	case "seq_append":
		if len(args) != 2 || args[0].Kind != ValSeq {
			return F5Value{}, errors.New("seq_append requires (Seq, elem)")
		}
		next := append(slices.Clone(args[0].Items), args[1])
		return VSeq(next), nil
	case "seq_slice":
		if len(args) != 3 || args[0].Kind != ValSeq || args[1].Kind != ValU64 || args[2].Kind != ValU64 {
			return F5Value{}, errors.New("seq_slice requires (Seq, UInt64, UInt64)")
		}
		lo, hi := args[1].U, args[2].U
		n := uint64(len(args[0].Items))
		if lo > hi || hi > n {
			return VErr(VString("slice_out_of_bounds")), nil
		}
		return VOk(VSeq(slices.Clone(args[0].Items[lo:hi]))), nil
	default:
		if err := e.step(); err != nil {
			return F5Value{}, err
		}
		return e.callFunc(name, args)
	}
}

func evalBinary(op string, l, r F5Value) (F5Value, error) {
	if op == "==" || op == "!=" {
		eq := valuesEqual(l, r)
		if op == "!=" {
			eq = !eq
		}
		return VBool(eq), nil
	}
	if l.Kind == ValU64 && r.Kind == ValU64 {
		switch op {
		case "<":
			return VBool(l.U < r.U), nil
		case "<=":
			return VBool(l.U <= r.U), nil
		case ">":
			return VBool(l.U > r.U), nil
		case ">=":
			return VBool(l.U >= r.U), nil
		case "+":
			if l.U > math.MaxUint64-r.U {
				return F5Value{}, errors.New("fari5 runtime: uint64 add overflow")
			}
			return VU64(l.U + r.U), nil
		case "-":
			if l.U < r.U {
				return F5Value{}, errors.New("fari5 runtime: uint64 sub underflow")
			}
			return VU64(l.U - r.U), nil
		case "*":
			if l.U != 0 && r.U > math.MaxUint64/l.U {
				return F5Value{}, errors.New("fari5 runtime: uint64 mul overflow")
			}
			return VU64(l.U * r.U), nil
		case "/":
			if r.U == 0 {
				return F5Value{}, errors.New("fari5 runtime: division by zero")
			}
			return VU64(l.U / r.U), nil
		case "%":
			if r.U == 0 {
				return F5Value{}, errors.New("fari5 runtime: modulo by zero")
			}
			return VU64(l.U % r.U), nil
		case ">>":
			if r.U >= 64 {
				return F5Value{}, errors.New("fari5 runtime: shift out of range")
			}
			return VU64(l.U >> r.U), nil
		case "<<":
			if r.U >= 64 {
				return F5Value{}, errors.New("fari5 runtime: shift out of range")
			}
			return VU64(l.U << r.U), nil
		}
	}
	if l.Kind == ValI64 && r.Kind == ValI64 {
		switch op {
		case "<":
			return VBool(l.I < r.I), nil
		case "<=":
			return VBool(l.I <= r.I), nil
		case ">":
			return VBool(l.I > r.I), nil
		case ">=":
			return VBool(l.I >= r.I), nil
		case "+":
			return VI64(l.I + r.I), nil
		case "-":
			return VI64(l.I - r.I), nil
		case "*":
			return VI64(l.I * r.I), nil
		case "/":
			if r.I == 0 {
				return F5Value{}, errors.New("fari5 runtime: division by zero")
			}
			return VI64(l.I / r.I), nil
		case "%":
			if r.I == 0 {
				return F5Value{}, errors.New("fari5 runtime: modulo by zero")
			}
			return VI64(l.I % r.I), nil
		}
	}
	return F5Value{}, fmt.Errorf("fari5 runtime: incompatible operands for %q (%d vs %d)", op, l.Kind, r.Kind)
}

func valuesEqual(a, b F5Value) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case ValUnit:
		return true
	case ValBool:
		return a.B == b.B
	case ValU64:
		return a.U == b.U
	case ValI64:
		return a.I == b.I
	case ValString:
		return a.S == b.S
	case ValChoice:
		return a.TypeName == b.TypeName && a.Variant == b.Variant
	case ValOption:
		if a.Some != b.Some {
			return false
		}
		if !a.Some {
			return true
		}
		return valuesEqual(*a.Inner, *b.Inner)
	case ValResult:
		if a.Ok != b.Ok {
			return false
		}
		return valuesEqual(*a.Inner, *b.Inner)
	case ValSeq:
		if len(a.Items) != len(b.Items) {
			return false
		}
		for i := range a.Items {
			if !valuesEqual(a.Items[i], b.Items[i]) {
				return false
			}
		}
		return true
	case ValRecord:
		if a.TypeName != b.TypeName || len(a.Fields) != len(b.Fields) {
			return false
		}
		for k, av := range a.Fields {
			bv, ok := b.Fields[k]
			if !ok || !valuesEqual(av, bv) {
				return false
			}
		}
		return true
	}
	return false
}

func matchPattern(pat f5MatchPat, v F5Value) (bool, map[string]F5Value) {
	if pat.wildcard {
		return true, nil
	}
	if pat.hasBool {
		return v.Kind == ValBool && v.B == pat.bVal, nil
	}
	if pat.hasInt {
		return v.Kind == ValI64 && v.I == pat.iVal, nil
	}
	if pat.isNone {
		return v.Kind == ValOption && !v.Some, nil
	}
	if pat.isSome {
		if v.Kind == ValOption && v.Some && v.Inner != nil {
			return true, map[string]F5Value{pat.subVar: *v.Inner}
		}
		return false, nil
	}
	if pat.isOk {
		if v.Kind == ValResult && v.Ok && v.Inner != nil {
			return true, map[string]F5Value{pat.subVar: *v.Inner}
		}
		return false, nil
	}
	if pat.isErr {
		if v.Kind == ValResult && !v.Ok && v.Inner != nil {
			return true, map[string]F5Value{pat.subVar: *v.Inner}
		}
		return false, nil
	}
	if pat.typeName != "" {
		if v.Kind == ValChoice && v.TypeName == pat.typeName && v.Variant == pat.variant {
			return true, nil
		}
		return false, nil
	}
	if pat.varName != "" {
		if v.Kind == ValChoice && v.Variant == pat.varName {
			return true, nil
		}
		return true, map[string]F5Value{pat.varName: v}
	}
	return false, nil
}
