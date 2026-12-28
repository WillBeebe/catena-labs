# Fari 2 Language Reference

Fari 2 is a declarative, single-pass decision-table language for routing and classification. Programs are pure and deterministic: there are no loops, recursion, mutable globals, or side effects.

## File Structure and Comments

Begin every file with the edition header:

```fari
fari 2
# Single-line comments start with '#'.
```

## Inputs

Declare each input with a default literal value using `input <name> <default>`:

```fari
input channel "unknown"
input mode "pull"
input priority 0
input ceiling 3
input active false
```

Supported default literals include double-quoted strings (`"..."`), booleans (`true`, `false`), and integers (`0`, `3`).

## Multi-Column Match Tables

Bind a result by matching one or more inputs separated by `|`:

```fari
chosen = match channel | mode | active | priority
    "web"  | "pull" | true | 0         -> "route_web_pull"
    "web"  | "push" | true | _         -> "route_web_push"
    "mail" | _      | true | > ceiling -> "route_mail_high"
    _      | _      | _    | _         -> "route_fallback"
end
```

### Matching Semantics

- **Column alignment:** Every arm must list the same number of patterns as scrutinee expressions, separated by `|`, followed by `->` and the result expression.
- **Top-to-bottom evaluation:** Arms are tested in source order. The **first** matching arm wins; subsequent arms are ignored.
- **Shadowing:** Placing a broader wildcard row above a more specific row prevents the specific row from ever matching.
- **Wildcards:** `_` matches any value in that column. (When a table is written in compact tabular notation outside `.fari` source, `*` may represent a wildcard; in Fari 2 source, always write `_`.)
- **Literals and relational tests:** Exact string, boolean, and integer literals require equality. Relational guards such as `> name` compare a numeric scrutinee against a bound input or literal threshold.
- **Default catch-all:** Always place a final `_ | ... | _` arm to define a deterministic default-deny or fallback outcome.
- **Block termination:** Close every `match` block with `end`.

## Formatting and Serving a Route

Bind a response with `a <say>` and expose it on a path with `serve`. Prefix bound variable names with `$` to interpolate their values:

```fari
msg = a <say> $chosen
serve /dispatch $msg
```

## Complete Example

```fari
fari 2
# Route an incoming request to a named queue.
input zone "none"
input tier "basic"
input verified false
queue = match zone | tier | verified
    "north" | "plus"  | true -> "q_north_plus"
    "north" | "basic" | true -> "q_north_basic"
    "south" | "plus"  | true -> "q_south_plus"
    _       | _       | _    -> "q_reject"
end
msg = a <say> $queue
serve /queue $msg
```
