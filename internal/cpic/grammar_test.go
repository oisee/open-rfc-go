// SPDX-License-Identifier: Apache-2.0
//
// Ported from open-rfc test/cpic-initial-logon-grammar.test.ts at commit
// 847036d, Copyright 2026 Marian Zeis, Apache-2.0. Rewritten for the testing
// package. The rule/stage are read through StructureRuleOf; the builder's
// "number | null" options become explicit fields plus omit-flags. See
// docs/provenance.md.

package cpic

import (
	"strings"
	"testing"
)

const regularPrefixHex = "010100080101010504010003"
const errorPrefixHex = "010100080101010101010000"

func gfield(tag Tag, n int) Field { return Field{Tag: uint16(tag), Value: make([]byte, n)} }

func respG(t *testing.T, fields []Field, prefixHex string) []byte {
	t.Helper()
	return concat(hx(t, prefixHex), mustChain(t, TagStart, fields), []byte{0xff, 0xff})
}

type pOpts struct {
	logonStatus       int
	omitLogonStatus   bool
	vendorControl     int
	omitVendorControl bool
	clientAddress     int
	noExtraControls   bool
	partnerSystem     int
	partnerHost       int
	destination       int
	omitDestination   bool
	program           int
}

func defaultPOpts() pOpts {
	return pOpts{logonStatus: 0, vendorControl: 20, clientAddress: 30, partnerSystem: 20, partnerHost: 34, destination: 22, program: 16}
}

func preambleFields(t *testing.T, o pOpts) []Field {
	f := []Field{fld(TagProtocolVersion, hx(t, "00000e0b")), gfield(TagCapabilities, 11)}
	if !o.omitLogonStatus {
		f = append(f, fld(TagLogonStatus, []byte{byte(o.logonStatus)}))
	}
	f = append(f, gfield(TagSystemCodePage, 8))
	if !o.omitVendorControl {
		f = append(f, gfield(Tag(0x0450), 6), gfield(Tag(0x0451), 20), gfield(Tag(0x0452), 4), gfield(Tag(0x0453), o.vendorControl))
	}
	f = append(f, gfield(TagClientAddress, o.clientAddress))
	if !o.noExtraControls {
		f = append(f, gfield(Tag(0x0020), 92), gfield(Tag(0x0021), 20))
	}
	f = append(f, gfield(TagPartnerSystem, o.partnerSystem), gfield(TagPartnerHost, o.partnerHost),
		gfield(TagConnectionType, 2), gfield(TagKernelPatch, 8), gfield(TagKernelRelease, 8))
	if !o.omitDestination {
		f = append(f, gfield(TagDestination, o.destination))
	}
	f = append(f, gfield(TagProgram, o.program), gfield(Tag(0x0150), 24), gfield(Tag(0x0151), 6), gfield(Tag(0x0152), 2))
	return f
}

func embeddedFields(control bool, program int) []Field {
	f := []Field{gfield(TagResponseStart, 0), gfield(TagResponseContext, 0), gfield(TagSession, 16),
		gfield(TagUnresolved0420, 4), gfield(TagCallContext, 0), gfield(TagProgram, program), gfield(Tag(0x0667), 8)}
	if control {
		f = append(f, gfield(Tag(0x0126), 4))
	}
	return append(f, gfield(TagEnd, 0))
}

func compositeFields(t *testing.T, o pOpts, control bool, program int) []Field {
	return append(preambleFields(t, o), embeddedFields(control, program)...)
}

