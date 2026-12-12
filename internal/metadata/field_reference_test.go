// SPDX-License-Identifier: Apache-2.0
//
// Original work: RFC_METADATA_GET (DEEP) rows for a scalar parameter typed with
// LIKE structure-field, observed on SAP_BASIS 750 for SIW_RFC_READ_REPORT
// (I_NAME LIKE SY-REPID). Not ported from open-rfc.

package metadata

import "testing"

// likeFieldRow is the row SAP sends for one field a LIKE reference names: the
// structure's name, the field, no total length and no timestamp.
func likeFieldRow(structure, field string, length int) TypeRowInput {
	return TypeRowInput{
		TypeName: structure, FieldName: field, CompType: "E", DataType: "CHAR",
		TabLength: "000000", TabLengthUC: "000000", Decimals: "000000", IntType: "C",
		Offset: "000000", OffsetUC: "000000", IntLen: p6(length), IntLenUC: p6(2 * length),
	}
}

// codeLinesRow is a table type whose line is a data element (CHAR 255).
func codeLinesRow() TypeRowInput {
	return mkTypeRow(trOpts{typeName: "Z_TAB_CODE", fieldName: "", fieldType: "Z_DTE_CODE", internalType: "C", componentType: "T", nucTotal: 255, ucTotal: 510, nucLength: 255, ucLength: 510})
}

func TestNormalizeSkipsLikeFieldReferenceRows(t *testing.T) {
	g := normOK(t, meta(
		[]TypeRowInput{
			codeLinesRow(),
			likeFieldRow("SYST", "REPID", 40),
			likeFieldRow("SYST", "UNAME", 12),
		},
		[]ParameterRowInput{
			paramRow(prOpts{name: "E_TAB_CODE", parameterClass: "E", tableName: "Z_TAB_CODE", internalType: "h", position: "0"}),
			paramRow(prOpts{name: "I_NAME", tableName: "SYST", fieldPath: "REPID", internalType: "C", position: "1"}),
			paramRow(prOpts{name: "I_USER", tableName: "SYST", fieldPath: "UNAME", internalType: "C", position: "2"}),
		},
		nil,
	), nil)

	if _, ok := g.Nodes["SYST"]; ok {
		t.Fatal("a LIKE reference produced a SYST node")
	}
	if n := g.Nodes["Z_TAB_CODE"]; n.Kind != "table" {
		t.Fatalf("Z_TAB_CODE = %+v", n)
	}
	for _, p := range g.Parameters {
		switch p.Name {
		case "I_NAME", "I_USER":
			if p.Reference != (ParameterReference{Kind: "scalar", InternalType: "C"}) || p.AssociatedType != "SYST" {
				t.Fatalf("%s = %+v", p.Name, p)
			}
		case "E_TAB_CODE":
			if p.Reference.Kind != "table" || p.Reference.TargetType != "Z_TAB_CODE" {
				t.Fatalf("E_TAB_CODE = %+v", p)
			}
		}
	}
}

func TestNormalizeStillRejectsUnreferencedTimestampFreeRows(t *testing.T) {
	// The same row shape with no scalar parameter naming the field.
	errCode(t, meta(
		[]TypeRowInput{codeLinesRow(), likeFieldRow("SYST", "REPID", 40)},
		[]ParameterRowInput{paramRow(prOpts{name: "E_TAB_CODE", parameterClass: "E", tableName: "Z_TAB_CODE", internalType: "h"})},
		nil,
	), nil, "INVALID_TEXT")

	// A structure parameter does not make the row a LIKE reference.
	errCode(t, meta(
		[]TypeRowInput{likeFieldRow("SYST", "REPID", 40)},
		[]ParameterRowInput{paramRow(prOpts{name: "S", tableName: "SYST", fieldPath: "REPID", internalType: "u"})},
		nil,
	), nil, "INVALID_TEXT")
}

func TestNormalizeKeepsGroupsThatAreNotPurelyLikeReferences(t *testing.T) {
	// One complete row in the group: the group is validated as a whole, and
	// the timestamp-free row still fails.
	full := mkTypeRow(trOpts{typeName: "SYST", fieldName: "SUBRC", fieldType: "SYSUBRC", internalType: "X", nucTotal: 8, ucTotal: 8, nucLength: 4, ucLength: 4})
	errCode(t, meta(
		[]TypeRowInput{full, likeFieldRow("SYST", "REPID", 40)},
		[]ParameterRowInput{paramRow(prOpts{name: "I_NAME", tableName: "SYST", fieldPath: "REPID", internalType: "C"})},
		nil,
	), nil, "INVALID_TEXT")

	// A second LIKE parameter on the same structure whose field has no row of
	// its own is a dangling reference, still rejected.
	errCode(t, meta(
		[]TypeRowInput{likeFieldRow("SYST", "REPID", 40)},
		[]ParameterRowInput{
			paramRow(prOpts{name: "I_NAME", tableName: "SYST", fieldPath: "REPID", internalType: "C", position: "1"}),
			paramRow(prOpts{name: "I_USER", tableName: "SYST", fieldPath: "UNAME", internalType: "C", position: "2"}),
		},
		nil,
	), nil, "FOREIGN_TYPE_REFERENCE")

	// A structure field that needs the dropped type still fails closed.
	errCode(t, meta(
		[]TypeRowInput{
			mkTypeRow(trOpts{typeName: "Z_ROOT", fieldName: "SY", fieldType: "SYST", internalType: "u", componentType: "S", dataType: "STRU"}),
			likeFieldRow("SYST", "REPID", 40),
		},
		[]ParameterRowInput{
			paramRow(prOpts{name: "ROOT", tableName: "Z_ROOT", internalType: "u", position: "0"}),
			paramRow(prOpts{name: "I_NAME", tableName: "SYST", fieldPath: "REPID", internalType: "C", position: "1"}),
		},
		nil,
	), nil, "FOREIGN_TYPE_REFERENCE")
}
