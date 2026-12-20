package api

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestRFBViewOnlyFilter(t *testing.T) {
	var f rfbViewOnlyFilter

	// Handshake: version (12B) + security type None (1B) + ClientInit shared=1 (1B).
	handshake := append([]byte("RFB 003.008\n"), 1, 1)
	// Feed byte-by-byte to exercise fragmentation handling.
	var gotHandshake []byte
	for _, b := range handshake {
		out, err := f.Feed([]byte{b})
		if err != nil {
			t.Fatalf("handshake feed failed: %v", err)
		}
		gotHandshake = append(gotHandshake, out...)
	}
	if !bytes.Equal(gotHandshake, handshake) {
		t.Fatalf("handshake mismatch: got %x want %x", gotHandshake, handshake)
	}

	// Build allowed messages: SetPixelFormat (20B), SetEncodings (4 + 8 = 12B), FramebufferUpdateRequest (10B).
	setPF := make([]byte, 20)
	setPF[0] = 0
	setEnc := make([]byte, 12)
	setEnc[0] = 2
	binary.BigEndian.PutUint16(setEnc[2:4], 2)
	fbReq := make([]byte, 10)
	fbReq[0] = 3

	// Build blocked messages: KeyEvent (8B), PointerEvent (6B), ClientCutText (8 + 5 = 13B), SetDesktopSize (8 + 16 = 24B).
	keyEv := make([]byte, 8)
	keyEv[0] = 4
	keyEv[1] = 1
	binary.BigEndian.PutUint32(keyEv[4:8], 'A')

	ptrEv := make([]byte, 6)
	ptrEv[0] = 5
	ptrEv[1] = 1

	// Extended Mouse Buttons PointerEvent (bit 7 set -> 7 bytes).
	extPtrEv := []byte{5, 0x81, 0, 10, 0, 20, 0x02}

	cutText := make([]byte, 13)
	cutText[0] = 6
	binary.BigEndian.PutUint32(cutText[4:8], 5)
	copy(cutText[8:], "hello")

	// Extended Clipboard caps (negative signed int32 length = -8 -> 8 payload bytes, sent by noVNC on TigerVNC).
	extCut := make([]byte, 16)
	extCut[0] = 6
	neg8 := int32(-8)
	binary.BigEndian.PutUint32(extCut[4:8], uint32(neg8))

	resize := make([]byte, 24)
	resize[0] = 251
	resize[6] = 1

	// Coalesce allowed and blocked messages together.
	var stream []byte
	stream = append(stream, setPF...)
	stream = append(stream, keyEv...)
	stream = append(stream, extPtrEv...)
	stream = append(stream, setEnc...)
	stream = append(stream, ptrEv...)
	stream = append(stream, cutText...)
	stream = append(stream, extCut...)
	stream = append(stream, resize...)
	stream = append(stream, fbReq...)

	out, err := f.Feed(stream)
	if err != nil {
		t.Fatalf("Feed coalesced stream failed: %v", err)
	}
	var want []byte
	want = append(want, setPF...)
	want = append(want, setEnc...)
	want = append(want, fbReq...)
	if !bytes.Equal(out, want) {
		t.Fatalf("filtered output mismatch: got %d bytes (%x), want %d bytes (%x)", len(out), out, len(want), want)
	}

	// Unknown client message type must fail cleanly so alignment is never silently lost.
	if _, err := f.Feed([]byte{99, 0, 0}); err == nil {
		t.Fatalf("expected error on unknown RFB message type")
	}
}