func TestGrammarAdmitsRetiredAllowlist(t *testing.T) {
	type entry struct {
		name   string
		fields []Field
	}
	rich := func(o pOpts) pOpts { return o }
	c0 := defaultPOpts()
	c0.vendorControl, c0.partnerHost, c0.omitDestination = 42, 30, true
	c3 := defaultPOpts()
	c3.destination = 20
	c4 := defaultPOpts()
	c4.omitDestination = true
	c5 := defaultPOpts()
	c5.omitLogonStatus, c5.omitVendorControl, c5.noExtraControls, c5.partnerSystem = true, true, true, 18
	c6 := c5
	c6.destination = 20
	entries := []entry{
		{"#0", compositeFields(t, rich(c0), true, 80)},
		{"#1", compositeFields(t, defaultPOpts(), false, 80)},
		{"#2", compositeFields(t, defaultPOpts(), true, 80)},
		{"#3", compositeFields(t, c3, false, 80)},
		{"#4", compositeFields(t, c4, false, 80)},
		{"#5", compositeFields(t, c5, false, 80)},
		{"#6", compositeFields(t, c6, false, 80)},
	}
	for _, e := range entries {
		decoded, err := DecodeInitialLogonResponse(respG(t, e.fields, regularPrefixHex))
		if err != nil || !decoded.Success || decoded.NegotiatedProtocolVersion != 0x0e0b || len(decoded.Fields) != len(e.fields) {
			t.Fatalf("%s: decoded=%+v err=%v", e.name, decoded, err)
		}
	}
}

func TestGrammarAdmitsRefusedReplies(t *testing.T) {
	c := defaultPOpts()
	c.vendorControl, c.destination = 20, 20
	fields := compositeFields(t, c, true, 80)
	if len(fields) != 30 {
		t.Fatalf("len = %d", len(fields))
	}
	if d, err := DecodeInitialLogonResponse(respG(t, fields, regularPrefixHex)); err != nil || !d.Success || *d.Status != 0 {
		t.Fatalf("2026-08-05 = %+v, %v", d, err)
	}

	nw := defaultPOpts()
	nw.omitLogonStatus, nw.omitVendorControl, nw.noExtraControls, nw.partnerSystem, nw.destination = true, true, true, 18, 20
	nwFields := compositeFields(t, nw, false, 80)
	if len(nwFields) != 22 {
		t.Fatalf("nw len = %d", len(nwFields))
	}
	if d, err := DecodeInitialLogonResponse(respG(t, nwFields, regularPrefixHex)); err != nil || !d.Success {
		t.Fatalf("2026-08-04 = %+v, %v", d, err)
	}
}

func TestGrammarTextCoordinateAnyLegalLength(t *testing.T) {
	ref, err := DecodeInitialLogonResponse(respG(t, compositeFields(t, defaultPOpts(), false, 80), regularPrefixHex))
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{1, 2, 7, 16, 19, 20, 21, 22, 23, 40, 64, 120, 200, 255} {
		for _, tag := range []string{"destination", "partnerHost", "partnerSystem", "program"} {
			o := defaultPOpts()
			switch tag {
			case "destination":
				o.destination = width
			case "partnerHost":
				o.partnerHost = width
			case "partnerSystem":
				o.partnerSystem = width
			case "program":
				o.program = width
			}
			d, err := DecodeInitialLogonResponse(respG(t, compositeFields(t, o, false, 80), regularPrefixHex))
			if err != nil || d.Success != ref.Success || *d.Status != *ref.Status || d.NegotiatedProtocolVersion != ref.NegotiatedProtocolVersion || len(d.Fields) != len(ref.Fields) {
				t.Fatalf("%s=%d: %+v, %v", tag, width, d, err)
			}
		}
	}
}

func TestGrammarTextOutsideBoundFailsClosed(t *testing.T) {
	for _, width := range []int{0, 256, 300} {
		o := defaultPOpts()
		o.destination = width
		_, err := DecodeInitialLogonResponse(respG(t, compositeFields(t, o, false, 80), regularPrefixHex))
		if StructureRuleOf(err) != "unsupported-field-zero-logon-status" {
			t.Fatalf("destination %d = %v (rule %q)", width, err, StructureRuleOf(err))
		}
	}
}

func TestGrammarUnknownTagFailsClosed(t *testing.T) {
	fields := compositeFields(t, defaultPOpts(), false, 80)
	withUnknown := append(append(clone(fields[:6]), gfield(Tag(0x0999), 4)), fields[6:]...)
	if _, err := DecodeInitialLogonResponse(respG(t, withUnknown, regularPrefixHex)); StructureRuleOf(err) == "" {
		t.Fatalf("unknown tag = %v", err)
	}
}

