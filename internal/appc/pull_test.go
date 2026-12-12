// SPDX-License-Identifier: Apache-2.0
//
// Original work: the on-demand ("pulled") reply fragments of an old gateway.
// Byte layouts are the ones observed live against kernel 722 (SAP_BASIS 700)
// on 2026-12-12; conversation IDs and indices here are synthetic.

package appc

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"
)

func TestEncodeReceiveRequestMatchesObservedPull(t *testing.T) {
	got, err := EncodeReceiveRequest([]byte("CONV0001"), 3)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"06090200ffff00000000000000000000", // version 6, F_RECEIVE, protocol 2, uid ffff
		"00000000000000000000000000000100", // timeout 0, seq 0, no SAP params, info 1, vector 0
		"0000000000000000",                 // APPC rc 0, SAP rc 0
		hex.EncodeToString([]byte("CONV0001")),
		"00006d60" + strings.Repeat("00", 24) + "ffff0003", // buffer 28000 @2, comm ffff, conn 3
	}, "")
	if hex.EncodeToString(got) != want {
		t.Fatalf("receive request\n got %x\nwant %s", got, want)
	}
	// Same operation info as the streamed-request F_RECEIVE terminator.
	term, err := encodeAsyncDataInfo(MaxApplicationDataFragmentLength, 0xffff, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[CommonHeaderLength:RecordHeaderLength], term) {
		t.Fatalf("operation info %x differs from terminator %x", got[CommonHeaderLength:RecordHeaderLength], term)
	}
}

func fragmentHeader(t *testing.T, fc Function, vector byte, timeout int32, info4 byte) Header {
	t.Helper()
	rec := make([]byte, RecordHeaderLength)
	rec[0] = ProtocolVersion
	rec[1] = byte(fc)
	rec[2] = 2
	rec[31] = vector
	binary.BigEndian.PutUint32(rec[17:], uint32(timeout))
	rec[21] = info4
	h, err := DecodeHeader(rec)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestIsPulledFragment(t *testing.T) {
	full := RecordHeaderLength + MaxApplicationDataFragmentLength
	cases := []struct {
		name    string
		fc      Function
		vector  byte
		timeout int32
		info4   byte
		length  int
		want    bool
	}{
		{"722 opening F_SAP_SEND", FuncSapSend, 0x08, -1, 0x00, full, true},
		{"722 F_RECEIVE continuation", FuncReceive, 0x00, -1, 0x00, full, true},
		{"722 final fragment", FuncReceive, 0x0c, 500, 0x00, RecordHeaderLength + 100, false},
		{"753 streamed opening (info4 streaming)", FuncSapSend, 0x08, -1, Info4Streaming, full, false},
		{"753 streamed continuation (info4 streaming)", FuncReceive, 0x00, -1, Info4Streaming, full, false},
		{"single-record reply", FuncSapSend, 0x0c, 500, 0x00, RecordHeaderLength + 100, false},
		{"non-final with timeout 0", FuncReceive, 0x00, 0, 0x00, full, false},
		{"empty record never pulled", FuncReceive, 0x00, -1, 0x00, RecordHeaderLength, false},
		{"not a data record", FuncSendData, 0x00, -1, 0x00, full, false},
	}
	for _, c := range cases {
		h := fragmentHeader(t, c.fc, c.vector, c.timeout, c.info4)
		if got := IsPulledFragment(h, c.length); got != c.want {
			t.Errorf("%s: IsPulledFragment = %v, want %v", c.name, got, c.want)
		}
	}
}
