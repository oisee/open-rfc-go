// SPDX-License-Identifier: Apache-2.0
//
// The typed error of a logon reply that did not log on, over the scripted mock
// transport. Original work. Field shapes follow internal/cpic/grammar_test.go;
// values are synthetic.

package client

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oisee/open-rfc-go/internal/appc"
	"github.com/oisee/open-rfc-go/internal/cpic"
)

// logonErrorCPIC is an error-class logon reply: the UTF-16 preamble, then facts.
func logonErrorCPIC(t *testing.T, facts ...cpic.Field) []byte {
	t.Helper()
	field := func(tag cpic.Tag, n int) cpic.Field {
		return cpic.Field{Tag: uint16(tag), Value: make([]byte, n)}
	}
	fields := []cpic.Field{
		{Tag: uint16(cpic.TagProtocolVersion), Value: mustHex(t, "00000e0b")},
		field(cpic.TagCapabilities, 11), field(cpic.TagSystemCodePage, 8), field(cpic.TagClientAddress, 30),
		field(cpic.TagPartnerSystem, 18), field(cpic.TagPartnerHost, 34), field(cpic.TagConnectionType, 2),
		field(cpic.TagKernelPatch, 8), field(cpic.TagKernelRelease, 8), field(cpic.TagDestination, 20),
		field(cpic.TagProgram, 16), field(cpic.TagResponseStart, 0),
	}
	fields = append(append(fields, facts...), field(cpic.TagEnd, 0))
	chain, err := cpic.EncodeFieldChain(uint16(cpic.TagStart), fields, cpic.FieldChainLimits{})
	if err != nil {
		t.Fatal(err)
	}
	out := append(mustHex(t, "010100080101010101010000"), chain...)
	return append(out, 0xff, 0xff)
}

func utf16Field(tag uint16, s string) cpic.Field {
	value := make([]byte, 0, 2*len(s))
	for i := 0; i < len(s); i++ { // ASCII only
		value = append(value, s[i], 0)
	}
	return cpic.Field{Tag: tag, Value: value}
}

// logonWith runs one logon against reply and returns its error.
func logonWith(t *testing.T, reply []byte) error {
	t.Helper()
	convID, connIndex := []byte("CONV0001"), uint16(7)
	replies := append(handshakeReplies(t, convID, connIndex),
		incomingDataRecord(convID, connIndex, appc.VectorEndOfMessage|0x08, reply))
	mock := &mockTransport{replies: replies}
	sess, err := Open(context.Background(), SessionOptions{Host: "mock", Port: 3200, ApplicationServerService: "sapdp00", Transport: mock})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	err = sess.LogonAndPing(context.Background(), LogonOptions{Client: "001", User: "TESTER", Password: "secret"})
	if err == nil || sess.Authenticated() {
		t.Fatalf("logon succeeded: %v", err)
	}
	if !errors.Is(err, ErrSession) {
		t.Errorf("error does not wrap ErrSession: %v", err)
	}
	return err
}

func TestLogonRefusalKeepsMessageIdentity(t *testing.T) {
	cases := []struct {
		name               string
		facts              []cpic.Field
		class, typ, number string
		text, message      string
	}{
		{"identity and text", []cpic.Field{utf16Field(0x0402, "Refused"), utf16Field(0x0415, "00"), utf16Field(0x0416, "E"), utf16Field(0x0417, "152")},
			"00", "E", "152", "Refused", "client: cpic session: SAP rejected logon: Refused"},
		{"identity only", []cpic.Field{utf16Field(0x0415, "00"), utf16Field(0x0416, "E"), utf16Field(0x0417, "152")},
			"00", "E", "152", "", "client: cpic session: SAP rejected the initial CPIC logon"},
		{"text only", []cpic.Field{utf16Field(0x0402, "Refused")},
			"", "", "", "Refused", "client: cpic session: SAP rejected logon: Refused"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := logonWith(t, logonErrorCPIC(t, tc.facts...))
			if err.Error() != tc.message {
				t.Errorf("Error() = %q, want %q", err, tc.message)
			}
			var reply *LogonReplyError
			if !errors.As(err, &reply) || reply.Rejection == nil {
				t.Fatalf("no rejection in %T: %v", err, err)
			}
			r := reply.Rejection
			if r.MessageClass != tc.class || r.MessageType != tc.typ || r.MessageNumber != tc.number || r.Text != tc.text {
				t.Errorf("rejection = %+v", r)
			}
			if reply.Rule != "" || reply.Shape != "" {
				t.Errorf("a decoded refusal names a broken rule %q, shape %q", reply.Rule, reply.Shape)
			}
		})
	}
}

// A reply the decoder does not accept says which rule it broke and its shape,
// but no field value: the reply echoes user, client and host.
func TestUndecodedLogonReplyNamesRuleAndShape(t *testing.T) {
	reply := logonErrorCPIC(t, utf16Field(0x0402, "SENTINEL"), utf16Field(0x0999, "SENTINEL"))
	err := logonWith(t, reply)
	var replyErr *LogonReplyError
	if !errors.As(err, &replyErr) {
		t.Fatalf("got %T: %v", err, err)
	}
	if replyErr.Rejection != nil || replyErr.Rule != "error-envelope" {
		t.Errorf("rejection = %+v, rule = %q; want none and error-envelope", replyErr.Rejection, replyErr.Rule)
	}
	for _, want := range []string{"010100080101010101010000", "0x0402/16", "0x0999/16"} {
		if !strings.Contains(replyErr.Shape, want) {
			t.Errorf("shape %q lacks %q", replyErr.Shape, want)
		}
	}
	if strings.Contains(err.Error()+replyErr.Shape, "SENTINEL") || strings.Contains(replyErr.Shape, "530045004e00") {
		t.Errorf("a field value is in the error: %v, shape %q", err, replyErr.Shape)
	}
	if !strings.HasPrefix(err.Error(), "client: cpic session: CPIC logon response is malformed: ") {
		t.Errorf("Error() = %q", err)
	}
}
