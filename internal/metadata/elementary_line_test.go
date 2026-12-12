// SPDX-License-Identifier: Apache-2.0
//
// Original work: RFC_GET_STRUCTURE_DEFINITION's answer for a table type whose
// line is a data element, in the shape SAP_BASIS 700 and 750 return for
// SIW_TAB_CODE. Not ported from open-rfc.

package metadata

import (
	"encoding/binary"
	"testing"

	"github.com/oisee/open-rfc-go/internal/cpic"
)

type lineRow struct {
	table, field, exid string
	offset, length     int32
}

func fieldsRowExid(r lineRow) []byte {
	row := make([]byte, RfcFieldsUnicodeRowLength)
	off := 0
	putChar := func(s string, chars int) { copy(row[off:], classicMustChar(s, chars)); off += chars * 2 }
	putInt := func(v int32) { binary.LittleEndian.PutUint32(row[off:], uint32(v)); off += 4 }
	putChar(r.table, 30)
	putChar(r.field, 30)
	putInt(1) // POSITION
	putInt(r.offset)
	putInt(r.length)
	putInt(0) // DECIMALS
	putChar(r.exid, 1)
	return row
}

func structureReply(length int32, rows ...lineRow) []cpic.Field {
	tablen := make([]byte, 4)
	binary.LittleEndian.PutUint32(tablen, uint32(length))
	fields := []cpic.Field{
		fldm(cpic.TagParameterName, u16m("TABLENGTH")), fldm(cpic.TagParameterValue, tablen),
		fldm(cpic.TagTableName, u16m("FIELDS")), fldm(cpic.TagTableHeader, tableHeader(RfcFieldsUnicodeRowLength, uint32(len(rows)))),
	}
	for _, r := range rows {
		fields = append(fields, fldm(cpic.TagTableContent, fieldsRowExid(r)))
	}
	return append(fields, fldm(cpic.TagEnd, nil))
}

// The observed answer for SIW_TAB_CODE, renamed.
func codeLinesReply() []cpic.Field {
	return structureReply(510,
		lineRow{"Z_TAB_CODE", "Z_DTE_CODE", "L", 0, 510},
		lineRow{"Z_DTE_CODE", "Z_DTE_CODE", "C", 0, 510},
	)
}

func TestElementaryLineOfRecognizesTableOfCharLines(t *testing.T) {
	line, ok, err := ElementaryLineOf("Z_TAB_CODE", codeLinesReply())
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	want := ElementaryLine{TableType: "Z_TAB_CODE", LineType: "Z_DTE_CODE", InternalType: "C", UcLength: 510}
	if line != want {
		t.Fatalf("line = %+v", line)
	}
}

func TestElementaryLineOfRejectsOtherShapes(t *testing.T) {
	cases := map[string][]cpic.Field{
		"plain structure": structureReply(8, lineRow{"Z_TAB_CODE", "A", "C", 0, 8}),
		"structured line": structureReply(16,
			lineRow{"Z_TAB_CODE", "Z_LINE", "L", 0, 16},
			lineRow{"Z_LINE", "A", "C", 0, 8},
			lineRow{"Z_LINE", "B", "C", 8, 8},
		),
		"no table marker": structureReply(510,
			lineRow{"Z_TAB_CODE", "Z_DTE_CODE", "C", 0, 510},
			lineRow{"Z_DTE_CODE", "Z_DTE_CODE", "C", 0, 510},
		),
		"line of another name": structureReply(510,
			lineRow{"Z_TAB_CODE", "Z_DTE_CODE", "L", 0, 510},
			lineRow{"Z_OTHER", "Z_DTE_CODE", "C", 0, 510},
		),
		"length disagrees": structureReply(510,
			lineRow{"Z_TAB_CODE", "Z_DTE_CODE", "L", 0, 510},
			lineRow{"Z_DTE_CODE", "Z_DTE_CODE", "C", 0, 255},
		),
		"line not CHAR": structureReply(16,
			lineRow{"Z_TAB_CODE", "Z_DTE_RAW", "L", 0, 16},
			lineRow{"Z_DTE_RAW", "Z_DTE_RAW", "X", 0, 16},
		),
		"another table type": codeLinesReply(),
	}
	for name, fields := range cases {
		queried := "Z_TAB_CODE"
		if name == "another table type" {
			queried = "Z_TAB_OTHER"
		}
		if _, ok, err := ElementaryLineOf(queried, fields); ok || err != nil {
			t.Errorf("%s: ok=%v err=%v; want not recognized", name, ok, err)
		}
	}
}

