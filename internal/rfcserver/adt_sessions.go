// SPDX-License-Identifier: Apache-2.0
// Adapted from open-steamgate tools/protocols/rfc-server.mjs at
// 7d8e0617a8e5ded4ead65da534acf1f1b2021863 (MIT there), ported by its
// copyright holder and contributed here under Apache-2.0.
// Modified for Go: mutex-serialized HTTP sessions and explicit close cleanup.
// See docs/provenance.md.

package rfcserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ADTSession owns the HTTP state of one RFC socket. Requests arriving through
// other sockets may borrow it only through a known lock of the same
// authenticated principal.
type ADTSession struct {
	mu      sync.Mutex
	pending sync.WaitGroup
	client  *http.Client
	csrf    csrfState
	closed  atomic.Bool
}

// ErrADTSessionLimit reports a refused request that would have taken a session
// past one of its bounds. Nothing already held is evicted to make room.
var ErrADTSessionLimit = errors.New("rfcserver: ADT session limit reached")

// Defaults for ADTSessionLimits' zero values. OSG has no such bounds; these sit
// well above what one Eclipse holds.
const (
	DefaultMaxSessionLocks  = 256
	DefaultMaxListenerLocks = 4096
	DefaultMaxCookieNames   = 64
)

// ADTSessionLimits bounds the bookkeeping kept for ADT sessions. Zero selects
// the default.
type ADTSessionLimits struct {
	// MaxSessionLocks bounds the lock handles one session holds.
	MaxSessionLocks int
	// MaxListenerLocks bounds the lock handles all sessions of a listener hold.
	MaxListenerLocks int
	// MaxCookieNames bounds the distinct backend cookie names one session keeps.
	MaxCookieNames int
}

func orDefault(n, fallback int) int {
	if n == 0 {
		return fallback
	}
	return n
}

// NewADTSession wraps client's jar so that logoff can present every cookie the
// backend set; maxCookieNames bounds them (zero means DefaultMaxCookieNames).
func NewADTSession(client *http.Client, maxCookieNames int) *ADTSession {
	if client.Jar != nil {
		client.Jar = &logoffJar{CookieJar: client.Jar, pairs: make(map[string]string), max: orDefault(maxCookieNames, DefaultMaxCookieNames)}
	}
	return &ADTSession{client: client}
}

// OSG's logoff sends every cookie pair it has seen, including cookies scoped
// to an ADT path which a normal HTTP jar would omit from the logoff path.
// Names past max are neither stored nor remembered; refused counts them so the
// request that brought them can be failed.
type logoffJar struct {
	http.CookieJar
	mu      sync.Mutex
	pairs   map[string]string
	max     int
	refused int
}

func (j *logoffJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.mu.Lock()
	admitted := make([]*http.Cookie, 0, len(cookies))
	for _, cookie := range cookies {
		if _, known := j.pairs[cookie.Name]; !known && len(j.pairs) >= j.max {
			j.refused++
			continue
		}
		j.pairs[cookie.Name] = cookie.Value
		admitted = append(admitted, cookie)
	}
	j.mu.Unlock()
	j.CookieJar.SetCookies(u, admitted)
}

// resetCookieRefusals starts an exchange with no refusals left over from one
// that failed before checkCookies ran. The caller holds s.mu.
func (s *ADTSession) resetCookieRefusals() {
	if jar, ok := s.client.Jar.(*logoffJar); ok {
		jar.takeRefused()
	}
}

func (j *logoffJar) takeRefused() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := j.refused
	j.refused = 0
	return n
}

// checkCookies fails the exchange that just ran if the backend tried to set
// cookie names past the session's bound. The caller holds s.mu.
func (s *ADTSession) checkCookies() error {
	jar, ok := s.client.Jar.(*logoffJar)
	if !ok {
		return nil
	}
	if n := jar.takeRefused(); n > 0 {
		return fmt.Errorf("%w: the backend set %d cookie name(s) beyond the limit of %d per session", ErrADTSessionLimit, n, jar.max)
	}
	return nil
}
func (j *logoffJar) header() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	names := make([]string, 0, len(j.pairs))
	for name := range j.pairs {
		names = append(names, name)
	}
	sort.Strings(names)
	pairs := make([]string, 0, len(names))
	for _, name := range names {
		pairs = append(pairs, name+"="+j.pairs[name])
	}
	return strings.Join(pairs, "; ")
}

// adtPrincipal names who holds an editing context. Only an authenticated
// principal is ever recorded or matched: a demo logon merely claims a user and
// client, and a classic demo logon names nobody, so neither may reach another
// socket's cookie jar and CSRF token through a lock handle.
type adtPrincipal struct {
	client, user  string
	authenticated bool
}
type editingOwner struct {
	session   *ADTSession
	principal adtPrincipal
}

// ADTSessions is scoped to one listener, matching one JS server instance.
// Its lock protects bookkeeping only; backend I/O holds the session lock.
type ADTSessions struct {
	mu      sync.Mutex
	handles map[string]editingOwner
	// LOCK requests in flight, counted against the caps until record or
	// release settles them.
	reserved      map[*ADTSession]int
	reservedTotal int
	maxSession    int
	maxListener   int
}

// NewADTSessions starts the bookkeeping for one listener.
func NewADTSessions(limits ADTSessionLimits) *ADTSessions {
	return &ADTSessions{
		handles:     make(map[string]editingOwner),
		reserved:    make(map[*ADTSession]int),
		maxSession:  orDefault(limits.MaxSessionLocks, DefaultMaxSessionLocks),
		maxListener: orDefault(limits.MaxListenerLocks, DefaultMaxListenerLocks),
	}
}

