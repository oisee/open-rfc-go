// SPDX-License-Identifier: Apache-2.0

package rfcserver

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"sync/atomic"

	"github.com/oisee/open-rfc-go/internal/classicrfc"
	"github.com/oisee/open-rfc-go/internal/cpic"
	"github.com/oisee/open-rfc-go/internal/transport"
)

// ServeConscious answers a live SM59 type-3 client by GENERATING each response
// from a registered Go handler, not by replaying a capture. It reuses the proven
// handshake (echo the gateway record, generate the logon-accept by mirroring this
// client's conversation id and RFC GUID), then for every function request it
// decodes the call, dispatches it to d, and wraps the handler's classic-encoded
// response in an F_SAP_SEND record. This is the "conscious" server — the base for
// the polyglot RFC bridge (docs/polyglot-rfc-server.md).
//
// It generates classic-serialization responses, so the client must speak classic
// (SM59 Special Options → Serializer = Classic serializer). RFC_PING falls back
// to the baked ping dance when no handler is registered for it.
func ServeConscious(conn net.Conn, d *Dispatcher, logf func(string), dump func(dir string, frame []byte)) {
	defer conn.Close()
	log := func(s string) {
		if logf != nil {
			logf(s)
		}
	}
	t := transport.New(conn, transport.Options{})
	ctx := context.Background()
	send := func(b []byte) error {
		if dump != nil {
			dump("S->C", b)
		}
		return t.Send(b)
	}
	var convID, guid []byte
	// the sequence the client offers at F_INITIALIZE and expects to see again
	// when the conversation is allocated
	var sequence [2]byte
	pingStep := 0
	// a call that arrived in more than one record, until its last one
	var pending []byte
	// set once this conversation has accepted an Eclipse logon: from then on
	// every call is Eclipse-framed, even the metadata calls whose chain opens
	// with the same four bytes as a classic CUT prefix and so cannot be told
	// apart from an SM59 call by their bytes alone.
	conversationIsEclipse := false
	// set once ClassicLogon has admitted a CPIC-init in this conversation
	conversationIsClassic := false
	for {
		got, err := t.Receive(ctx)
		if err != nil {
			log(fmt.Sprintf("client closed: %v", err))
			return
		}
		if dump != nil {
			dump("C->S", got)
		}
		switch {
		case len(got) == 64: // gateway record
			reply := append([]byte(nil), got...)
			reply[gatewayAckOffset1] = gatewayAckLevel
			reply[gatewayAckOffset2] = gatewayAckCaps
			copy(reply[gatewayAckLevelOffset:], gatewayAckLevelText)
			if send(reply) != nil {
				return
			}
			log("CONNECT: gateway acknowledged")
		case len(got) >= appcInitReplyLength && got[0] == 0x06 && got[1] == 0x01: // APPC F_INITIALIZE
			// The conversation id is ours to choose and the client uses it
			// from here on, so it is kept rather than generated twice.
			convID = newConversationID()
			reply := append([]byte(nil), got[:appcInitReplyLength]...)
			reply[appcInitLevelOffset] = appcInitLevelAck
			copy(reply[appcInitConvOffset:appcInitConvOffset+appcInitConvLength], convID)
			copy(sequence[:], got[appcInitCounterFrom:appcInitCounterFrom+2])
			copy(reply[appcInitCounterTo:], sequence[:])
			if send(reply) != nil {
				return
			}
			log(fmt.Sprintf("INITIALIZE: conversation %s", string(convID)))
		case len(got) == appcAllocReplyLength && got[0] == 0x06 && got[1] == 0x05: // APPC F_ALLOCATE
			reply := append([]byte(nil), got...)
			reply[appcAllocFlagOffset] = appcAllocFlagValue
			reply[appcAllocStateOffset] = appcAllocStateValue
			copy(reply[appcAllocLevelOffset:], gatewayAckLevelText)
			copy(reply[appcAllocCounterAt:], sequence[:])
			if send(reply) != nil {
				return
			}
			log("ALLOCATE: conversation open")
		case len(got) >= 48 && got[0] == 0x06 && got[1] == 0x03: // CPIC-init
			if d.AuthenticateLogon != nil {
				// Static bridge auth supports the Eclipse profile only; the
				// legacy CPIC template must never bypass its authentication gate.
				// Demo mode opts in through ClassicLogon instead. A socket logs
				// on once, whichever path admitted it.
				if d.ClassicLogon == nil || conversationIsEclipse || conversationIsClassic {
					_, _ = d.AuthenticateLogon(nil)
					return
				}
				if err := d.ClassicLogon(); err != nil {
					log(err.Error())
					return
				}
				conversationIsClassic = true
			}
			convID = append([]byte(nil), got[40:48]...)
			guid = findRFCGUID(got)
			acc := patchSession(acceptFor(len(got)), convID, guid)
			if send(acc) != nil {
				return
			}
			pingStep = 0
			log(fmt.Sprintf("LOGON: init=%dB accept=%dB (conv=%s)", len(got), len(acc), string(convID)))
		// NEXT: Eclipse's first F_SAP_SEND is a logon, not a call.
		//
		// An SM59 client logs on with its own verb, 0x06 0x03, and the branch
		// above answers it from a template. Eclipse does not: it opens the
		// conversation and then sends the logon *inside* an F_SAP_SEND, so it
		// arrives here and is handed to DecodeCutFunctionRequest, which quite
		// correctly says "bad CUT request prefix". Measured against a live
		// Eclipse on 2026-09-14: handshake, initialize and allocate all
		// answered, and this is where it stops.
		//
		// The answer is within reach and has the same shape as the rest. In
		// eleven captured conversations the exchange is always 374 bytes in
		// and 746 out, and those 746 differ in nineteen bytes: the
		// conversation id at 41..47 and the counter at 77 and 79, both of
		// which are already produced here, one byte at 7, and then 606..609,
		// 611, 614..615 and 735..736, which are not yet identified.
		//
		// So: recognise a logon payload before decoding it as a call, and
		// answer it from a template the way the 0x06 0x03 branch does.
		case len(got) > 80 && got[0] == 0x06 && (got[1] == byte(0xcb) || got[1] == byte(0x09)): // function request
			// A call longer than one record continues in F_RECEIVE records
			// (0x06 0x09), the way the system's own long answers do; the
			// header's info byte says whether this record is the last. The
			// pieces are joined before anything reads them.
			payload := got[80:]
			if d.AuthenticateLogon != nil && !conversationIsEclipse && !conversationIsClassic {
				limit := d.MaxLogonBytes
				if limit == 0 {
					limit = DefaultMaxLogonBytes
				}
				if len(payload) > limit-len(pending) {
					_, _ = d.AuthenticateLogon(nil)
					return
				}
			}
			if pending != nil {
				pending = append(pending, payload...)
				payload = pending
			}
			if got[30] != recordInfoFinal {
				if pending == nil {
					pending = append([]byte(nil), payload...)
				}
				log(fmt.Sprintf("SESSION: record continues (%d bytes so far)", len(pending)))
				continue
			}
			pending = nil
			// …or a logon. Eclipse sends its logon inside an F_SAP_SEND after
			// the conversation is already open, so the payload here is a CPIC
			// logon rather than a call and has no CUT prefix. Told apart by
			// that prefix rather than by length, which would be a guess.
			identity := d.Identity
			if d.AuthenticateLogon != nil && ((!conversationIsEclipse && !conversationIsClassic) || isEclipseLogon(payload)) {
				var err error
				identity, err = d.AuthenticateLogon(payload)
				if err != nil {
					log(err.Error())
					return
				}
			}
			if isEclipseLogon(payload) {
				log(fmt.Sprintf("LOGON: %d bytes", len(got)-80))
				accept, aerr := eclipseLogonAccept(got, convID, sequence, identity)
				if aerr != nil {
					log("LOGON: " + aerr.Error())
					return
				}
				if send(accept) != nil {
					return
				}
				conversationIsEclipse = true
				log(fmt.Sprintf("LOGON: accepted (conv=%s)", string(convID)))
				continue
			}
			req, derr := DecodeFunctionRequest(payload)
			if derr != nil {
				// The head, because a decode error names the rule that failed
				// and not the bytes that failed it, and the bytes are what
				// says which framing this actually is.
				log(fmt.Sprintf("SESSION: decode error: %v (%d bytes, head %x)",
					derr, len(payload), payload[:min(len(payload), 48)]))
				return
			}
			if conversationIsEclipse {
				req.Eclipse = true
			}
			fn := req.FunctionName
			if _, ok := d.handler(fn); !ok && fn == "RFC_PING" {
				// no ping handler: keep the client alive with the recorded dance
				resp := patchSession(smartPingSteps[pingStep%len(smartPingSteps)], convID, guid)
				if send(resp) != nil {
					return
				}
				pingStep++
				log("SESSION: RFC_PING (ping dance)")
				continue
			}
			var respCUT []byte
			var werr error
			log("SESSION: " + describeRequest(req))
			if len(req.Imports) == 0 && len(req.XrfcParameters) == 0 && len(req.Tables) == 0 && req.Compact == nil {
				log("SESSION: tags on the wire: " + DescribeChainTags(payload))
			}
			if resp, excKey, cause := d.Invoke(ctx, req); excKey != "" {
				if cause != nil {
					log(fmt.Sprintf("SESSION: %s -> %s: %v", req.FunctionName, excKey, cause))
				}
				respCUT, werr = EncodeCutFunctionExceptionResponse(excKey)
				log(fmt.Sprintf("SESSION: %s -> exception %s", fn, excKey))
			} else if req.Eclipse {
				respCUT, werr = EncodeEclipseResponse(resp, req)
				log(fmt.Sprintf("SESSION: %s -> answered (%d exports, %d tables, compact %d bytes)", fn, len(resp.Exports), len(resp.Tables), len(resp.Compact)))
			} else {
				respCUT, werr = EncodeCutFunctionResponseS4(resp.Exports, resp.Tables, resp.XrfcParameters, guid, req.RequestedOutputs)
				log(fmt.Sprintf("SESSION: %s -> generated (%d exports, %d tables)", fn, len(resp.Exports), len(resp.Tables)))
			}
			if werr != nil {
				log("SESSION: encode error: " + werr.Error())
				return
			}
			// The record a response travels in differs by who is listening, the
			// same way its chain does. Eclipse arrives through the gateway and
			// is answered in the gateway's own header; a classic client checks
			// the APPC extended info instead, and the gateway block makes it
			// say the reply belongs to another conversation.
			records, werr := responseRecords(respCUT, convID, binary.BigEndian.Uint16(got[4:6]), got[76:80])
			if werr != nil {
				log("SESSION: wrap error: " + werr.Error())
				return
			}
			for _, record := range records {
				if send(record) != nil {
					return
				}
			}
			if len(records) > 1 {
				log(fmt.Sprintf("SESSION: %d bytes sent in %d records", len(respCUT), len(records)))
			}
		default:
			// control frames need no reply
		}
	}
}

