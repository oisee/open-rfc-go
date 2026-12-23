// SPDX-License-Identifier: Apache-2.0
//
// Original work: Client.Call decodes an exported table type whose line is a
// data element from RFC_GET_STRUCTURE_DEFINITION alone, without
// RFC_METADATA_GET (which short-dumps for SIW_RFC_READ_REPORT on SAP_BASIS
// 700). Not ported from open-rfc.

package rfc

import (
	"context"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"

	"github.com/oisee/open-rfc-go/internal/classicrfc"
	"github.com/oisee/open-rfc-go/internal/client"
	"github.com/oisee/open-rfc-go/internal/cpic"
	"github.com/oisee/open-rfc-go/internal/lifecycle"
	"github.com/oisee/open-rfc-go/internal/metadata"
	"github.com/oisee/open-rfc-go/internal/pool"
	"github.com/oisee/open-rfc-go/internal/rfcerr"
	"github.com/oisee/open-rfc-go/internal/rfcserver"
	"github.com/oisee/open-rfc-go/internal/rfctypes"
	"github.com/oisee/open-rfc-go/internal/xrfc"
)

// lineSession answers RFC_GET_STRUCTURE_DEFINITION per TABNAME from
// structures and the function call with callReply, and records every function
// it was asked for.
type lineSession struct {
	structures map[string][]cpic.Field
	callReply  []cpic.Field
	requested  []string
}

var successEnvelope = rfcerr.Envelope{Outcome: rfcerr.OutcomeSuccess}

func (s *lineSession) Call(context.Context, string, []cpic.NamedValue, []string) (client.CallResult, error) {
	return client.CallResult{}, errors.New("unexpected Call")
}
func (s *lineSession) CallRaw(_ context.Context, req []byte) (client.CallResult, error) {
	r, err := rfcserver.DecodeCutFunctionRequest(req)
	if err != nil {
		return client.CallResult{}, err
	}
	s.requested = append(s.requested, r.FunctionName)
	if r.FunctionName == "RFC_GET_STRUCTURE_DEFINITION" {
		for _, imp := range r.Imports {
			if imp.Name != "TABNAME" {
				continue
			}
			name, err := classicrfc.DecodeAbapChar(imp.Value)
			if err != nil {
				return client.CallResult{}, err
			}
			if reply, ok := s.structures[name]; ok {
				return client.CallResult{Success: true, Envelope: successEnvelope, Fields: reply}, nil
			}
			return client.CallResult{}, errors.New("no structure " + name)
		}
	}
	return client.CallResult{}, errors.New("no reply for " + r.FunctionName)
}
func (s *lineSession) CallWithCallbacks(context.Context, []byte, client.CallbackHandler) (client.CallResult, error) {
	s.requested = append(s.requested, "call")
	return client.CallResult{Success: true, Envelope: successEnvelope, Fields: s.callReply}, nil
}
func (s *lineSession) Authenticated() bool { return true }
func (s *lineSession) Closed() bool        { return false }
func (s *lineSession) Close() error        { return nil }

var readLinesInterface = metadata.RfcFunctionInterface{
	Name: "Z_READ_LINES",
	Parameters: []classicrfc.FunintParameter{
		{ParameterClass: "E", ParameterName: "E_LINES", TableName: "Z_TAB_CODE", Exid: "h", InternalLength: 8},
		{ParameterClass: "I", ParameterName: "I_NAME", TableName: "SYST", FieldName: "REPID", Exid: "C", InternalLength: 80},
	},
}

