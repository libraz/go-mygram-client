# Search Expressions

The client ships a parser that turns web-style search input (the familiar
`+required -excluded "phrase" OR (grouping)` syntax) into the terms and query
strings MygramDB understands. It is pure Go and has no server dependency, so you
can parse untrusted user input before deciding how to query.

## Syntax

| Syntax | Meaning | Example |
|--------|---------|---------|
| `+term` | Required term (must appear) | `+golang` |
| `-term` | Excluded term (must not appear) | `-deprecated` |
| `term1 term2` | Multiple terms (implicit AND) | `golang tutorial` |
| `"phrase"` | Quoted phrase (exact match) | `"hello world"` |
| `(expr)` | Grouping | `(python OR ruby)` |
| `term1 OR term2` | Logical OR | `golang OR rust` |

Implicit AND binds tighter than `OR`, so an expression with an `OR` outside any
parentheses is one group: `a OR b c` means `a OR (b c)` and converts to
`(a OR b c)`, exactly like its parenthesized form. A `-` before a group excludes
the whole group: `foo -(a b)` converts to `foo AND NOT (a b)`. A `+` or `-` may
open an expression with `OR`, so `-a OR b` converts to `(NOT a OR b)`; one that
no term follows is an error.

Expressions may combine these, for example:

```
+golang +(tutorial OR guide) -deprecated "best practices"
```

![The web-syntax input golang "machine learning" -php +(tutorial OR guide) split into four terms and joined into the server query golang AND "machine learning" AND (tutorial OR guide) AND NOT php.](../images/search-expression.svg)

```go
mygram.ConvertSearchExpression(`golang "machine learning" -php +(tutorial OR guide)`)
// `golang AND "machine learning" AND (tutorial OR guide) AND NOT php`
```

## Functions

### SimplifySearchExpression

```go
func SimplifySearchExpression(expression string) (*SimplifiedExpression, error)
```

Decomposes an expression into a main term plus AND/NOT term lists that map
directly onto `SearchOptions`. Use it for simple (non-`OR`, non-grouped) input.

```go
expr, err := mygram.SimplifySearchExpression("+golang tutorial -old -deprecated")
// expr.MainTerm == "golang"
// expr.AndTerms == []string{"tutorial"}
// expr.NotTerms == []string{"old", "deprecated"}

resp, err := client.Search("articles", expr.MainTerm, mygram.SearchOptions{
    AndTerms: expr.AndTerms,
    NotTerms: expr.NotTerms,
})
```

`SimplifiedExpression` has three fields:

```go
type SimplifiedExpression struct {
    MainTerm string   // primary keyword
    AndTerms []string // additional required keywords
    NotTerms []string // excluded keywords
}
```

