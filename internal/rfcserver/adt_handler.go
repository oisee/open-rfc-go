// SPDX-License-Identifier: Apache-2.0
// Shared editing-context selection and stateful HTTP requests adapted from open-steamgate
// tools/protocols/rfc-server.mjs at 7d8e0617a8e5ded4ead65da534acf1f1b2021863 (MIT there),
// ported by its copyright holder under Apache-2.0. See docs/provenance.md.

package rfcserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/oisee/open-rfc-go/internal/bxml"
	"github.com/oisee/open-rfc-go/internal/classicrfc"
	"github.com/oisee/open-rfc-go/internal/cpic"
	"github.com/oisee/open-rfc-go/internal/xrfc"
)

// ADT over RFC, delegated to whatever speaks HTTP.
//
// SADT_REST_RFC_ENDPOINT carries a whole HTTP exchange inside one RFC call, so
// the handler for it does not interpret ADT at all: it unwraps a request,
// makes it, and wraps the answer. Everything that knows what /sap/bc/adt means
// stays behind the backend URL.
//
// That is what makes the thing testable. Pointed at a real system it proves
// the transport, because the backend is known good; pointed at an
// implementation it proves the implementation, because the transport already
// is. Two unknowns that would otherwise hide inside each other, separated by
// one flag.
const (
	adtMaxBodyBytes = 64 << 20

	// Hop-by-hop headers belong to the connection that carried them, and this
	// call arrived over RFC where there was no such connection. Forwarding
	// them makes the backend answer about a transport that does not exist.
	hopByHop = "connection,keep-alive,proxy-authenticate,proxy-authorization,te,trailer,transfer-encoding,upgrade"
)

var requestDescriptor = classicrfc.FunintParameter{
	ParameterClass: "I", ParameterName: "REQUEST", TableName: adtRestRequest, Exid: "v",
}

var responseDescriptor = classicrfc.FunintParameter{
	ParameterClass: "E", ParameterName: "RESPONSE", TableName: adtRestResponse, Exid: "v",
}

// ADTRestHandler answers SADT_REST_RFC_ENDPOINT by making the request against
// backend, which is an origin such as "http://localhost:8099".
func ADTRestHandler(backend Backend, client *http.Client) (Handler, error) {
	return adtRestHandler(backend, client, nil, nil, adtPrincipal{})
}

// ADTSessionHandler adds OSG's editing-context ownership to the HTTP handler.
// Only an authenticated identity may share its session with, or borrow one
// from, another socket through a lock handle; an unauthenticated (demo) one
// keeps its session to its own socket.
func ADTSessionHandler(backend Backend, session *ADTSession, sessions *ADTSessions, identity LogonIdentity, authenticated bool) (Handler, error) {
	return adtRestHandler(backend, session.client, session, sessions, principalOf(identity, authenticated))
}