// Kernel 722 (SAP_BASIS 700) echoes the logon user (tag 0x0150) unpadded:
// 12 bytes for a six-character user, where newer kernels send all 24.
func TestGrammarAdmitsUnpaddedUserEcho(t *testing.T) {
	for _, width := range []int{2, 12, 22, 24} {
		fields := compositeFields(t, defaultPOpts(), false, 80)
		for i := range fields {
			if fields[i].Tag == 0x0150 {
				fields[i] = gfield(Tag(0x0150), width)
			}
		}
		d, err := DecodeInitialLogonResponse(respG(t, fields, regularPrefixHex))
		if err != nil || !d.Success {
			t.Fatalf("user echo of %d bytes: %+v, %v", width, d, err)
		}
	}
	for _, width := range []int{0, 26} {
		fields := compositeFields(t, defaultPOpts(), false, 80)
		for i := range fields {
			if fields[i].Tag == 0x0150 {
				fields[i] = gfield(Tag(0x0150), width)
			}
		}
		if _, err := DecodeInitialLogonResponse(respG(t, fields, regularPrefixHex)); err == nil {
			t.Fatalf("user echo of %d bytes accepted", width)
		}
	}
}

func TestGrammarControlCoordinatesExactWidths(t *testing.T) {
	cases := []struct {
		tag Tag
		n   int
	}{
		{TagCapabilities, 12}, {TagSystemCodePage, 9}, {TagConnectionType, 3},
		{TagKernelRelease, 7}, {TagSession, 15}, {Tag(0x0450), 7},
	}
	for _, c := range cases {
		fields := compositeFields(t, defaultPOpts(), false, 80)
		for i := range fields {
			if fields[i].Tag == uint16(c.tag) {
				fields[i] = gfield(c.tag, c.n)
			}
		}
		if _, err := DecodeInitialLogonResponse(respG(t, fields, regularPrefixHex)); err == nil {
			t.Fatalf("control %#x width %d accepted", uint16(c.tag), c.n)
		}
	}
}

func TestGrammarReorderDuplicationTruncation(t *testing.T) {
	fields := compositeFields(t, defaultPOpts(), false, 80)
	swapped := clone(fields)
	swapped[0], swapped[1] = swapped[1], swapped[0]
	if _, err := DecodeInitialLogonResponse(respG(t, swapped, regularPrefixHex)); err == nil {
		t.Fatal("reorder accepted")
	}
	duplicated := append(append(clone(fields[:2]), gfield(TagCapabilities, 11)), fields[2:]...)
	if _, err := DecodeInitialLogonResponse(respG(t, duplicated, regularPrefixHex)); err == nil {
		t.Fatal("duplicate accepted")
	}
	withoutCall := filterOutTag(fields, uint16(TagUnresolved0420))
	if _, err := DecodeInitialLogonResponse(respG(t, withoutCall, regularPrefixHex)); err == nil {
		t.Fatal("missing call status accepted")
	}
	trailing := append(clone(fields), gfield(Tag(0x0667), 8))
	if _, err := DecodeInitialLogonResponse(respG(t, trailing, regularPrefixHex)); err == nil {
		t.Fatal("trailing accepted")
	}
}

func TestGrammarNonzeroLogonStatusPreserved(t *testing.T) {
	o := defaultPOpts()
	o.logonStatus = 3
	d, err := DecodeInitialLogonResponse(respG(t, compositeFields(t, o, false, 80), regularPrefixHex))
	if err != nil || d.Success || *d.Status != 3 {
		t.Fatalf("decoded = %+v, %v", d, err)
	}
}

func TestGrammarNonzeroEmbeddedCallStatusFailsClosed(t *testing.T) {
	fields := compositeFields(t, defaultPOpts(), false, 80)
	for i := range fields {
		if fields[i].Tag == uint16(TagUnresolved0420) {
			fields[i] = fld(TagUnresolved0420, hx(t, "00000001"))
		}
	}
	if _, err := DecodeInitialLogonResponse(respG(t, fields, regularPrefixHex)); StructureRuleOf(err) != "nonzero-call-status" {
		t.Fatalf("nonzero embedded = %v (rule %q)", err, StructureRuleOf(err))
	}
}