// The graph built from the flat answer must carry what Normalize builds from
// RFC_METADATA_GET for the same table type: the row below is SIW_TAB_CODE's
// DATATYPESCONT row on SAP_BASIS 750, renamed.
func TestElementaryLineGraphMatchesNormalize(t *testing.T) {
	g := normOK(t, meta(
		[]TypeRowInput{mkTypeRow(trOpts{typeName: "Z_TAB_CODE", fieldName: "", fieldType: "Z_DTE_CODE", internalType: "C", componentType: "T", dataType: "CHAR", description: "Code line", nucTotal: 255, ucTotal: 510, nucLength: 255, ucLength: 510})},
		[]ParameterRowInput{paramRow(prOpts{name: "E_LINES", parameterClass: "E", tableName: "Z_TAB_CODE", internalType: "h", position: "0"})},
		nil,
	), nil)
	line, _, _ := ElementaryLineOf("Z_TAB_CODE", codeLinesReply())
	s := ElementaryLineGraph("Z_GRAPH_TEST", []ElementaryLineParameter{{Name: "E_LINES", Class: "E", Line: line}})

	want, got := g.Nodes["Z_TAB_CODE"], s.Nodes["Z_TAB_CODE"]
	if got.Name != want.Name || got.Kind != want.Kind || got.NucLength != want.NucLength || got.UcLength != want.UcLength || len(got.Fields) != len(want.Fields) {
		t.Fatalf("node = %+v; Normalize built %+v", got, want)
	}
	wf, gf := want.Fields[0], got.Fields[0]
	if gf.Name != wf.Name || gf.Position != wf.Position || gf.AssociatedType != wf.AssociatedType || gf.InternalType != wf.InternalType ||
		gf.NucOffset != wf.NucOffset || gf.UcOffset != wf.UcOffset || gf.NucLength != wf.NucLength || gf.UcLength != wf.UcLength ||
		gf.Reference != wf.Reference {
		t.Fatalf("field = %+v; Normalize built %+v", gf, wf)
	}
	wp, gp := g.Parameters[0], s.Parameters[0]
	if gp.FunctionName != wp.FunctionName || gp.Name != wp.Name || gp.ParameterClass != wp.ParameterClass ||
		gp.AssociatedType != wp.AssociatedType || gp.InternalType != wp.InternalType || gp.Reference != wp.Reference {
		t.Fatalf("parameter = %+v; Normalize built %+v", gp, wp)
	}
	if s.Version != g.Version || s.FunctionIdentity.Name != g.FunctionIdentity.Name || s.Limits != g.Limits {
		t.Fatalf("graph header differs: %d %s %+v vs %d %s %+v", s.Version, s.FunctionIdentity.Name, s.Limits, g.Version, g.FunctionIdentity.Name, g.Limits)
	}
}

func TestElementaryLineGraphDescribesTheTable(t *testing.T) {
	line, _, _ := ElementaryLineOf("Z_TAB_CODE", codeLinesReply())
	g := ElementaryLineGraph("Z_READ_LINES", []ElementaryLineParameter{{Name: "E_LINES", Class: "E", Line: line}})
	n := g.Nodes["Z_TAB_CODE"]
	if n.Kind != "table" || n.UcLength != 510 || n.NucLength != 255 || len(n.Fields) != 1 {
		t.Fatalf("node = %+v", n)
	}
	if f := n.Fields[0]; f.Name != "" || f.Reference != (Reference{Kind: "scalar", InternalType: "C"}) || f.UcLength != 510 {
		t.Fatalf("field = %+v", f)
	}
	p := g.Parameters[0]
	if g.FunctionIdentity.Name != "Z_READ_LINES" || p.Name != "E_LINES" || p.InternalType != "h" ||
		p.AssociatedType != "Z_TAB_CODE" || p.Reference != (ParameterReference{Kind: "table", TargetType: "Z_TAB_CODE"}) {
		t.Fatalf("graph = %+v / %+v", g.FunctionIdentity, p)
	}
}