// TestRFBViewOnlyFilterRejectsVersionDowngrade verifies TON-256: any client protocol version other
// than exact "RFB 003.008\n" (including RFB 3.3, RFB 3.7, and arbitrary bytes) is rejected before
// forwarding any bytes upstream so framing can never desynchronize against TigerVNC.
func TestRFBViewOnlyFilterRejectsVersionDowngrade(t *testing.T) {
	// Construct a classic RFB 3.3 smuggling payload:
	//   "RFB 003.003\n" + ClientInit(1) + FramebufferUpdateRequest(0x03) whose body starts with
	//   SetEncodings(0x02) carrying smuggled KeyEvent(0x04) + PointerEvent(0x05) + ClientCutText(0x06).
	smuggled := append([]byte("RFB 003.003\n"), 0x01, 0x03, 0x02, 0x00, 0x00, 0x06,
		0x04, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 'A', // KeyEvent
		0x05, 0x01, 0x00, 0x10, 0x00, 0x20, // PointerEvent
		0x06, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x02, 'h', 'i', // ClientCutText
	)

	cases := []struct {
		name  string
		input []byte
	}{
		{"rfb_3_3_smuggle", smuggled},
		{"rfb_3_3_only", []byte("RFB 003.003\n")},
		{"rfb_3_7", []byte("RFB 003.007\n")},
		{"rfb_3_8_cr", []byte("RFB 003.008\r")},
		{"rfb_4_0", []byte("RFB 004.000\n")},
		{"garbage_12b", []byte("HELLO WORLD!")},
	}

	for _, tc := range cases {
		t.Run(tc.name+"_single_chunk", func(t *testing.T) {
			var f rfbViewOnlyFilter
			out, err := f.Feed(tc.input)
			if err == nil {
				t.Fatalf("expected error for version %q, got nil (out=%x)", tc.input[:12], out)
			}
			if len(out) != 0 {
				t.Fatalf("rejected version must forward 0 bytes, got %x", out)
			}
		})
		t.Run(tc.name+"_byte_by_byte", func(t *testing.T) {
			var f rfbViewOnlyFilter
			var gotErr error
			var totalOut []byte
			for _, b := range tc.input {
				out, err := f.Feed([]byte{b})
				totalOut = append(totalOut, out...)
				if err != nil {
					gotErr = err
					break
				}
			}
			if gotErr == nil {
				t.Fatalf("expected error feeding %q byte-by-byte, got nil", tc.name)
			}
			if len(totalOut) != 0 {
				t.Fatalf("rejected fragmented version must forward 0 bytes, got %x", totalOut)
			}
		})
	}
}

// TestRFBViewOnlyFilterForcesClientInitSharedFlag verifies TON-256: a read-only viewer sending
// ClientInit shared-flag=0 (exclusive) has it rewritten to 1 (shared) so it cannot disconnect
// other active viewers or editors.
func TestRFBViewOnlyFilterForcesClientInitSharedFlag(t *testing.T) {
	for _, flag := range []byte{0x00, 0x01, 0x02, 0xff} {
		t.Run("flag_"+string(rune('0'+flag%10)), func(t *testing.T) {
			var f rfbViewOnlyFilter
			in := append([]byte("RFB 003.008\n"), 0x01, flag)
			want := append([]byte("RFB 003.008\n"), 0x01, 0x01)

			out, err := f.Feed(in)
			if err != nil {
				t.Fatalf("Feed failed: %v", err)
			}
			if !bytes.Equal(out, want) {
				t.Fatalf("ClientInit shared-flag not forced to 1: got %x want %x", out, want)
			}

			// Verify fragmented byte-by-byte behaves identically and stays aligned for subsequent messages.
			var f2 rfbViewOnlyFilter
			var fragOut []byte
			for _, b := range in {
				chunk, err := f2.Feed([]byte{b})
				if err != nil {
					t.Fatalf("fragmented Feed failed: %v", err)
				}
				fragOut = append(fragOut, chunk...)
			}
			if !bytes.Equal(fragOut, want) {
				t.Fatalf("fragmented ClientInit mismatch: got %x want %x", fragOut, want)
			}
			fbReq := []byte{3, 0, 0, 0, 0, 0, 2, 0x80, 1, 0xe0}
			msgOut, err := f2.Feed(fbReq)
			if err != nil || !bytes.Equal(msgOut, fbReq) {
				t.Fatalf("post-ClientInit FramebufferUpdateRequest failed: out=%x err=%v", msgOut, err)
			}
		})
	}
}