// DefaultDispatcher returns a dispatcher with a few demonstration handlers, so a
// conscious server answers common calls out of the box: RFC_PING (empty success)
// and STFC_CONNECTION (echoes REQUTEXT back as ECHOTEXT with a RESPTEXT banner).
// Real deployments register their own handlers — the base for the polyglot bridge.
func DefaultDispatcher() *Dispatcher {
	d := NewDispatcher()
	// RFC_PING is intentionally left unregistered so ServeConscious answers it with
	// the proven ping dance; STFC_CONNECTION exercises the generated path.
	d.Handle("STFC_CONNECTION", func(ctx context.Context, req Request) (Response, error) {
		var echo []byte
		for _, imp := range req.Imports {
			if imp.Name == "REQUTEXT" {
				echo = imp.Value
			}
		}
		resp, err := classicrfc.EncodeAbapChar("open-rfc-go conscious server", 255)
		if err != nil {
			return Response{}, err
		}
		return Response{Exports: []cpic.NamedValue{
			{Name: "ECHOTEXT", Value: echo},
			{Name: "RESPTEXT", Value: resp},
		}}, nil
	})
	return d
}

// A conversation id: eight ASCII digits, which is the shape the system uses.
// It only has to be unique within this server for as long as the client keeps
// the conversation, so a counter is enough and is kinder to read in a log
// than randomness would be.
var conversationCounter atomic.Uint64