func adtRestHandler(backend Backend, client *http.Client, session *ADTSession, sessions *ADTSessions, principal adtPrincipal) (Handler, error) {
	base, err := backend.origin()
	if err != nil {
		return nil, err
	}
	if client == nil {
		// A jar, and one per handler.
		//
		// ADT keeps a stateful context and selects it with a sap-contextid
		// cookie: lock, write, activate are three calls that must land in the
		// same one. A client that forgets its cookies between calls turns that
		// into three unrelated sessions and the write presents a handle whose
		// session has gone.
		//
		// Per handler rather than per process because a conversation belongs to
		// one caller. Two Eclipses sharing a jar would share a context, which
		// is a data leak wearing the costume of a caching bug.
		//
		// The CSRF token lives beside this jar, in adt_csrf.go: it belongs to
		// the session the jar holds, and over RFC the bridge is the one that
		// has a session at all. This once said Eclipse does the dance itself.
		// It does not — see adt_csrf.go for what the wire showed.
		jar, err := cookiejar.New(nil)
		if err != nil {
			return nil, fmt.Errorf("rfcserver: cookie jar: %w", err)
		}
		client = &http.Client{Jar: jar}
	}
	// A supplied client can also be used elsewhere; confine this handler without
	// changing that client's redirect policy. Probes use this same guarded copy.
	confined := *client
	redirect := client.CheckRedirect
	confined.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := admitBackendURL(base, req.URL); err != nil {
			return err
		}
		if redirect != nil {
			return redirect(req, via)
		}
		if len(via) >= 10 {
			return fmt.Errorf("%w: too many redirects", ErrADTTarget)
		}
		return nil
	}
	client = &confined
	if session != nil {
		session.client = client
	}
	graph := ADTRestGraph()
	csrf := &csrfState{}

	return func(ctx context.Context, req Request) (Response, error) {
		var decoded any
		if req.Compact != nil {
			// Eclipse: the parameter is Binary XML in the 0x4000 family
			tree, err := bxml.Decode(req.Compact)
			if err != nil {
				return Response{}, fmt.Errorf("rfcserver: REQUEST could not be read: %w", err)
			}
			root, err := bxml.PayloadRoot(tree)
			if err != nil {
				return Response{}, fmt.Errorf("rfcserver: REQUEST could not be read: %w", err)
			}
			if root.Name != "REQUEST" {
				return Response{}, fmt.Errorf("rfcserver: the compact parameter is %s, not REQUEST", root.Name)
			}
			decoded = requestValueOf(root)
		} else {
			xml, err := namedXrfc(req.XrfcParameters, "REQUEST")
			if err != nil {
				return Response{}, err
			}
			decoded, err = xrfc.DecodeRecursiveParameter(requestDescriptor, graph, xml, xrfc.RecursiveLimits{})
			if err != nil {
				return Response{}, fmt.Errorf("rfcserver: REQUEST could not be read: %w", err)
			}
		}
		client, csrf := client, csrf
		var target *url.URL
		var owner *ADTSession
		var reservation *lockReservation
		selected := session
		if sessions != nil {
			outgoing, err := httpRequestOf(ctx, base, decoded)
			if err != nil {
				return Response{}, err
			}
			target = outgoing.URL
			selected, owner = sessions.selectSession(session, target.Query().Get("lockHandle"), principal)
			// A shared cookie jar and CSRF token form one transaction, including
			// probes, retries, body reads, and lock bookkeeping.
			defer selected.pending.Done()
			selected.mu.Lock()
			defer selected.mu.Unlock()
			client, csrf = selected.client, &selected.csrf
			selected.resetCookieRefusals()
			// Only an authenticated LOCK is recorded, so only it is counted.
			if principal.authenticated && isLockRequest(decoded, target) {
				reservation, err = sessions.reserveLock(selected)
				if err != nil {
					return Response{}, err
				}
				defer reservation.release()
			}
		}
		send := func() (*http.Response, error) {
			outgoing, err := httpRequestOf(ctx, base, decoded)
			if err != nil {
				return nil, err
			}
			// who we are to the backend: the RFC logon authenticated the client
			// to us, and the backend saw none of it
			backend.apply(outgoing)
			if session != nil {
				if _, present := outgoing.Header[http.CanonicalHeaderKey("X-SAP-ADT-Sessiontype")]; !present {
					outgoing.Header.Set("X-SAP-ADT-Sessiontype", "stateful")
				}
			}
			if isModifyingMethod(outgoing.Method) {
				// Whatever token the caller put on the request was minted for a
				// session the backend never saw, so it is replaced rather than
				// forwarded.
				outgoing.Header.Del("X-CSRF-Token")
				token := csrf.get()
				if !isCSRFToken(token) {
					token, err = fetchCSRFToken(ctx, client, base, backend)
					if err != nil {
						return nil, err
					}
					csrf.set(token)
				}
				if isCSRFToken(token) {
					outgoing.Header.Set("X-CSRF-Token", token)
				}
			}
			// The cookies go on inside Do, from the jar, which is after this
			// and therefore after the token: a token paired with the cookies of
			// the session it replaced is the mismatch the server calls a CSRF
			// failure.
			return client.Do(outgoing)
		}

		answer, err := send()
		if err != nil {
			return Response{}, fmt.Errorf("rfcserver: the backend did not answer: %w", err)
		}
		if wantsCSRFToken(answer) {
			// The token was stale, or the backend wanted one and would not mint
			// it until asked. Mint again and send the request once more — once,
			// so a backend that always says Required answers Eclipse with its
			// 403 instead of being asked forever.
			_, _ = io.Copy(io.Discard, io.LimitReader(answer.Body, 1<<20))
			answer.Body.Close()
			csrf.set("")
			answer, err = send()
			if err != nil {
				return Response{}, fmt.Errorf("rfcserver: the backend did not answer: %w", err)
			}
		}
		// A successful exchange can rotate the token together with the session
		// cookies. Keeping the old token would pair it with the jar's new session.
		if token := answer.Header.Get("X-CSRF-Token"); answer.StatusCode >= 200 && answer.StatusCode < 300 && isCSRFToken(token) {
			csrf.set(token)
		}
		defer answer.Body.Close()
		body, err := io.ReadAll(io.LimitReader(answer.Body, adtMaxBodyBytes))
		if err != nil {
			return Response{}, fmt.Errorf("rfcserver: the backend's answer could not be read: %w", err)
		}
		if sessions != nil {
			if err := selected.checkCookies(); err != nil {
				return Response{}, err
			}
			if answer.StatusCode >= 200 && answer.StatusCode < 300 {
				sessions.record(selected, owner, principal, target, decoded, body, reservation)
			}
		}
		if req.Compact != nil {
			doc, err := bxml.Encode(responseElement(answer, body))
			if err != nil {
				return Response{}, fmt.Errorf("rfcserver: RESPONSE could not be written: %w", err)
			}
			return Response{Compact: doc, CompactName: "RESPONSE"}, nil
		}
		encoded, err := xrfc.EncodeRecursiveParameter(responseDescriptor, graph, responseValue(answer, body), xrfc.RecursiveLimits{})
		if err != nil {
			return Response{}, fmt.Errorf("rfcserver: RESPONSE could not be written: %w", err)
		}
		return Response{XrfcParameters: []cpic.NamedValue{{Name: "RESPONSE", Value: encoded}}}, nil
	}, nil
}