func TestGrammarErrorClassRejectionReachesCaller(t *testing.T) {
	errorFields := []Field{
		fld(TagProtocolVersion, hx(t, "00000e0b")), gfield(TagCapabilities, 11), gfield(TagSystemCodePage, 8),
		gfield(TagClientAddress, 30), gfield(TagPartnerSystem, 18), gfield(TagPartnerHost, 34),
		gfield(TagConnectionType, 2), gfield(TagKernelPatch, 8), gfield(TagKernelRelease, 8),
		gfield(TagDestination, 20), gfield(TagProgram, 16), gfield(TagResponseStart, 0),
		fld(tagAbapErrorMessage, utf16leBytes("Name or password is incorrect")), gfield(TagEnd, 0),
	}
	if len(errorFields) != 14 {
		t.Fatalf("len = %d", len(errorFields))
	}
	d, err := DecodeInitialLogonResponse(respG(t, errorFields, errorPrefixHex))
	if err != nil || d.Success || d.Rejection == nil {
		t.Fatalf("decoded = %+v, %v", d, err)
	}
	if d.Rejection.Outcome != "abapMessage" || d.Rejection.Text != "Name or password is incorrect" || d.Rejection.ExceptionKey != "" || d.Rejection.RuntimeID != "" {
		t.Fatalf("rejection = %+v", d.Rejection)
	}
}

func TestGrammarErrorClassRejectionKeepsMessageIdentity(t *testing.T) {
	errorFields := []Field{
		fld(TagProtocolVersion, hx(t, "00000e0b")), gfield(TagCapabilities, 11), gfield(TagSystemCodePage, 8),
		gfield(TagClientAddress, 30), gfield(TagPartnerSystem, 18), gfield(TagPartnerHost, 34),
		gfield(TagConnectionType, 2), gfield(TagKernelPatch, 8), gfield(TagKernelRelease, 8),
		gfield(TagDestination, 20), gfield(TagProgram, 16), gfield(TagResponseStart, 0),
		fld(Tag(0x0415), utf16leBytes("00")), fld(Tag(0x0416), utf16leBytes("E")), fld(Tag(0x0417), utf16leBytes("054")),
		gfield(TagEnd, 0),
	}
	d, err := DecodeInitialLogonResponse(respG(t, errorFields, errorPrefixHex))
	if err != nil || d.Success || d.Rejection == nil {
		t.Fatalf("decoded = %+v, %v", d, err)
	}
	if d.Rejection.MessageClass != "00" || d.Rejection.MessageType != "E" || d.Rejection.MessageNumber != "054" {
		t.Fatalf("rejection = %+v", d.Rejection)
	}
}

// Kernel 753 (SAP_BASIS 750) refuses a logon with optional controls inside the
// error preamble (0x0161 after the capabilities, 0x0020/0x0021 after the client
// address) and states code page "1100" in four single-byte characters, with
// the message text single-byte as well. Field shape from a live capture of a
// wrong-password logon; values are synthetic.
func kernel753RefusalFields(t *testing.T, text []byte, codePage []byte) []Field {
	return []Field{
		fld(TagProtocolVersion, hx(t, "00000e0b")), gfield(TagCapabilities, 11), fld(TagLogonStatus, []byte{0}),
		fld(TagSystemCodePage, codePage), gfield(TagClientAddress, 15), gfield(Tag(0x0020), 46), gfield(Tag(0x0021), 10),
		gfield(TagPartnerSystem, 14), gfield(TagPartnerHost, 13), gfield(TagConnectionType, 1),
		gfield(TagKernelPatch, 4), gfield(TagKernelRelease, 4), gfield(TagDestination, 9), gfield(TagProgram, 8),
		gfield(TagResponseStart, 0), fld(tagAbapErrorMessage, text), gfield(TagEnd, 0),
	}
}

func TestGrammarErrorRejectionWithOptionalControlsSingleByte(t *testing.T) {
	const msg = "Name or password is incorrect (repeat logon)"
	d, err := DecodeInitialLogonResponse(respG(t, kernel753RefusalFields(t, []byte(msg), []byte("1100")), errorPrefixHex))
	if err != nil || d.Success || d.Rejection == nil {
		t.Fatalf("decoded = %+v, %v", d, err)
	}
	if d.Rejection.Text != msg {
		t.Fatalf("rejection text = %q, want %q", d.Rejection.Text, msg)
	}
}