func newConversationID() []byte {
	n := conversationCounter.Add(1) % 100000000
	return []byte(fmt.Sprintf("%08d", n))
}

// describeRequest names what a call actually carried.
//
// "the call carries no REQUEST parameter" says which parameter is missing and
// nothing about which ones arrived, so it cannot distinguish a client that
// sends something else from a decoder that loses the name — and for an xRFC
// parameter the name is never on the wire at all, only in the root element of
// the XML, so losing it is a real possibility rather than a remote one.
func describeRequest(req Request) string {
	var parts []string
	if len(req.Imports) > 0 {
		names := make([]string, 0, len(req.Imports))
		for _, p := range req.Imports {
			names = append(names, fmt.Sprintf("%s[%d]", p.Name, len(p.Value)))
		}
		parts = append(parts, "imports "+strings.Join(names, " "))
	}
	if len(req.XrfcParameters) > 0 {
		names := make([]string, 0, len(req.XrfcParameters))
		for _, p := range req.XrfcParameters {
			names = append(names, fmt.Sprintf("%q[%d]", p.Name, len(p.Value)))
		}
		parts = append(parts, "xrfc "+strings.Join(names, " "))
	}
	if len(req.Tables) > 0 {
		names := make([]string, 0, len(req.Tables))
		for _, t := range req.Tables {
			names = append(names, fmt.Sprintf("%s[%d rows]", t.Name, len(t.Rows)))
		}
		parts = append(parts, "tables "+strings.Join(names, " "))
	}
	if len(req.RequestedOutputs) > 0 {
		parts = append(parts, "wants "+strings.Join(req.RequestedOutputs, " "))
	}
	if len(parts) == 0 {
		return req.FunctionName + " carried nothing this decoder recognised"
	}
	return req.FunctionName + ": " + strings.Join(parts, "; ")
}