An expression containing `OR` or grouping is rejected with a
`*ValidationError`: `MainTerm`/`AndTerms`/`NotTerms` has no way to represent
boolean `OR`, and every consumer of `MainTerm` re-quotes it for the wire,
which would turn an already-formatted `"(a OR b)"` into one opaque literal
phrase instead of parsing as `OR`. Use
[`ConvertSearchExpression`](#convertsearchexpression) with
[`SearchRaw`](api-reference.md#searchraw) for that case instead.

### ConvertSearchExpression

```go
func ConvertSearchExpression(expression string) (string, error)
```

Converts an expression into a MygramDB query string. Every term is quoted for
the wire as needed — empty, equal to a clause keyword, or containing
whitespace, a quote, a backslash or a parenthesis (see [Notes](#notes)).
Simple expressions flatten into `AND`/`NOT` form; an expression containing
`OR` or grouping renders that part as boolean-syntax text wrapped in
parentheses, so the server's boolean parser can interpret it.

```go
mygram.ConvertSearchExpression("+golang +tutorial") // "golang AND tutorial"
mygram.ConvertSearchExpression("+golang -old")      // "golang AND NOT old"
mygram.ConvertSearchExpression("python OR ruby")    // "(python OR ruby)"
mygram.ConvertSearchExpression("a OR b c")          // "(a OR b c)"
mygram.ConvertSearchExpression("foo -(a b)")        // "foo AND NOT (a b)"
mygram.ConvertSearchExpression("golang not")        // `golang AND "not"` — "not" alone collides with the NOT keyword
```

Pass the result to [`SearchRaw`](api-reference.md#searchraw) to run a boolean
query that `Search`'s AND/NOT decomposition cannot express:

```go
raw, _ := mygram.ConvertSearchExpression("python OR (ruby rails)")
resp, _ := client.SearchRaw("articles", raw, mygram.SearchRawOptions{Limit: 50})
```

### ParseSearchExpression

```go
func ParseSearchExpression(expression string) (*SearchExpression, error)
```

Returns the fully structured parse tree. Use it when you need to inspect the
classified terms directly.

```go
type SearchExpression struct {
    RequiredTerms   []string // every term that must match: '+'-prefixed and unprefixed (implicit AND), in original order
    ExcludedTerms   []string // terms marked with -
    RawExpression   string   // reconstructed boolean-syntax text for an expression with a top-level OR or a bare group, already wire-quoted
    RequiredIsGroup []bool   // parallel to RequiredTerms: the entry is a formatted (...) group
    ExcludedIsGroup []bool   // parallel to ExcludedTerms: the entry is a formatted (...) group
}
```

The `...IsGroup` flags are how a formatted `+(...)` or `-(...)` group is told
apart from plain term text: a quoted phrase that merely looks like a group, such
as `"(a OR b)"`, stays a phrase and is quoted on the wire.

### HasComplexExpression

```go
func HasComplexExpression(expr *SearchExpression) bool
```

Reports whether a parsed expression contains `OR` or grouping (i.e. cannot be
simplified into plain AND/NOT terms). A quoted phrase shaped like a group does
not count.

### ToQueryString

```go
func ToQueryString(expr *SearchExpression) string
```

Renders a parsed `SearchExpression` back into a MygramDB query string,
applying the same per-term wire-quoting decision as `ConvertSearchExpression`.
A non-empty `RawExpression` is wrapped in parentheses and AND-combined with
any required/excluded terms.

## Choosing the Right Path

A small helper decides between the simple and boolean paths automatically:

```go
func smartSearch(client *mygram.Client, table, input string, opts mygram.SearchOptions) (*mygram.SearchResponse, error) {
    parsed, err := mygram.ParseSearchExpression(input)
    if err != nil {
        return nil, err
    }

    if mygram.HasComplexExpression(parsed) {
        raw, err := mygram.ConvertSearchExpression(input)
        if err != nil {
            return nil, err
        }
        return client.SearchRaw(table, raw, mygram.SearchRawOptions{
            Limit:  opts.Limit,
            Offset: opts.Offset,
        })
    }

    simple, err := mygram.SimplifySearchExpression(input)
    if err != nil {
        return nil, err
    }
    opts.AndTerms = append(opts.AndTerms, simple.AndTerms...)
    opts.NotTerms = append(opts.NotTerms, simple.NotTerms...)
    return client.Search(table, simple.MainTerm, opts)
}
```

## How the SEARCH Command Is Built

The options on `SearchOptions` map onto MygramDB clauses as follows.

### Filters

Each entry in `Filters` becomes an independent `FILTER key = value` clause — the
filters are combined by the server, not joined with `AND`:

```go
client.Search("articles", "golang", mygram.SearchOptions{
    Filters: map[string]string{"status": "published", "lang": "en"},
})
// SEARCH articles golang FILTER lang = en FILTER status = published LIMIT 1000
```

`Filters` entries are sent in sorted key order, followed by `FilterConditions`
in slice order, so one set of options always produces the same command.

### Without Search Text

`QueryMode: mygram.QueryMatchAll` leaves the search text out of the command,
which MygramDB 1.14 or later reads as every indexed row, narrowed by the
filters. `AndTerms` given in this mode are sent as `AND` clauses and the server
uses them as the search terms, so the request is a search for them rather than
every row. The presence operators put no value on the wire:

```go
client.Search("articles", "", mygram.SearchOptions{
    QueryMode:        mygram.QueryMatchAll,
    FilterConditions: []mygram.FilterCondition{{Key: "deleted_at", Op: mygram.FilterIsNull}},
    Limit:            20,
})
// SEARCH articles FILTER deleted_at IS NULL LIMIT 20
```

### Pagination

`Limit` and `Offset` compile to MySQL-style `LIMIT`:

- `LIMIT count` when `Limit` > 0 and `Offset` is 0
- `LIMIT offset,count` when both `Limit` and `Offset` are set
- `OFFSET offset` (no `LIMIT`) when only `Offset` is set
- `LIMIT 1000` (the historical default) when both `Limit` and `Offset` are 0

### Sorting

`SortColumn` and `SortDesc` compile to a `SORT` clause (`SORT column ASC|DESC`).
`SortDesc` defaults to ascending order for a zero value; set it to `true` for
descending. Leave `SortColumn` empty to sort by primary key, or set it to
`"_score"` to sort by BM25 relevance (see
[Advanced Usage](advanced-usage.md#bm25-relevance-scoring)).

### Combined Example

```go
resp, _ := client.Search("articles", "hello world", mygram.SearchOptions{
    AndTerms:   []string{"programming"},
    NotTerms:   []string{"deprecated"},
    Filters:    map[string]string{"status": "published", "lang": "en"},
    SortColumn: "created_at",
    SortDesc:   true,
    Limit:      20,
    Offset:     40,
})
// SEARCH articles "hello world" AND programming NOT deprecated
// FILTER lang = en FILTER status = published SORT created_at DESC LIMIT 40,20
```

## Notes

- A quoted phrase such as `"hello world"` is parsed into a single term (the
  surrounding quotes are stripped). Only `"` opens a phrase — an apostrophe
  (`don't`) stays literal text within a term rather than starting a quote.
  `OR` is recognized as a whole word case-insensitively (`or`, `Or`, `OR`); a
  word that only begins with it (`OR-tools`, `OR回路`) is an ordinary term.
  The operator must be delimited by whitespace (ASCII or U+3000), a
  parenthesis or a double quote.
- A term is quoted on the wire when it is empty, equal to a clause keyword
  (`AND`, `OR`, `NOT`, `FILTER`, `SORT`, `LIMIT`, `OFFSET`, `HIGHLIGHT`,
  `FUZZY`, `FACET`, `ORDER`, matched case-insensitively by ASCII letters
  only), or contains ASCII whitespace, a Unicode `White_Space` code point
  (U+0085, U+00A0, U+1680, U+2000-U+200A, U+2028, U+2029, U+202F, U+205F,
  U+3000), a control character, `"`, `'`, `\`, `(` or `)`. U+200B (zero width
  space) is not whitespace and is sent bare. Callers always pass raw,
  unquoted text — quoting is automatic and reversible on the way back out of
  a response.
- A `-` inside a parenthesized group renders as the literal word `NOT`,
  since the server's boolean parser has no operator meaning for a bare `-`.
  It negates only the term or nested group that follows it.
- The parser rejects unbalanced parentheses and unclosed quotes with an error;
  wrap parsing of untrusted input accordingly.
- Input sent through the client is validated for control characters and length
  before it reaches the server (see the `MaxQueryLength` config option).
