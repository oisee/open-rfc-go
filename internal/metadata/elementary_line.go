// SPDX-License-Identifier: Apache-2.0
//
// Original work: a table type whose line is a data element, described from
// RFC_GET_STRUCTURE_DEFINITION alone. Observed on SAP_BASIS 700 and 750 for
// SIW_TAB_CODE (line SIW_DTE_CODE, CHAR 255). Not ported from open-rfc.

package metadata

import (
	"encoding/binary"
	"fmt"

	"github.com/oisee/open-rfc-go/internal/classicrfc"
	"github.com/oisee/open-rfc-go/internal/cpic"
)

// ElementaryLine is a table type whose line is a data element.
type ElementaryLine struct {
	TableType    string
	LineType     string
	InternalType string
	UcLength     int // bytes per line on a Unicode system
}

// elementaryLineTypes lists the line types accepted. CHAR is the only one
// observed; widen this with evidence.
var elementaryLineTypes = map[string]bool{"C": true}

// ElementaryLineOf recognizes RFC_GET_STRUCTURE_DEFINITION's answer for a
// table type whose line is a data element. The answer has exactly two
// RFC_FIELDS rows: the table type with EXID 'L' naming its line, then the line
// itself (TABNAME = FIELDNAME = the data element) at offset 0, both as long as
// TABLENGTH. ok is false, with a nil error, for any other answer.
//
// Lengths are Unicode widths: DecodeRfcFieldsRow accepts only the Unicode
// RFC_FIELDS row, and NucLength is derived as half of it. The flat answer
// cannot tell a data element from a one-component structure whose single
// component carries the structure's own name; such a table would decode to
// strings instead of rows. No such type has been observed.
func ElementaryLineOf(queried string, fields []cpic.Field) (line ElementaryLine, ok bool, err error) {
	result, err := classicrfc.DecodeResult(fields)
	if err != nil {
		return line, false, err
	}
	raw, err := requiredStructScalar(result.Scalars, "TABLENGTH")
	if err != nil {
		return line, false, err
	}
	if len(raw) != 4 {
		return line, false, fmt.Errorf("%w: TABLENGTH must be INT4", ErrStructureDefinition)
	}
	length := int32(binary.LittleEndian.Uint32(raw))
	var rows [][]byte
	for _, t := range result.Tables {
		if t.Name == "FIELDS" {
			if t.RowByteLength < RfcFieldsUnicodeRowLength {
				return line, false, fmt.Errorf("%w: FIELDS row width is %d; expected at least %d", ErrStructureDefinition, t.RowByteLength, RfcFieldsUnicodeRowLength)
			}
			rows = t.Rows
		}
	}
	if len(rows) != 2 || length <= 0 || length%2 != 0 {
		return line, false, nil
	}
	table, err := DecodeRfcFieldsRow(rows[0])
	if err != nil {
		return line, false, err
	}
	elem, err := DecodeRfcFieldsRow(rows[1])
	if err != nil {
		return line, false, err
	}
	if table.TableName != queried || table.Exid != "L" || table.FieldName == "" ||
		table.Offset != 0 || table.InternalLength != length {
		return line, false, nil
	}
	if elem.TableName != table.FieldName || elem.FieldName != table.FieldName ||
		elem.Offset != 0 || elem.InternalLength != length || !elementaryLineTypes[elem.Exid] {
		return line, false, nil
	}
	return ElementaryLine{TableType: queried, LineType: elem.TableName, InternalType: elem.Exid, UcLength: int(length)}, true, nil
}

// ElementaryLineParameter is a table-type parameter with an elementary line.
type ElementaryLineParameter struct {
	Name, Class string
	Line        ElementaryLine
}

// ElementaryLineGraph builds the type graph for a function's table-type
// parameters whose lines are data elements, in the shape Normalize produces
// for them from RFC_METADATA_GET: a table node with one anonymous scalar
// field. It lets those parameters travel on the xRFC codec without
// RFC_METADATA_GET.
func ElementaryLineGraph(functionName string, params []ElementaryLineParameter) Graph {
	g := Graph{
		Version:          1,
		FunctionIdentity: &FunctionIdentity{Name: functionName},
		Nodes:            map[string]TypeNode{},
		Limits:           defaultLimits,
	}
	for _, p := range params {
		l := p.Line
		if _, seen := g.Nodes[l.TableType]; !seen {
			g.Nodes[l.TableType] = TypeNode{
				Name: l.TableType, Kind: "table", NucLength: l.UcLength / 2, UcLength: l.UcLength,
				Fields: []MetadataField{{
					Position: 1, AssociatedType: l.LineType, InternalType: l.InternalType,
					NucLength: l.UcLength / 2, UcLength: l.UcLength,
					Reference: Reference{Kind: "scalar", InternalType: l.InternalType},
				}},
			}
			g.RootTypeNames = append(g.RootTypeNames, l.TableType)
		}
		g.Parameters = append(g.Parameters, Parameter{
			FunctionName: functionName, Name: p.Name, ParameterClass: p.Class,
			AssociatedType: l.TableType, InternalType: "h",
			Reference: ParameterReference{Kind: "table", TargetType: l.TableType},
		})
	}
	return g
}
