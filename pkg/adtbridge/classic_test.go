// SPDX-License-Identifier: Apache-2.0

package adtbridge

import (
	"bytes"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// classicCall sends a classic SADT_REST_RFC_ENDPOINT call and returns the
// reply, which a classic caller gets in the CUT framing rather than Eclipse's.
func classicCall(t *testing.T, c net.Conn, path string) []byte {
	t.Helper()
	send(t, c, callPacket(t, "GET", path))
	reply, err := receive(c)
	if err != nil {
		t.Fatalf("classic call refused: %v", err)
	}
	return reply
}

func containsBody(reply []byte, body string) bool {
	return bytes.Contains(reply, []byte(body)) ||
		bytes.Contains(reply, []byte(base64.StdEncoding.EncodeToString([]byte(body))))
}

// Demo mode served SM59-style callers (CPIC-init, 0x06 0x03) before session
// ownership arrived, and must keep doing so beside Eclipse-profile callers.
func TestDemoServesClassicAndEclipseCallers(t *testing.T) {
	var classicHits, eclipseHits atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _, _ := r.BasicAuth()
		switch r.URL.Path {
		case "/classic":
			classicHits.Add(1)
			if user != "" {
				t.Errorf("classic caller presented as %q", user)
			}
			w.Write([]byte("classic-ok"))
		case "/eclipse":
			eclipseHits.Add(1)
			if user != "DEVELOPER" {
				t.Errorf("Eclipse caller presented as %q", user)
			}
			w.Write([]byte("eclipse-ok"))
		}
	}))
	defer backend.Close()
	addr := bridgeAddress(t, Options{Backend: Backend{URL: backend.URL}})

	classic := dialBridge(t, addr)
	for _, b := range [][]byte{make([]byte, 64), appc(3, 1444)} {
		send(t, classic, b)
		if _, err := receive(classic); err != nil {
			t.Fatalf("demo CPIC-init refused: %v", err)
		}
	}
	if reply := classicCall(t, classic, "/classic"); !containsBody(reply, "classic-ok") {
		t.Fatalf("classic reply missing body: %x", reply)
	}

	eclipse := loggedClient(t, addr, "DEVELOPER", "001")
	callBody(t, eclipse, "GET", "/eclipse", "eclipse-ok")

	// The classic socket keeps working after another socket logged on.
	if reply := classicCall(t, classic, "/classic"); !containsBody(reply, "classic-ok") {
		t.Fatalf("second classic reply missing body: %x", reply)
	}
	if classicHits.Load() != 2 || eclipseHits.Load() != 1 {
		t.Fatalf("backend hits classic=%d eclipse=%d", classicHits.Load(), eclipseHits.Load())
	}
}

// A classic logon admits one conversation; it is not a second way to log on
// an Eclipse conversation or to repeat a logon.
func TestDemoClassicLogonIsOnePerConnection(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer backend.Close()
	t.Run("eclipse-after-classic", func(t *testing.T) {
		c := session(t, Options{Backend: Backend{URL: backend.URL}})
		send(t, c, appc(3, 1444))
		if _, err := receive(c); err != nil {
			t.Fatalf("demo CPIC-init refused: %v", err)
		}
		send(t, c, data(logon(t, "anything", "probe")))
		if b, err := receive(c); err == nil {
			t.Fatalf("Eclipse logon after classic logon received %d bytes", len(b))
		}
	})
	t.Run("classic-after-classic", func(t *testing.T) {
		c := session(t, Options{Backend: Backend{URL: backend.URL}})
		send(t, c, appc(3, 1444))
		if _, err := receive(c); err != nil {
			t.Fatalf("demo CPIC-init refused: %v", err)
		}
		send(t, c, appc(3, 1444))
		if b, err := receive(c); err == nil {
			t.Fatalf("second CPIC-init received %d bytes", len(b))
		}
	})
	t.Run("classic-after-eclipse", func(t *testing.T) {
		c := session(t, Options{Backend: Backend{URL: backend.URL}})
		send(t, c, data(logon(t, "anything", "probe")))
		if _, err := receive(c); err != nil {
			t.Fatalf("demo Eclipse logon refused: %v", err)
		}
		send(t, c, appc(3, 1444))
		if b, err := receive(c); err == nil {
			t.Fatalf("CPIC-init after Eclipse logon received %d bytes", len(b))
		}
	})
}

// OSG fetches with redirect: "manual". A redirect inside the backend subtree
// therefore reaches Eclipse as the 3xx itself, and its target is not fetched.
func TestRedirectIsReturnedNotFollowed(t *testing.T) {
	var followed atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/moved":
			w.Header().Set("Location", "/target")
			w.WriteHeader(http.StatusFound)
			w.Write([]byte("moved-body"))
		case "/target":
			followed.Add(1)
			w.Write([]byte("target-body"))
		}
	}))
	defer backend.Close()
	c := session(t, Options{Backend: Backend{URL: backend.URL}})
	send(t, c, data(logon(t, "anything", "probe")))
	if _, err := receive(c); err != nil {
		t.Fatal(err)
	}
	send(t, c, callPacket(t, "GET", "/moved"))
	reply, err := receive(c)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(reply, []byte("<STATUS_CODE>302</STATUS_CODE>")) || !containsBody(reply, "moved-body") {
		t.Fatalf("redirect not returned as is: %s", reply)
	}
	if followed.Load() != 0 {
		t.Fatalf("redirect followed %d times", followed.Load())
	}
}