// requestValueOf reads a REQUEST document into the same value the xRFC codec
// produces, so one httpRequestOf serves both framings.
//
// A header row is `item`; the body is text, an opaque body, or absent — the
// capture has all three, and an absent one is an empty element.
func requestValueOf(root *bxml.Element) map[string]any {
	line := root.Child("REQUEST_LINE")
	var headers []any
	if fields := root.Child("HEADER_FIELDS"); fields != nil {
		for _, row := range fields.Children {
			headers = append(headers, map[string]any{
				"NAME":  row.ChildText("NAME"),
				"VALUE": row.ChildText("VALUE"),
			})
		}
	}
	var body []byte
	if b := root.Child("MESSAGE_BODY"); b != nil {
		switch {
		case b.HasBody:
			body = []byte(b.Body)
		case b.HasText:
			body = []byte(b.Text)
		}
	}
	return map[string]any{
		"REQUEST_LINE": map[string]any{
			"METHOD":  line.ChildText("METHOD"),
			"URI":     line.ChildText("URI"),
			"VERSION": line.ChildText("VERSION"),
		},
		"HEADER_FIELDS": headers,
		"MESSAGE_BODY":  body,
	}
}

// responseElement writes an HTTP answer as the RESPONSE document the system
// writes, measured over 478 of them:
//
//   - STATUS_CODE is four characters, the code and a blank ("200 ", "304 ");
//   - the header rows are named after their line type, IHTTPNVP, and the
//     first of them is always ~server_protocol, the ICF's own;
//   - an empty body is an empty element, not an empty body token.
func responseElement(answer *http.Response, body []byte) *bxml.Element {
	text := func(name, value string) *bxml.Element {
		return &bxml.Element{Name: name, Text: value, HasText: true}
	}
	row := func(name, value string) *bxml.Element {
		return &bxml.Element{Name: adtHeaderRow, Children: []*bxml.Element{text("NAME", name), text("VALUE", value)}}
	}
	rows := []*bxml.Element{row("~server_protocol", answer.Proto)}
	for name, values := range answer.Header {
		if strings.Contains(hopByHop, strings.ToLower(name)) {
			continue
		}
		for _, value := range values {
			rows = append(rows, row(name, value))
		}
	}
	reason := answer.Status
	if at := strings.IndexByte(reason, ' '); at >= 0 {
		reason = reason[at+1:]
	}
	messageBody := &bxml.Element{Name: "MESSAGE_BODY"}
	if len(body) > 0 {
		messageBody.Body = string(body)
		messageBody.HasBody = true
	}
	return &bxml.Element{Name: "RESPONSE", Children: []*bxml.Element{
		{Name: "STATUS_LINE", Children: []*bxml.Element{
			text("VERSION", answer.Proto),
			text("STATUS_CODE", fmt.Sprintf("%-4d", answer.StatusCode)),
			text("REASON_PHRASE", reason),
		}},
		{Name: "HEADER_FIELDS", Attrs: []bxml.Attr{{Name: "lines", Value: strconv.Itoa(len(rows))}}, Children: rows},
		messageBody,
	}}
}

