// SPDX-License-Identifier: Apache-2.0
//
// Original work: a reply an old gateway (kernel 722, SAP_BASIS 700) delivers on
// demand, one fragment per client F_RECEIVE, versus a newer gateway that
// streams its fragments unprompted. Record shapes follow live captures from
// 2026-12-12; identities and payload are synthetic.

package client

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"github.com/oisee/open-rfc-go/internal/appc"
)

// orderedTransport replays replies and logs, in order, what was received and
// what was sent, so a test can assert that each pull follows its fragment.
type orderedTransport struct {
	replies    [][]byte
	sent       [][]byte
	log        []string
	failSendAt int // 1-based index of a Send that fails; 0 = never
}

func (m *orderedTransport) Send(payload []byte) error {
	if m.failSendAt != 0 && len(m.sent)+1 == m.failSendAt {
		return errorString("mock send failure")
	}
	m.sent = append(m.sent, append([]byte(nil), payload...))
	m.log = append(m.log, fmt.Sprintf("send %#02x", payload[1]))
	return nil
}

func (m *orderedTransport) Receive(ctx context.Context) ([]byte, error) {
	if len(m.replies) == 0 {
		return nil, ErrClosedForTest
	}
	r := m.replies[0]
	m.replies = m.replies[1:]
	m.log = append(m.log, fmt.Sprintf("recv %#02x", r[1]))
	return r, nil
}

func (m *orderedTransport) Close() error { return nil }

// incomingFragment is incomingDataRecord with an explicit function code,
// header timeout (bytes 17..20) and info4 (byte 21).
func incomingFragment(conversationID []byte, connIndex uint16, fc appc.Function, vector byte, timeout int32, info4 byte, data []byte) []byte {
	record := incomingDataRecord(conversationID, connIndex, vector, data)
	record[1] = byte(fc)
	binary.BigEndian.PutUint32(record[17:], uint32(timeout))
	record[21] = info4
	return record
}

// splitLogonReply returns a logon-success reply as three fragments: an opening
// F_SAP_SEND, one F_RECEIVE continuation, and a final F_RECEIVE. Non-final
// fragments carry timeout -1 on both observed kernels; info4 says whether the
// gateway streams (753) or waits to be pulled (722).
func splitLogonReply(t *testing.T, convID []byte, connIndex uint16, info4 byte) [][]byte {
	t.Helper()
	data := logonSuccessCPIC(t)
	a, b := len(data)/3, 2*len(data)/3
	return [][]byte{
		incomingFragment(convID, connIndex, appc.FuncSapSend, 0x08, -1, info4, data[:a]),
		incomingFragment(convID, connIndex, appc.FuncReceive, 0x00, -1, info4, data[a:b]),
		incomingFragment(convID, connIndex, appc.FuncReceive, appc.VectorEndOfMessage|0x08, 500, info4, data[b:]),
	}
}

func TestSessionPullsFragmentsFromOldGateway(t *testing.T) {
	convID := []byte("CONV0001")
	connIndex := uint16(7)
	replies := append(handshakeReplies(t, convID, connIndex), splitLogonReply(t, convID, connIndex, 0x00)...)
	mock := &orderedTransport{replies: replies}
	ctx := context.Background()
	sess, err := Open(ctx, SessionOptions{Host: "mock", Port: 3200, ApplicationServerService: "sapdp00", Transport: mock})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := sess.LogonAndPing(ctx, LogonOptions{Client: "001", User: "TESTER", Password: "secret"}); err != nil {
		t.Fatalf("logon over a pulled reply: %v", err)
	}
	// 4 handshake records + the logon request + one F_RECEIVE per pulled fragment.
	if len(mock.sent) != 7 {
		t.Fatalf("sent %d records, want 7 (two pulls)", len(mock.sent))
	}
	want, err := appc.EncodeReceiveRequest(convID, connIndex)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{5, 6} {
		if !bytes.Equal(mock.sent[i], want) {
			t.Fatalf("record %d = %x, want receive request %x", i, mock.sent[i], want)
		}
	}
	// Each pull directly follows the fragment it asks to continue, and nothing
	// is sent after the final fragment.
	tail := mock.log[len(mock.log)-6:]
	wantTail := []string{"send 0xcb", "recv 0xcb", "send 0x09", "recv 0x09", "send 0x09", "recv 0x09"}
	for i := range wantTail {
		if tail[i] != wantTail[i] {
			t.Fatalf("event order %v, want %v", tail, wantTail)
		}
	}
}