func lineClient(t *testing.T, s *lineSession) *Client {
	t.Helper()
	p, err := lifecycle.NewPool(lifecycle.PoolOptions{
		Open:            func(context.Context) (*lifecycle.Managed, error) { return lifecycle.Wrap(s), nil },
		SkipHealthCheck: true,
		Pool:            pool.Config{MaxSize: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Client{
		pool:        p,
		fnCache:     map[string]metadata.RfcFunctionInterface{readLinesInterface.Name: readLinesInterface},
		structCache: map[string]rfctypes.RfcStructureDefinition{},
		graphCache:  map[string]metadata.Graph{},
		lineCache:   map[string]lineEntry{},
	}
}

func charField(s string) []byte {
	b, err := classicrfc.EncodeAbapChar(s, len([]rune(s)))
	if err != nil {
		panic(err)
	}
	return b
}

func fieldsRow(table, field, exid string, length int32) []byte {
	row := make([]byte, metadata.RfcFieldsUnicodeRowLength)
	off := 0
	putChar := func(s string, chars int) {
		b, err := classicrfc.EncodeAbapChar(s, chars)
		if err != nil {
			panic(err)
		}
		copy(row[off:], b)
		off += chars * 2
	}
	putInt := func(v int32) { binary.LittleEndian.PutUint32(row[off:], uint32(v)); off += 4 }
	putChar(table, 30)
	putChar(field, 30)
	putInt(1) // POSITION
	putInt(0) // OFFSET
	putInt(length)
	putInt(0) // DECIMALS
	putChar(exid, 1)
	return row
}

func structureFields(length int32, rows ...[]byte) []cpic.Field {
	tablen := make([]byte, 4)
	binary.LittleEndian.PutUint32(tablen, uint32(length))
	header := make([]byte, 8)
	binary.BigEndian.PutUint32(header[0:], metadata.RfcFieldsUnicodeRowLength)
	binary.BigEndian.PutUint32(header[4:], uint32(len(rows)))
	fields := []cpic.Field{
		{Tag: uint16(cpic.TagParameterName), Value: charField("TABLENGTH")}, {Tag: uint16(cpic.TagParameterValue), Value: tablen},
		{Tag: uint16(cpic.TagTableName), Value: charField("FIELDS")}, {Tag: uint16(cpic.TagTableHeader), Value: header},
	}
	for _, r := range rows {
		fields = append(fields, cpic.Field{Tag: uint16(cpic.TagTableContent), Value: r})
	}
	return append(fields, cpic.Field{Tag: uint16(cpic.TagEnd)})
}

// codeLinesStructures are RFC_GET_STRUCTURE_DEFINITION's answers for a table of
// CHAR 255 lines and for its line, in the shape SAP_BASIS 700 and 750 send.
func codeLinesStructures() map[string][]cpic.Field {
	return map[string][]cpic.Field{
		"Z_TAB_CODE": structureFields(510,
			fieldsRow("Z_TAB_CODE", "Z_DTE_CODE", "L", 510),
			fieldsRow("Z_DTE_CODE", "Z_DTE_CODE", "C", 510)),
		"Z_DTE_CODE": structureFields(0, fieldsRow("Z_DTE_CODE", "Z_DTE_CODE", "C", 510)),
	}
}

// linesCallReply is the function's reply with E_LINES as xRFC XML.
func linesCallReply(t *testing.T, lines []any) []cpic.Field {
	t.Helper()
	line := metadata.ElementaryLine{TableType: "Z_TAB_CODE", LineType: "Z_DTE_CODE", InternalType: "C", UcLength: 510}
	graph := metadata.ElementaryLineGraph(readLinesInterface.Name, []metadata.ElementaryLineParameter{{Name: "E_LINES", Class: "E", Line: line}})
	xml, err := xrfc.EncodeRecursiveParameter(readLinesInterface.Parameters[0], graph, lines, xrfc.RecursiveLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return []cpic.Field{
		{Tag: uint16(cpic.TagXRfcParameter)}, {Tag: uint16(cpic.TagXRfcData), Value: xml}, {Tag: uint16(cpic.TagXRfcParameter)},
		{Tag: uint16(cpic.TagEnd)},
	}
}

func TestCallDecodesElementaryLineTableWithoutMetadataGet(t *testing.T) {
	want := []any{"REPORT ZDEMO.", "WRITE 'X'."}
	s := &lineSession{structures: codeLinesStructures(), callReply: linesCallReply(t, want)}
	c := lineClient(t, s)
	res, err := c.Call(context.Background(), "Z_READ_LINES", Params{"I_NAME": "ZDEMO"})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Get("E_LINES"); !reflect.DeepEqual(got, want) {
		t.Fatalf("E_LINES = %#v", got)
	}
	if !reflect.DeepEqual(s.requested, []string{"RFC_GET_STRUCTURE_DEFINITION", "call"}) {
		t.Fatalf("requests = %v; RFC_METADATA_GET must not be sent", s.requested)
	}
	// The answer is cached: a second call asks for nothing but the call.
	s.requested = nil
	if _, err := c.Call(context.Background(), "Z_READ_LINES", Params{"I_NAME": "ZDEMO"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.requested, []string{"call"}) {
		t.Fatalf("second call requests = %v", s.requested)
	}
}

func TestElementaryLineCache(t *testing.T) {
	// A transport failure says nothing about the type: asked again next time.
	s := &lineSession{}
	c := lineClient(t, s)
	if _, ok := c.elementaryLineOn(context.Background(), lifecycle.Wrap(s), "Z_TAB_CODE"); ok {
		t.Fatal("no answer recognized as an elementary line")
	}
	if _, cached := c.lineCache["Z_TAB_CODE"]; cached {
		t.Fatal("a transport failure was cached")
	}

	// An answer that is not an elementary line is cached as such.
	s.structures = map[string][]cpic.Field{"Z_TAB_CODE": structureFields(8, fieldsRow("Z_LINE", "A", "C", 8))}
	for i := 0; i < 2; i++ {
		if _, ok := c.elementaryLineOn(context.Background(), lifecycle.Wrap(s), "Z_TAB_CODE"); ok {
			t.Fatal("a structured line recognized as elementary")
		}
	}
	if n := countOf(s.requested, "RFC_GET_STRUCTURE_DEFINITION"); n != 2 {
		t.Fatalf("RFC_GET_STRUCTURE_DEFINITION sent %d times; want 2 (one failed, one cached)", n)
	}
}

func TestElementaryLinePlanNeedsEveryParameter(t *testing.T) {
	// An importing table type next to the exported one: the graph decides.
	iface := readLinesInterface
	iface.Parameters = append(append([]classicrfc.FunintParameter{}, iface.Parameters...),
		classicrfc.FunintParameter{ParameterClass: "I", ParameterName: "I_LINES", TableName: "Z_TAB_CODE", Exid: "h", InternalLength: 8})
	s := &lineSession{structures: codeLinesStructures()}
	c := lineClient(t, s)
	var unresolved []classicrfc.FunintParameter
	for _, p := range iface.Parameters {
		if p.Exid == "h" {
			unresolved = append(unresolved, p)
		}
	}
	if plan := c.elementaryLinePlanOn(context.Background(), lifecycle.Wrap(s), iface, unresolved); plan != nil {
		t.Fatal("an importing table type was planned without RFC_METADATA_GET")
	}

	// Two exported parameters sharing one table type: one node, one probe.
	iface.Parameters[2] = classicrfc.FunintParameter{ParameterClass: "E", ParameterName: "E_MORE", TableName: "Z_TAB_CODE", Exid: "h", InternalLength: 8}
	unresolved = []classicrfc.FunintParameter{iface.Parameters[0], iface.Parameters[2]}
	s.requested = nil
	c = lineClient(t, s)
	plan := c.elementaryLinePlanOn(context.Background(), lifecycle.Wrap(s), iface, unresolved)
	if plan == nil || len(plan.recursive) != 2 || len(plan.graph.Nodes) != 1 {
		t.Fatalf("plan = %+v", plan)
	}
	if n := countOf(s.requested, "RFC_GET_STRUCTURE_DEFINITION"); n != 1 {
		t.Fatalf("RFC_GET_STRUCTURE_DEFINITION sent %d times; want 1", n)
	}
}

func countOf(list []string, v string) int {
	n := 0
	for _, s := range list {
		if s == v {
			n++
		}
	}
	return n
}

func TestCallFallsBackToMetadataGetForOtherLines(t *testing.T) {
	// A structured line: the flat answer is not an elementary line, so the
	// recursive graph is asked for, as before.
	s := &lineSession{structures: map[string][]cpic.Field{
		"Z_TAB_CODE": structureFields(8, fieldsRow("Z_LINE", "A", "C", 8)),
	}}
	c := lineClient(t, s)
	_, _ = c.Call(context.Background(), "Z_READ_LINES", Params{"I_NAME": "ZDEMO"})
	if len(s.requested) < 2 || s.requested[0] != "RFC_GET_STRUCTURE_DEFINITION" || s.requested[1] != "RFC_METADATA_GET" {
		t.Fatalf("requests = %v; want the flat probe, then RFC_METADATA_GET", s.requested)
	}
}