// Some systems add 0x0450 after the code page. The shape is the one a live
// refusal of a user that does not exist was reported with.
func TestGrammarErrorRejectionWith0450SingleByte(t *testing.T) {
	const (
		msg   = "Name or password is incorrect (repeat logon)"
		shape = errorPrefixHex + " 0x0103/4 0x0106/11 0x0161/1 0x0016/4=1100 0x0450/3 0x0007/15 0x0020/46 0x0021/10" +
			" 0x0018/14 0x0008/13 0x0011/1 0x0013/4 0x0012/4 0x0006/19 0x0130/8 0x0500/0 0x0402/44 0xffff/0 +2"
	)
	base := kernel753RefusalFields(t, []byte(msg), []byte("1100"))
	base[12] = gfield(TagDestination, 19)
	reply := respG(t, append(append(clone(base[:4]), gfield(Tag(0x0450), 3)), base[4:]...), errorPrefixHex)
	if got := LogonResponseShape(reply); got != shape {
		t.Fatalf("shape = %q, want %q", got, shape)
	}
	d, err := DecodeInitialLogonResponse(reply)
	if err != nil || d.Success || d.Rejection == nil || d.Rejection.Text != msg {
		t.Fatalf("decoded = %+v, %v", d, err)
	}
}

// The optional controls were observed only in a code page 1100 refusal; a
// UTF-16 refusal carrying them is unobserved and keeps failing closed.
func TestGrammarErrorRejectionOptionalControlsOnlyInSingleByteReply(t *testing.T) {
	fields := kernel753RefusalFields(t, utf16leBytes("Name or password is incorrect"), utf16leBytes("4103"))
	if _, err := DecodeInitialLogonResponse(respG(t, fields, errorPrefixHex)); err == nil || !strings.Contains(err.Error(), "invalid preamble") {
		t.Fatalf("UTF-16 refusal with optional controls = %v", err)
	}
}

// A refusal stating its code page as four ASCII characters of the UTF-16
// family keeps UTF-16LE texts.
func TestGrammarErrorRejectionFourCharacterUTF16CodePage(t *testing.T) {
	fields := []Field{
		fld(TagProtocolVersion, hx(t, "00000e0b")), gfield(TagCapabilities, 11), fld(TagSystemCodePage, []byte("4103")),
		gfield(TagClientAddress, 15), gfield(TagPartnerSystem, 9), gfield(TagPartnerHost, 17),
		gfield(TagConnectionType, 1), gfield(TagKernelPatch, 4), gfield(TagKernelRelease, 4),
		gfield(TagDestination, 10), gfield(TagProgram, 8), gfield(TagResponseStart, 0),
		fld(tagAbapErrorMessage, utf16leBytes("Rejected")), gfield(TagEnd, 0),
	}
	d, err := DecodeInitialLogonResponse(respG(t, fields, errorPrefixHex))
	if err != nil || d.Rejection == nil || d.Rejection.Text != "Rejected" {
		t.Fatalf("decoded = %+v, %v", d, err)
	}
}

func TestGrammarErrorRejectionSingleByteFailsClosed(t *testing.T) {
	cases := []struct {
		name     string
		text     []byte
		codePage string
		substr   string
	}{
		{"unsupported single-byte code page", []byte("Rejected"), "1500", "unsupported single-byte code page"},
		{"C0 control byte", []byte("Bad\x07text"), "1100", "control byte"},
		{"C1 control byte", []byte("Bad\x85text"), "1100", "control byte"},
		{"embedded NUL", []byte("Bad\x00text"), "1100", "NUL"},
	}
	for _, c := range cases {
		_, err := DecodeInitialLogonResponse(respG(t, kernel753RefusalFields(t, c.text, []byte(c.codePage)), errorPrefixHex))
		if err == nil || !strings.Contains(err.Error(), c.substr) {
			t.Fatalf("%s = %v", c.name, err)
		}
	}
	// Latin-1 letters above 0x9f are text, not control bytes.
	d, err := DecodeInitialLogonResponse(respG(t, kernel753RefusalFields(t, []byte("Kennwort ung\xfcltig"), []byte("1100")), errorPrefixHex))
	if err != nil || d.Rejection == nil || d.Rejection.Text != "Kennwort ungültig" {
		t.Fatalf("latin-1 text = %+v, %v", d, err)
	}
}