func openForPullTest(t *testing.T, mock *orderedTransport) *Session {
	t.Helper()
	sess, err := Open(context.Background(), SessionOptions{Host: "mock", Port: 3200, ApplicationServerService: "sapdp00", Transport: mock})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return sess
}

func TestSessionRefusesFragmentsThatDisagreeOnFlowControl(t *testing.T) {
	convID := []byte("CONV0003")
	connIndex := uint16(4)
	data := logonSuccessCPIC(t)
	a, b := len(data)/3, 2*len(data)/3
	replies := append(handshakeReplies(t, convID, connIndex),
		incomingFragment(convID, connIndex, appc.FuncSapSend, 0x08, -1, 0x00, data[:a]),                 // pulled
		incomingFragment(convID, connIndex, appc.FuncReceive, 0x00, -1, appc.Info4Streaming, data[a:b]), // streamed
		incomingFragment(convID, connIndex, appc.FuncReceive, appc.VectorEndOfMessage|0x08, 500, 0x00, data[b:]),
	)
	mock := &orderedTransport{replies: replies}
	sess := openForPullTest(t, mock)
	err := sess.LogonAndPing(context.Background(), LogonOptions{Client: "001", User: "TESTER", Password: "secret"})
	if err == nil || !strings.Contains(err.Error(), "disagree on flow control") {
		t.Fatalf("mixed flow control = %v", err)
	}
	// One pull for the opening fragment, none after the disagreeing one.
	if len(mock.sent) != 6 || !sess.closed {
		t.Fatalf("sent %d records, closed=%v; want 6 and closed", len(mock.sent), sess.closed)
	}
}

func TestSessionPullSendFailureClosesSession(t *testing.T) {
	convID := []byte("CONV0004")
	connIndex := uint16(5)
	replies := append(handshakeReplies(t, convID, connIndex), splitLogonReply(t, convID, connIndex, 0x00)...)
	mock := &orderedTransport{replies: replies, failSendAt: 6} // the first pull
	sess := openForPullTest(t, mock)
	if err := sess.LogonAndPing(context.Background(), LogonOptions{Client: "001", User: "TESTER", Password: "secret"}); err == nil {
		t.Fatal("failed pull was swallowed")
	}
	if !sess.closed {
		t.Fatal("session still open after a failed pull")
	}
}

func TestSessionNeverPullsOnServerDeallocation(t *testing.T) {
	convID := []byte("CONV0005")
	connIndex := uint16(6)
	// A single record that is non-final and marked for pulling, but carries
	// APPC return code 18: the server has ended the conversation with it.
	rec := incomingFragment(convID, connIndex, appc.FuncSapSend, 0x08, -1, 0x00, logonSuccessCPIC(t))
	binary.BigEndian.PutUint32(rec[32:], 18)
	mock := &orderedTransport{replies: append(handshakeReplies(t, convID, connIndex), rec)}
	sess := openForPullTest(t, mock)
	_ = sess.LogonAndPing(context.Background(), LogonOptions{Client: "001", User: "TESTER", Password: "secret"})
	if len(mock.sent) != 5 {
		t.Fatalf("sent %d records, want 5: nothing may follow a deallocation", len(mock.sent))
	}
	if !sess.closed {
		t.Fatal("deallocated session not reported closed")
	}
}

func TestSessionDoesNotPullStreamedFragments(t *testing.T) {
	convID := []byte("CONV0002")
	connIndex := uint16(9)
	// Kernel 753 streams continuations unprompted (info4 streaming bit) although
	// its non-final fragments also carry timeout -1: the client must stay
	// silent, or the gateway deallocates the conversation after the reply.
	replies := append(handshakeReplies(t, convID, connIndex), splitLogonReply(t, convID, connIndex, appc.Info4Streaming)...)
	mock := &orderedTransport{replies: replies}
	ctx := context.Background()
	sess, err := Open(ctx, SessionOptions{Host: "mock", Port: 3200, ApplicationServerService: "sapdp00", Transport: mock})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := sess.LogonAndPing(ctx, LogonOptions{Client: "001", User: "TESTER", Password: "secret"}); err != nil {
		t.Fatalf("logon over a streamed reply: %v", err)
	}
	if len(mock.sent) != 5 {
		t.Fatalf("sent %d records, want 5 (no pulls on a streaming gateway)", len(mock.sent))
	}
}
