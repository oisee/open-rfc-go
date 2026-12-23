# A table of data elements: LIKE rows and RFC_METADATA_GET on SAP_BASIS 700

Live, 2026-12-12, SAP_BASIS 750 (kernel 753) and SAP_BASIS 700 (kernel 722),
Unicode. Every run went through `cmd/orfc-sniff`; the rows below are from the
decoded captures.

## What failed

`SIW_RFC_READ_REPORT` returns a report's source in `E_TAB_CODE`, an exporting
table type (`SIW_TAB_CODE`, EXID `h`) whose line is the data element
`SIW_DTE_CODE` (CHAR 255). A table type has no fixed-width form, so the client
needs a type graph for it; before the change in the last section it could take
that graph only from `RFC_METADATA_GET` (DEEP).

The call itself succeeded on the wire. Decoding its result failed with:

```
metadata: invalid structure definition: RFC_FIELDS SIW_DTE_CODE belongs to SIW_DTE_CODE; expected SIW_TAB_CODE
```

That error comes from the flat path, which was only reached because the graph
had been rejected and the rejection swallowed:

```
recursive metadata rejected: INVALID_TEXT at DATATYPESCONT[11].TIMESTAMP
```

## The row

The function's other import is `I_NAME LIKE SY-REPID`. `PARAMETERS` reports it
as EXID `C`, `TABNAME` `SYST`, `FIELDNAME` `REPID`. For that reference SAP adds
one `DATATYPESCONT` row:

| TYPENAME | FIELDNAME | INTTYPE | INTLEN / INTLEN_UC | TABLENGTH / TABLENGTH_UC | OFFSET | TIMESTAMP | DESCRIPTION |
|---|---|---|---|---|---|---|---|
| `SYST` | `REPID` | `C` | 40 / 80 | 0 / 0 | 0 | empty | empty |

Every complete row in the same reply carries a 14-digit timestamp and the
structure's real length. This one describes a single field, not `SYST`.

## The change

`Normalize` drops a group of rows when every row in it has an empty
`TIMESTAMP`, a zero `TABLENGTH` and `TABLENGTH_UC`, and names a field that a
scalar parameter (EXID other than `u`, `v`, `h`) references through `TABNAME`
and `FIELDNAME`. The parameter then keeps its scalar reference without an
owner node, which is all a scalar needs: it travels by its own internal type.

Anything else stays as strict as before: a timestamp-free row that no scalar
parameter names, a group that mixes such rows with complete ones, and a
structure field that needs the dropped type are all still rejected.

## Result

The same call on the same system: `E_TAB_CODE` decodes to 74 source lines and
the other exports decode as before. The library suite passes with the change;
`TestNormalizeSkipsLikeFieldReferenceRows` fails without it, with the error
seen live.

## Scope

Any function with a scalar `LIKE structure-field` parameter lost its whole
type graph, so all of its deep and table-type parameters failed, not only
`SIW_RFC_READ_REPORT`'s. `internal/metadata/recursive.go` is ported from
open-rfc's `src/metadata/recursive-metadata.ts`, so open-rfc probably shares
the behaviour.

## SAP_BASIS 700: no RFC_METADATA_GET for a table of data elements

On SAP_BASIS 700 (kernel 722) the same function never gets this far:
`RFC_METADATA_GET` short-dumps (`MESSAGE_TYPE_UNKNOWN` in `SAPLRFC_METADATA`)
and the server ends the conversation before the call is sent.

`RFC_GET_STRUCTURE_DEFINITION` works there, and for `SIW_TAB_CODE` both
releases answer identically:

| TABLENGTH | TABNAME | FIELDNAME | EXID | OFFSET | INTLENGTH |
|---|---|---|---|---|---|
| 510 | `SIW_TAB_CODE` | `SIW_DTE_CODE` | `L` | 0 | 510 |
| | `SIW_DTE_CODE` | `SIW_DTE_CODE` | `C` | 0 | 510 |

The first row marks a table type and names its line; the second is the line,
a data element of CHAR 255. That answer already says everything the xRFC codec
needs, so the client now asks it first: when every parameter that needs a
type graph is an exported table type of that shape, it builds the graph from
it (`metadata.ElementaryLineGraph`: a table node with one anonymous CHAR field)
and does not send `RFC_METADATA_GET`. Any other shape, or an import or
changing parameter, goes to `RFC_METADATA_GET` as before.

On SAP_BASIS 750, where both sources answer, the captured reply decodes to
the same result with either graph. On SAP_BASIS 700 `SIW_RFC_READ_REPORT` now
returns its source. The cost is one `RFC_GET_STRUCTURE_DEFINITION` per table
type and client, cached.
