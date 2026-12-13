// SPDX-License-Identifier: Apache-2.0
//
// The dispatch layer: bind decoded CUT requests to Go handlers and encode their
// responses. This is the reusable core of an RFC server — the same Dispatcher
// serves an in-process peer, a registered gateway server, and the polyglot
// bridge. Original work for open-rfc-go (milestone 8). See docs/porting-plan.md
// and docs/polyglot-rfc-server.md.

package rfcserver

import (
	"context"
	"errors"
	"sync"

	"github.com/oisee/open-rfc-go/internal/cpic"
)

// UnknownFunctionKey is the exception key returned when no handler is registered
// for a called function.
const UnknownFunctionKey = "FU_NOT_FOUND"

// SystemFailureKey is the exception key returned when a handler fails with a
// non-Exception error.
const SystemFailureKey = "SYSTEM_FAILURE"

// Response is what a handler returns on success: export scalars and tables. The
// values are already-encoded wire bytes (use classicrfc/structure to build them).
type Response struct {
	Exports []cpic.NamedValue
	Tables  []Table
	// XrfcParameters are recursive parameters, each already encoded as xRFC
	// XML. A function whose exports are structures of structures — ADT's REST
	// endpoint is one — answers here and not in Exports.
	XrfcParameters []cpic.NamedValue
	// Compact is a recursive parameter to be sent as SAP Binary XML in the
	// 0x4000 family, the way SADT_REST_RFC_ENDPOINT answers Eclipse. The
	// document is given plain; the encoder compresses it. CompactName is the
	// parameter's name, for the 0x0205 echo.
	Compact     []byte
	CompactName string

	// Outputs are the scalar and xRFC exports of an Eclipse answer, in the
	// order the system returns them — which is the function's parameter order,
	// not the order the client asked for them, and interleaves the two kinds
	// (a DDIF answer is DFIES_WA, then the LINES_DESCR xRFC, then X030L_WA).
	// The Eclipse encoder uses this list; the S/4 path uses Exports and
	// XrfcParameters.
	Outputs []Output
}

// Output is one named export of an Eclipse answer.
type Output struct {
	Name  string
	XML   bool // an xRFC recursive export (3c02 chunks) rather than a scalar
	Value []byte
}

// Exception is a handler error that raises a declared ABAP exception with Key.
type Exception struct{ Key string }

func (e *Exception) Error() string { return "rfcserver: ABAP exception " + e.Key }

// Handler processes one decoded request. Returning an *Exception raises that
// ABAP exception to the caller; any other error becomes a SYSTEM_FAILURE.
type Handler func(ctx context.Context, req Request) (Response, error)

// Dispatcher routes decoded CUT requests to registered handlers. It is safe for
// concurrent use.
type Dispatcher struct {
	mu       sync.RWMutex
	handlers map[string]Handler

	// Identity is what the logon answer says this server is. Eclipse is
	// configured with a system id before it connects and compares notes; see
	// LogonIdentity. Zero means "leave the template alone".
	Identity LogonIdentity
	// AuthenticateLogon, when set before serving, gates every application call.
	// Failure closes the connection without a logon-accept, as OSG does.
	AuthenticateLogon func(payload []byte) (LogonIdentity, error)
	// ClassicLogon, when set alongside AuthenticateLogon, admits a classic
	// CPIC-init logon (0x06 0x03, as SM59 sends it), which carries no
	// credentials to authenticate. Nil refuses it, which is what static auth
	// needs; demo mode sets it so classic callers are served as before. An
	// error closes the connection. Calls in a conversation it admitted are not
	// passed to AuthenticateLogon.
	ClassicLogon func() error
	// MaxLogonBytes bounds reassembly before AuthenticateLogon can decode it.
	// Zero uses the static verifier's default budget.
	MaxLogonBytes int
}

// NewDispatcher returns an empty dispatcher.
func NewDispatcher() *Dispatcher { return &Dispatcher{handlers: map[string]Handler{}} }

// Handle registers a handler for a function module name, replacing any previous
// handler for the same name.
func (d *Dispatcher) Handle(functionName string, h Handler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.handlers[functionName] = h
}

func (d *Dispatcher) handler(name string) (Handler, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	h, ok := d.handlers[name]
	return h, ok
}

// Dispatch decodes one inbound CUT request payload, invokes the registered
// handler, and returns the encoded response payload. A malformed request is a
// connection-level error (returned as err); an unknown function or a handler
// failure is returned in-band as an ABAP-exception response the caller can
// decode.
func (d *Dispatcher) Dispatch(ctx context.Context, requestPayload []byte) ([]byte, error) {
	req, err := DecodeCutFunctionRequest(requestPayload)
	if err != nil {
		return nil, err
	}
	h, ok := d.handler(req.FunctionName)
	if !ok {
		return EncodeCutFunctionExceptionResponse(UnknownFunctionKey)
	}
	resp, err := h(ctx, req)
	if err != nil {
		var exc *Exception
		if errors.As(err, &exc) && exc.Key != "" {
			return EncodeCutFunctionExceptionResponse(exc.Key)
		}
		return EncodeCutFunctionExceptionResponse(SystemFailureKey)
	}
	return EncodeCutFunctionResponse(resp.Exports, resp.Tables, resp.XrfcParameters)
}

// Invoke runs the handler for a decoded request and returns the structured
// Response, or a non-empty exception key if the function is unknown or the
// handler failed. It lets a server encode the reply itself (e.g. with the S4
// envelope) instead of taking Dispatch's pre-encoded classic bytes.
//
// The third return is the handler's own error, which the caller logs. It is
// separate from the key because the key is what goes on the wire — SYSTEM_
// FAILURE says only "something" to the client and, until this returned the
// cause as well, it said only that to us too. A bridge whose backend refuses a
// request, whose parameters fail to decode and whose response fails to encode
// reported the same three words for all three.
func (d *Dispatcher) Invoke(ctx context.Context, req Request) (Response, string, error) {
	h, ok := d.handler(req.FunctionName)
	if !ok {
		return Response{}, UnknownFunctionKey, nil
	}
	resp, err := h(ctx, req)
	if err != nil {
		var exc *Exception
		if errors.As(err, &exc) && exc.Key != "" {
			return Response{}, exc.Key, err
		}
		return Response{}, SystemFailureKey, err
	}
	return resp, "", nil
}