// lockReservation holds one slot for a LOCK until its answer is recorded or
// the request fails.
type lockReservation struct {
	sessions *ADTSessions
	session  *ADTSession
	held     bool
}

// reserveLock refuses a LOCK that could leave session or the listener holding
// more handles than allowed. It runs before the backend sees the request, so
// a refused LOCK takes no backend lock.
func (s *ADTSessions) reserveLock(session *ADTSession) (*lockReservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.reserved[session]
	for _, owner := range s.handles {
		if owner.session == session {
			held++
		}
	}
	if held >= s.maxSession {
		return nil, fmt.Errorf("%w: this connection holds %d lock handles", ErrADTSessionLimit, s.maxSession)
	}
	if len(s.handles)+s.reservedTotal >= s.maxListener {
		return nil, fmt.Errorf("%w: this listener holds %d lock handles", ErrADTSessionLimit, s.maxListener)
	}
	s.reserved[session]++
	s.reservedTotal++
	return &lockReservation{s, session, true}, nil
}

func (r *lockReservation) releaseLocked() {
	if r == nil || !r.held {
		return
	}
	r.held = false
	r.sessions.reservedTotal--
	if r.sessions.reserved[r.session]--; r.sessions.reserved[r.session] == 0 {
		delete(r.sessions.reserved, r.session)
	}
}

func (r *lockReservation) release() {
	if r == nil {
		return
	}
	r.sessions.mu.Lock()
	defer r.sessions.mu.Unlock()
	r.releaseLocked()
}

func principalOf(identity LogonIdentity, authenticated bool) adtPrincipal {
	return adtPrincipal{identity.Client, identity.User, authenticated}
}

func (s *ADTSessions) selectSession(own *ADTSession, handle string, principal adtPrincipal) (*ADTSession, *ADTSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	owner, ok := s.handles[handle]
	if ok && principal.authenticated && owner.principal == principal && !owner.session.closed.Load() {
		owner.session.pending.Add(1)
		return owner.session, owner.session
	}
	// OSG retains the lookup for UNLOCK bookkeeping even when adoption fails.
	own.pending.Add(1)
	return own, owner.session
}

var editingHandle = regexp.MustCompile(`<LOCK_HANDLE>([a-fA-F0-9]{40})</LOCK_HANDLE>`)

func requestMethod(decoded any) string {
	fields, _ := decoded.(map[string]any)
	line, _ := fields["REQUEST_LINE"].(map[string]any)
	method, _ := line["METHOD"].(string)
	return method
}

func isLockRequest(decoded any, target *url.URL) bool {
	return requestMethod(decoded) == http.MethodPost && target.Query().Get("_action") == "LOCK"
}

// record settles reservation, if any, in the same critical section that
// stores the handle it was held for.
func (s *ADTSessions) record(session, owner *ADTSession, principal adtPrincipal, target *url.URL, decoded any, body []byte, reservation *lockReservation) {
	method := requestMethod(decoded)
	s.mu.Lock()
	defer s.mu.Unlock()
	defer reservation.releaseLocked()
	query := target.Query()
	if method == http.MethodPost && query.Get("_action") == "LOCK" && principal.authenticated && !session.closed.Load() {
		if match := editingHandle.FindSubmatch(body); match != nil {
			s.handles[string(match[1])] = editingOwner{session, principal}
		}
	}
	if method == http.MethodPost && query.Get("_action") == "UNLOCK" && owner == session {
		delete(s.handles, query.Get("lockHandle"))
	}
	if target.Path == "/sap/public/bc/icf/logoff" {
		s.forgetLocked(session)
	}
}

func (s *ADTSessions) forgetLocked(session *ADTSession) {
	for handle, owner := range s.handles {
		if owner.session == session {
			delete(s.handles, handle)
		}
	}
}

// Disconnect immediately prevents new lock adoption. Cleanup waits for an
// in-flight request before logging off, since that request may issue cookies.
func (s *ADTSessions) Disconnect(session *ADTSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session.closed.Store(true)
	s.forgetLocked(session)
}

// End sends one best-effort logoff only for a cookie-bearing session. The
// independent deadline survives the RFC socket closing and is capped at 5 s.
func (s *ADTSession) End(backend Backend, timeout time.Duration, logf func(string, ...any)) {
	s.pending.Wait()
	s.mu.Lock()
	var status int
	var unavailable bool
	defer func() {
		s.mu.Unlock()
		if logf != nil && (status != 0 || unavailable) {
			if unavailable {
				logf("backend-logoff: unavailable")
			} else {
				logf("backend-logoff: %d", status)
			}
		}
	}()
	defer s.client.CloseIdleConnections()
	if s.client.Jar == nil {
		return
	}
	base, err := backend.origin()
	if err != nil {
		return
	}
	target := base.ResolveReference(&url.URL{Path: "/sap/public/bc/icf/logoff"})
	// Keep the Go bridge's configured subtree boundary for bridge-owned traffic.
	if err := admitBackendURL(base, target); err != nil {
		return
	}
	cookies := s.client.Jar.(*logoffJar).header()
	if cookies == "" {
		return
	}
	if timeout > 5*time.Second {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return
	}
	backend.apply(request)
	request.Header.Set("Cookie", cookies)
	client := *s.client
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	answer, err := client.Do(request)
	if err == nil {
		_, err = io.Copy(io.Discard, io.LimitReader(answer.Body, 8<<20+1))
		answer.Body.Close()
	}
	if err != nil {
		unavailable = true
	} else {
		status = answer.StatusCode
	}
	s.csrf.set("")
	// No request may use this session again, and dropping the jar also releases
	// cookies with paths other than the logoff path.
	s.client.Jar = nil
}
