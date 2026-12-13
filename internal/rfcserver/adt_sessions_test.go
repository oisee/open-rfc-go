// SPDX-License-Identifier: Apache-2.0
// Assertions adapted from open-steamgate tools/protocols/rfc-server.mjs and
// test/adt-rfc-context.mjs at 7d8e0617a8e5ded4ead65da534acf1f1b2021863
// (MIT there), ported by its copyright holder under Apache-2.0.
// Modified for Go: direct cleanup deadlines and session ownership assertions.
// See docs/provenance.md.

package rfcserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"
)

type sessionRoundTripper func(*http.Request) (*http.Response, error)

func (f sessionRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLogoffDeadlineAndNoRetry(t *testing.T) {
	for _, timeout := range []time.Duration{25 * time.Millisecond, 120 * time.Second} {
		for _, failure := range []bool{false, true} {
			jar, _ := cookiejar.New(nil)
			calls, logs := 0, 0
			client := &http.Client{Jar: jar, Transport: sessionRoundTripper(func(r *http.Request) (*http.Response, error) {
				calls++
				deadline, ok := r.Context().Deadline()
				want := timeout
				if want > 5*time.Second {
					want = 5 * time.Second
				}
				if !ok || time.Until(deadline) > want || time.Until(deadline) < want-time.Second {
					t.Errorf("cleanup deadline = %v, want %v", time.Until(deadline), want)
				}
				if r.URL.Path != "/sap/public/bc/icf/logoff" || r.Method != "GET" {
					t.Error("wrong logoff target")
				}
				if r.Header.Get("Cookie") != "ctx=private" {
					t.Error("missing logoff cookie")
				}
				if failure {
					return nil, context.DeadlineExceeded
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
			})}
			session := NewADTSession(client, 0)
			base, _ := url.Parse("http://backend")
			session.client.Jar.SetCookies(base, []*http.Cookie{{Name: "ctx", Value: "private", Path: "/sap/bc/adt"}})
			session.csrf.set("private-token")
			session.End(Backend{URL: base.String()}, timeout, func(f string, a ...any) { logs++ })
			session.End(Backend{URL: base.String()}, timeout, nil)
			if calls != 1 || logs != 1 || session.csrf.get() != "" {
				t.Fatalf("calls=%d logs=%d token=%q", calls, logs, session.csrf.get())
			}
		}
	}
	// With no cookies, disconnect does no HTTP work.
	jar, _ := cookiejar.New(nil)
	empty := NewADTSession(&http.Client{Jar: jar, Transport: sessionRoundTripper(func(*http.Request) (*http.Response, error) {
		t.Error("empty session logged off")
		return nil, errors.New("unexpected")
	})}, 0)
	empty.End(Backend{URL: "http://backend"}, time.Second, nil)
}

func TestEditingHandleShapeOwnershipAndDisconnect(t *testing.T) {
	sessions := NewADTSessions(ADTSessionLimits{})
	owner, other := NewADTSession(&http.Client{}, 0), NewADTSession(&http.Client{}, 0)
	identity := principalOf(LogonIdentity{User: "DEVELOPER", Client: "001"}, true)
	target, _ := url.Parse("http://backend/object?_action=LOCK")
	decoded := map[string]any{"REQUEST_LINE": map[string]any{"METHOD": "POST"}}
	for _, handle := range []string{strings.Repeat("a", 39), strings.Repeat("g", 40), strings.Repeat("a", 41)} {
		sessions.record(owner, nil, identity, target, decoded, []byte("<LOCK_HANDLE>"+handle+"</LOCK_HANDLE>"), nil)
	}
	if len(sessions.handles) != 0 {
		t.Fatal("invalid handle admitted")
	}
	handle := strings.Repeat("aB", 20)
	body := []byte("<LOCK_HANDLE>" + handle + "</LOCK_HANDLE>")
	sessions.record(owner, nil, identity, target, decoded, body, nil)
	for i := range body {
		body[i] = 0
	}
	selected, _ := sessions.selectSession(other, handle, identity)
	if selected != owner {
		t.Fatal("handle did not retain owned bytes")
	}
	sessions.Disconnect(owner)
	sessions.record(owner, nil, identity, target, decoded, []byte("<LOCK_HANDLE>"+handle+"</LOCK_HANDLE>"), nil)
	selected, _ = sessions.selectSession(other, handle, identity)
	if selected != other || len(sessions.handles) != 0 {
		t.Fatal("closed owner retained or reacquired a handle")
	}
}

func TestEditingHandleRequiresAuthenticatedSamePrincipal(t *testing.T) {
	sessions := NewADTSessions(ADTSessionLimits{})
	owner, other := NewADTSession(&http.Client{}, 0), NewADTSession(&http.Client{}, 0)
	target, _ := url.Parse("http://backend/object?_action=LOCK")
	decoded := map[string]any{"REQUEST_LINE": map[string]any{"METHOD": "POST"}}
	handle := strings.Repeat("ab", 20)
	body := []byte("<LOCK_HANDLE>" + handle + "</LOCK_HANDLE>")
	developer := LogonIdentity{User: "DEVELOPER", Client: "001"}
	// A claimed identity is never recorded, so nothing can adopt it.
	sessions.record(owner, nil, principalOf(developer, false), target, decoded, body, nil)
	if len(sessions.handles) != 0 {
		t.Fatal("unauthenticated lock recorded")
	}
	sessions.record(owner, nil, principalOf(developer, true), target, decoded, body, nil)
	for _, who := range []adtPrincipal{
		principalOf(developer, false),
		principalOf(LogonIdentity{User: "OTHERUSER", Client: "001"}, true),
		principalOf(LogonIdentity{User: "DEVELOPER", Client: "002"}, true),
	} {
		selected, _ := sessions.selectSession(other, handle, who)
		selected.pending.Done()
		if selected != other {
			t.Fatalf("%+v adopted the owner's session", who)
		}
	}
	selected, _ := sessions.selectSession(other, handle, principalOf(developer, true))
	selected.pending.Done()
	if selected != owner {
		t.Fatal("authenticated principal did not adopt")
	}
	// Adoption also checks the caller, not only what record admitted.
	sessions.handles[handle] = editingOwner{owner, principalOf(developer, false)}
	selected, _ = sessions.selectSession(other, handle, principalOf(developer, false))
	selected.pending.Done()
	if selected != other {
		t.Fatal("unauthenticated caller adopted an unauthenticated entry")
	}
}

func TestLockReservations(t *testing.T) {
	target, _ := url.Parse("http://backend/object?_action=LOCK")
	decoded := map[string]any{"REQUEST_LINE": map[string]any{"METHOD": "POST"}}
	who := principalOf(LogonIdentity{User: "DEVELOPER", Client: "001"}, true)
	lockBody := func(n int) []byte { return []byte(fmt.Sprintf("<LOCK_HANDLE>%040x</LOCK_HANDLE>", n)) }

	// In-flight reservations count against both caps.
	sessions := NewADTSessions(ADTSessionLimits{MaxSessionLocks: 1, MaxListenerLocks: 2})
	one, two, three := NewADTSession(&http.Client{}, 0), NewADTSession(&http.Client{}, 0), NewADTSession(&http.Client{}, 0)
	r1, err := sessions.reserveLock(one)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.reserveLock(one); !errors.Is(err, ErrADTSessionLimit) {
		t.Fatalf("second in-flight LOCK on one session: %v", err)
	}
	r2, err := sessions.reserveLock(two)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.reserveLock(three); !errors.Is(err, ErrADTSessionLimit) {
		t.Fatalf("in-flight LOCKs past the listener cap: %v", err)
	}
	r1.release()
	r1.release()
	r2.release()
	if sessions.reservedTotal != 0 || len(sessions.reserved) != 0 {
		t.Fatal("release leaked a reservation")
	}

	// Recording a handle settles its reservation at once, so the slot is
	// counted once, as the handle.
	sessions = NewADTSessions(ADTSessionLimits{MaxSessionLocks: 2})
	r, err := sessions.reserveLock(one)
	if err != nil {
		t.Fatal(err)
	}
	sessions.record(one, nil, who, target, decoded, lockBody(1), r)
	if _, err := sessions.reserveLock(one); err != nil {
		t.Fatalf("recorded reservation still counted: %v", err)
	}
	r.release()
	if sessions.reservedTotal != 1 {
		t.Fatalf("reservedTotal = %d after a settled reservation was released again", sessions.reservedTotal)
	}
}
