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
