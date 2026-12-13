// SPDX-License-Identifier: Apache-2.0

package rfcserver

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/oisee/open-rfc-go/internal/classicrfc"
	"github.com/oisee/open-rfc-go/internal/cpic"
)

// TestConsciousDispatchEcho drives the conscious dispatch path end to end without
// a socket: encode an STFC_CONNECTION request, dispatch it through the default
// handlers, and decode the generated response — the echoed REQUTEXT must return.
func TestConsciousDispatchEcho(t *testing.T) {
	req, err := classicrfc.EncodeAbapChar("hello conscious", 255)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := cpic.EncodeCutFunctionRequest(cpic.CutFunctionRequestInput{
		FunctionName: "STFC_CONNECTION",
		Imports:      []cpic.NamedValue{{Name: "REQUTEXT", Value: req}},
	})
	if err != nil {
		t.Fatal(err)
	}
	respPayload, err := DefaultDispatcher().Dispatch(context.Background(), payload)
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	env, err := cpic.DecodeFunctionResultFields(respPayload)
	if err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !env.Success {
		t.Fatalf("expected a successful response")
	}
	res, err := classicrfc.DecodeResult(env.Fields)
	if err != nil {
		t.Fatalf("decode result: %v", err)
	}
	var echo string
	for _, s := range res.Scalars {
		if s.Name == "ECHOTEXT" {
			echo, _ = classicrfc.DecodeAbapChar(s.Value)
		}
	}
	if echo != "hello conscious" {
		t.Fatalf("ECHOTEXT = %q, want %q", echo, "hello conscious")
	}
}

func TestConsciousDispatchUnknownFunction(t *testing.T) {
	payload, err := cpic.EncodeCutFunctionRequest(cpic.CutFunctionRequestInput{FunctionName: "NO_SUCH_FM"})
	if err != nil {
		t.Fatal(err)
	}
	respPayload, err := DefaultDispatcher().Dispatch(context.Background(), payload)
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	env, err := cpic.DecodeFunctionResultFields(respPayload)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.Success {
		t.Fatalf("expected an exception for an unknown function")
	}
}

// A gated socket logs on once. The dispatcher's callbacks here always admit,
// so only ServeConscious itself can refuse the second logon.
func TestConsciousGatedSocketLogsOnOnce(t *testing.T) {
	cpicInit := func() []byte {
		b := make([]byte, 1444)
		b[0], b[1], b[30], b[31] = 6, 3, 5, 12
		copy(b[40:48], "00000001")
		return b
	}
	eclipseLogon := func() []byte {
		b := make([]byte, 80)
		b[0], b[1], b[30], b[31] = 6, 0xcb, recordInfoFinal, 12
		copy(b[40:48], "00000001")
		return append(append(b, eclipseLogonPrefix...), make([]byte, 64)...)
	}
	for name, first := range map[string]func() []byte{"classic": cpicInit, "eclipse": eclipseLogon} {
		t.Run(name+"-then-classic", func(t *testing.T) {
			d := NewDispatcher()
			d.AuthenticateLogon = func([]byte) (LogonIdentity, error) { return LogonIdentity{}, nil }
			d.ClassicLogon = func() error { return nil }
			client, server := net.Pipe()
			defer client.Close()
			go func() { defer server.Close(); ServeConscious(server, d, nil, nil) }()
			_ = client.SetDeadline(time.Now().Add(2 * time.Second))
			if _, err := client.Write(niFrame(first())); err != nil {
				t.Fatal(err)
			}
			if _, err := readNiFrame(client); err != nil {
				t.Fatalf("first logon refused: %v", err)
			}
			if _, err := client.Write(niFrame(cpicInit())); err != nil {
				return // already closed
			}
			if got, err := readNiFrame(client); err == nil {
				t.Fatalf("second logon received %d bytes", len(got))
			}
		})
	}
}
