# Fari 4 Language Reference

Fari 4 is a typed, declarative language for bounded UI surfaces, pure state transitions, and stylesheets. Blocks close with `end`; `#` starts a line comment.

## Header, Types, Choices, and Records

Start each file with `fari 4`. Declare bounded text aliases with `Ascii<min,max>` and `Utf8<min,max>` (inclusive lengths); `Bool` holds `true` or `false`.

```fari
fari 4
type Token = Ascii<1,32>
type Caption = Utf8<1,64>

choice PanelState
    Cleared
    Active(id: Token)
end

choice Event
    Choose(id: Token)
    Reset
end

record ToolbarProps
    first_id : Token
    first_caption : Caption
    first_active : Bool
end
```

`choice` defines unit or payload-bearing variants; `record` defines named `field : Type` pairs.

## Pure Decisions

`decision` declares a transition with typed parameters, return type, and effect set (`! {}` for pure):

```fari
decision step(st: PanelState, ev: Event) -> PanelState ! {}
    return match st | ev
        _ | Reset -> Cleared
        Cleared | Choose(id) -> Active(id)
        Active(prev) | Choose(id) -> if prev == id then Cleared else Active(id)
    end
end
```

- `match a | b ... end` checks arms top-to-bottom; the first match wins.
- `_` matches any value; variant patterns bind payload fields.
- Inline conditionals use `if <cond> then <expr> else <expr>`.

## Exported Surfaces

An `export surface` specifies props, emitted intent type, transition decision, and initial state:

```fari
export surface toolbar(p: ToolbarProps) emits Event using step from Cleared
    group(class="bar", label="Mode controls")
        button(class=classes("bar-btn", flag(p.first_active, "active")), label=p.first_caption, text=p.first_caption, pressed=p.first_active, activate=Choose(p.first_id))
    end
end
```

- `group(...) ... end` nests child controls such as `button(...)`.
- `classes(...)` joins class names; `flag(cond, "name")` emits `"name"` only when `cond` is `true`.
- Common attributes: `class`, `label` (accessible name), `text` (visible text), `pressed` (boolean), and `activate` (intent constructor).
- Changing displayed text leaves intent mapping unchanged unless the emitted constructor changes. Disabled controls suppress pressed state and intent emission when required by a contract.

## Stylesheets

```fari
fari 4
export stylesheet toolbar
rule ":root"
    token ink = "#eef3f8"
end
rule ".bar"
    display = "flex"
    flex_wrap = "wrap"
    gap = "8px"
    color = "var(--ink)"
end
rule ".bar-btn:focus-visible"
    outline = "2px solid currentColor"
    outline_offset = "2px"
end
media "(max-width: 480px)"
    rule ".bar"
        flex_direction = "column"
    end
end
end
```

Property names use `snake_case` (mapping to hyphenated CSS) with quoted string values. `token name = "value"` in `rule ":root"` defines `var(--name)`. `media "<query>" ... end` wraps responsive rules; pseudo-classes sit inside quoted selectors.