func TestGrammarErrorPreambleRejectsMalformedControls(t *testing.T) {
	base := kernel753RefusalFields(t, []byte("x"), []byte("1100"))
	// base: 0 protocol, 1 capabilities, 2 logon status, 3 code page,
	// 4 client address, 5 0x0020, 6 0x0021, 7..13 required, 14 ResponseStart,
	// 15 message, 16 End.
	without := func(i int) []Field { return append(clone(base[:i]), base[i+1:]...) }
	insertAt := func(i int, f Field) []Field { return append(append(clone(base[:i]), f), base[i:]...) }
	replace := func(i int, f Field) []Field { out := clone(base); out[i] = f; return out }
	cases := []struct {
		name   string
		fields []Field
	}{
		{"duplicate optional control", insertAt(6, gfield(Tag(0x0020), 46))},
		{"unknown control", insertAt(6, gfield(Tag(0x0999), 4))},
		{"0x0020 at the UTF-16 width", replace(5, gfield(Tag(0x0020), 92))},
		{"0x0021 at a wrong width", replace(6, gfield(Tag(0x0021), 11))},
		{"0x0450 at the UTF-16 width", insertAt(4, gfield(Tag(0x0450), 6))},
		{"logon status of two bytes", replace(2, gfield(TagLogonStatus, 2))},
		{"optional control before the capabilities", insertAt(1, gfield(Tag(0x0021), 10))},
		{"optional control after ResponseStart", append(without(6)[:14], append([]Field{gfield(Tag(0x0021), 10)}, without(6)[14:]...)...)},
		{"missing required partner host", without(8)},
	}
	for _, c := range cases {
		if _, err := DecodeInitialLogonResponse(respG(t, c.fields, errorPrefixHex)); err == nil {
			t.Fatalf("%s accepted", c.name)
		}
	}
}

func TestLogonResponseShapeShowsNoValues(t *testing.T) {
	refusal := respG(t, kernel753RefusalFields(t, []byte("SENTINEL"), []byte("1100")), errorPrefixHex)
	got := LogonResponseShape(refusal)
	for _, want := range []string{errorPrefixHex + " 0x0103/4", " 0x0016/4=1100", " 0x0020/46", " 0x0402/8", " 0xffff/0"} {
		if !strings.Contains(got, want) {
			t.Errorf("shape %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "SENTINEL") {
		t.Errorf("shape shows a value: %q", got)
	}
	if !strings.HasSuffix(got, " 0xffff/0 +2") || !strings.HasSuffix(LogonResponseShape(append(clone2(refusal), 1, 2, 3)), " 0xffff/0 +5") {
		t.Errorf("shape does not count the bytes after the chain: %q", got)
	}
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"empty":          {nil, "0 bytes with an unknown prefix"},
		"short":          {refusal[:5], "5 bytes with an unknown prefix"},
		"text as prefix": {utf16leBytes("SENTINEL"), "16 bytes with an unknown prefix"},
		"truncated":      {refusal[:40], errorPrefixHex + " and 28 bytes that are no field chain"},
	} {
		if got := LogonResponseShape(c.data); got != c.want {
			t.Errorf("%s: shape = %q, want %q", name, got, c.want)
		}
	}
	many := make([]Field, 1000)
	for i := range many {
		many[i] = gfield(Tag(0x0402), 0)
	}
	got = LogonResponseShape(respG(t, append(many, gfield(TagEnd, 0)), errorPrefixHex))
	if len(got) > 1024 || !strings.Contains(got, " and 937 more fields") {
		t.Errorf("shape of 1001 fields has %d bytes: %q", len(got), got)
	}
}

func clone2(b []byte) []byte { return append([]byte(nil), b...) }

var _ = strings.Contains
