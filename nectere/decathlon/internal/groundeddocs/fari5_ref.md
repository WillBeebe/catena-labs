# Fari 5 Language Reference

Fari 5 is a statically typed, bounded, deterministic language for pure application logic and policy modules. Compound blocks close with `end`; `#` starts a line comment.

## Header, Module, and Profile

```fari
fari 5
export application sample_logic

profile
  name "sample_logic_v1"
  max_loop_steps 128
  max_alloc_bytes 4096
  max_call_depth 8
  allow_float64 false
end
```

Single-line form omits `end`: `profile name "sample_logic_v1" max_loop_steps 16 max_alloc_bytes 1024 max_call_depth 4 allow_float64 false`.

`allow_float64 false` forbids floating-point types and literals. `max_loop_steps`, `max_alloc_bytes`, and `max_call_depth` bound execution.

## Types and Literals

- **Scalars:** `Bool` (`true`, `false`), `Int64` (`-1i64`, `0i64`), `UInt64` (`0u64`, `100u64`), `Int32` (`i32`), `UInt32` (`u32`), `Ascii<min,max>`, `Utf8<min,max>`.
- **Sequences:** `Seq<T, min, max>` with literals `[1u64, 2u64]` or `[]`.
- **Option / Result:** `Option<T>` (`Some(v)`, `None`) and `Result<T, E>` (`Ok(v)`, `Err(e)`). `Some(0i64)` (explicit zero) is distinct from `None` (absent).
- **Choices / Records:** `choice` variants use qualified `TypeName.Variant` in expressions and `match` patterns. `record` values use `TypeName { field: expr, ... }` and `val.field`.

Match signedness explicitly (`i64` vs `u64`); there are no implicit casts. Integer arithmetic is checked: guard zero divisors, verify `a >= b` before unsigned `a - b`, and keep intermediate results within type bounds.

## Functions, Operators, and Match

Prefix public declarations with `export`. `let name: Type = expr` binds an immutable local; the final block expression is its value.

```fari
export choice GateState
  Open
  Closed
end

export record Reading
  gate: GateState
  level: UInt64
end

export pure fn is_ready(r: Reading, bonus: Option<UInt64>) -> Bool
  let extra: UInt64 = match bonus
    Some(n) -> n
    None -> 0u64
  end
  match r.gate
    GateState.Open -> r.level + extra > 0u64
    GateState.Closed -> false
  end
end
```

- **Operators:** `!`, `&&`, `||` (left-to-right short-circuit); `==`, `!=`, `<`, `<=`, `>`, `>=`; `+`, `-`, `*`, `/`, `%`, `<<`, `>>`.
- **Conditionals:** `if <cond> then <then_block> else <else_block> end` (nest inside `else` for multiple branches).
- **Match:** Must be **exhaustive** over all variants (or end with `_`); missing a variant is a compile-time error. Single-line `Pat -> expr` omits an inner `end`; multi-line `Pat ->` (followed by a newline) closes its body with `end`.

## Bounded Folds and Sequence Builtins

```fari
fold items init start max_steps 16 |acc, item, idx|
  if stop then fold_break(acc) else fold_continue(next) end
end
```

`idx` is the zero-based `UInt64` index. `fold_continue(v)` advances; `fold_break(v)` stops immediately and returns `v`. Builtins: `seq_len(s) -> UInt64`; `seq_get(s, i) -> Option<T>`; `seq_append(s, x)` (widens upper length bound by 1); `seq_slice(s, lo, hi) -> Result<Seq<T, ...>, Utf8<...>>` (half-open `[lo, hi)`).