func namedXrfc(parameters []cpic.NamedValue, name string) ([]byte, error) {
	for _, p := range parameters {
		if p.Name == name {
			return p.Value, nil
		}
	}
	return nil, fmt.Errorf("rfcserver: the call carries no %s parameter", name)
}

func httpRequestOf(ctx context.Context, base *url.URL, decoded any) (*http.Request, error) {
	fields, ok := decoded.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("rfcserver: REQUEST is not a structure")
	}
	line, _ := fields["REQUEST_LINE"].(map[string]any)
	method, _ := line["METHOD"].(string)
	target, _ := line["URI"].(string)
	if method == "" || target == "" {
		return nil, fmt.Errorf("rfcserver: REQUEST_LINE has no method or URI")
	}
	// The URI is a path with a query, as it was on the client's wire; the
	// origin is ours to choose, which is the whole point of the backend flag.
	ref, err := url.Parse(target)
	if err != nil {
		return nil, fmt.Errorf("rfcserver: REQUEST_LINE URI %q: %w", target, err)
	}
	if ref.IsAbs() || ref.Host != "" || ref.User != nil || ref.Opaque != "" || strings.HasPrefix(target, "//") {
		return nil, fmt.Errorf("%w: REQUEST_LINE URI must be a path and query", ErrADTTarget)
	}
	resolved := base.ResolveReference(ref)
	if err := admitBackendURL(base, resolved); err != nil {
		return nil, err
	}
	body, _ := fields["MESSAGE_BODY"].([]byte)
	outgoing, err := http.NewRequestWithContext(ctx, method, resolved.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("rfcserver: %w", err)
	}
	rows, _ := fields["HEADER_FIELDS"].([]any)
	for _, row := range rows {
		header, _ := row.(map[string]any)
		name, _ := header["NAME"].(string)
		value, _ := header["VALUE"].(string)
		if name == "" || strings.Contains(hopByHop, strings.ToLower(name)) {
			continue
		}
		if strings.EqualFold(name, "Host") || strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Cookie") {
			continue
		}
		outgoing.Header.Add(name, value)
	}
	return outgoing, nil
}

// ErrADTTarget identifies requests and redirects outside the backend boundary.
var ErrADTTarget = errors.New("rfcserver: ADT target outside configured backend")

func admitBackendURL(base, target *url.URL) error {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	if !strings.EqualFold(base.Scheme, target.Scheme) || !strings.EqualFold(base.Hostname(), target.Hostname()) || port(base) != port(target) || target.User != nil {
		return fmt.Errorf("%w: origin changed", ErrADTTarget)
	}
	// Captured ADT request lines start at /sap/bc/adt. Keep that root-relative
	// form with a configured base path: it restricts access, rather than being a prefix to
	// prepend. Clean decoded paths too, so escaped dot segments cannot escape.
	prefix := path.Clean("/" + strings.TrimPrefix(base.Path, "/"))
	actual := path.Clean("/" + strings.TrimPrefix(target.Path, "/"))
	if prefix != "/" && actual != prefix && !strings.HasPrefix(actual, prefix+"/") {
		return fmt.Errorf("%w: path outside backend base path", ErrADTTarget)
	}
	return nil
}

func responseValue(answer *http.Response, body []byte) map[string]any {
	headers := make([]any, 0, len(answer.Header))
	for name, values := range answer.Header {
		if strings.Contains(hopByHop, strings.ToLower(name)) {
			continue
		}
		for _, value := range values {
			headers = append(headers, map[string]any{"NAME": name, "VALUE": value})
		}
	}
	reason := answer.Status
	if at := strings.IndexByte(reason, ' '); at >= 0 {
		reason = reason[at+1:]
	}
	return map[string]any{
		"STATUS_LINE": map[string]any{
			"VERSION": answer.Proto,
			// a string on the wire, not a number: the dictionary calls it a
			// short string and the codec would refuse an integer here
			"STATUS_CODE":   strconv.Itoa(answer.StatusCode),
			"REASON_PHRASE": reason,
		},
		"HEADER_FIELDS": headers,
		"MESSAGE_BODY":  body,
	}
}
