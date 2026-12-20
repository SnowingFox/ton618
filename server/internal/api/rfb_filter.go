package api

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// rfbViewOnlyFilter enforces view-only access server-side on the browser -> VNC WebSocket byte
// stream for read-only thread viewers (!canEdit). It passes the RFB 3.8 handshake and view-only
// client messages (SetPixelFormat, SetEncodings, FramebufferUpdateRequest, Fence,
// EnableContinuousUpdates) verbatim while dropping input/mutation messages (KeyEvent, PointerEvent,
// ClientCutText, SetDesktopSize, QEMU extended input).
//
// An unknown or oversized client message returns an error so the proxy closes the socket instead
// of losing RFB framing alignment.
type rfbViewOnlyFilter struct {
	stage int // 0=version(12B), 1=securityType(1B), 2=clientInit(1B), 3=messages
	buf   []byte
}

const (
	rfbStageVersion = iota
	rfbStageSecurityType
	rfbStageClientInit
	rfbStageMessages

	maxRFBFilterBuffer = 2 << 20 // 2 MiB cap for ClientCutText / SetEncodings payloads
)

var rfbVersion38 = []byte("RFB 003.008\n")

// Feed appends raw client bytes from one WebSocket message and returns the filtered bytes to
// forward upstream (which may be empty if the entire frame was dropped input or an incomplete
// fragmented message waiting for its remainder).
func (f *rfbViewOnlyFilter) Feed(chunk []byte) ([]byte, error) {
	if len(chunk) == 0 {
		return nil, nil
	}
	if len(f.buf)+len(chunk) > maxRFBFilterBuffer {
		return nil, errors.New("rfb: client message exceeds buffer limit")
	}
	f.buf = append(f.buf, chunk...)
	var out []byte

	for len(f.buf) > 0 {
		switch f.stage {
		case rfbStageVersion:
			// Enforce exact RFB 3.8 so a view-only client cannot downgrade to RFB 3.3/3.7 and
			// desynchronize security-handshake framing against TigerVNC (TON-256).
			checkLen := len(f.buf)
			if checkLen > len(rfbVersion38) {
				checkLen = len(rfbVersion38)
			}
			if !bytes.Equal(f.buf[:checkLen], rfbVersion38[:checkLen]) {
				return nil, errors.New("rfb: only RFB 003.008 is permitted in view-only mode")
			}
			if len(f.buf) < len(rfbVersion38) {
				return out, nil
			}
			out = append(out, rfbVersion38...)
			f.buf = f.buf[len(rfbVersion38):]
			f.stage = rfbStageSecurityType

		case rfbStageSecurityType:
			// SecurityType None (1) has no additional client handshake bytes before SecurityResult.
			if f.buf[0] != 1 {
				return nil, fmt.Errorf("rfb: unsupported view-only security type %d", f.buf[0])
			}
			out = append(out, f.buf[:1]...)
			f.buf = f.buf[1:]
			f.stage = rfbStageClientInit

		case rfbStageClientInit:
			// Force shared-flag=1 so a read-only viewer cannot disconnect other sessions (TON-256).
			out = append(out, 1)
			f.buf = f.buf[1:]
			f.stage = rfbStageMessages

		case rfbStageMessages:
			msgLen, allow, needMore, err := parseRFBClientMessage(f.buf)
			if err != nil {
				return nil, err
			}
			if needMore {
				return out, nil
			}
			if allow {
				out = append(out, f.buf[:msgLen]...)
			}
			f.buf = f.buf[msgLen:]
		}
	}
	return out, nil
}

// parseRFBClientMessage determines the exact length of the next RFB client-to-server message at
// buf[0] and whether a view-only viewer is permitted to send it.
func parseRFBClientMessage(buf []byte) (msgLen int, allow bool, needMore bool, err error) {
	if len(buf) == 0 {
		return 0, false, true, nil
	}
	switch buf[0] {
	case 0: // SetPixelFormat (20 bytes)
		if len(buf) < 20 {
			return 0, false, true, nil
		}
		return 20, true, false, nil

	case 2: // SetEncodings (4 + 4*numEncodings)
		if len(buf) < 4 {
			return 0, false, true, nil
		}
		n := int(binary.BigEndian.Uint16(buf[2:4]))
		total := 4 + n*4
		if total > maxRFBFilterBuffer {
			return 0, false, false, errors.New("rfb: SetEncodings too large")
		}
		if len(buf) < total {
			return 0, false, true, nil
		}
		return total, true, false, nil

	case 3: // FramebufferUpdateRequest (10 bytes)
		if len(buf) < 10 {
			return 0, false, true, nil
		}
		return 10, true, false, nil

	case 4: // KeyEvent (8 bytes) — blocked in view-only mode
		if len(buf) < 8 {
			return 0, false, true, nil
		}
		return 8, false, false, nil

	case 5: // PointerEvent (6 bytes, or 7 bytes when bit 7 of buttonMask signals Extended Mouse Buttons) — blocked in view-only mode
		if len(buf) < 6 {
			return 0, false, true, nil
		}
		total := 6
		if buf[1]&0x80 != 0 {
			total = 7
		}
		if len(buf) < total {
			return 0, false, true, nil
		}
		return total, false, false, nil

	case 6: // ClientCutText (8 + length; negative int32 length = RFB Extended Clipboard payload) — blocked in view-only mode
		if len(buf) < 8 {
			return 0, false, true, nil
		}
		signed := int32(binary.BigEndian.Uint32(buf[4:8]))
		var n int64
		if signed < 0 {
			n = -int64(signed)
		} else {
			n = int64(signed)
		}
		if n > maxRFBFilterBuffer-8 {
			return 0, false, false, errors.New("rfb: ClientCutText too large")
		}
		total := 8 + int(n)
		if len(buf) < total {
			return 0, false, true, nil
		}
		return total, false, false, nil

	case 150: // EnableContinuousUpdates (10 bytes) — allowed view optimization
		if len(buf) < 10 {
			return 0, false, true, nil
		}
		return 10, true, false, nil

	case 248: // Fence (9 + length) — allowed sync/keepalive
		if len(buf) < 9 {
			return 0, false, true, nil
		}
		total := 9 + int(buf[8])
		if len(buf) < total {
			return 0, false, true, nil
		}
		return total, true, false, nil

	case 251: // SetDesktopSize (8 + 16*numScreens) — blocked in view-only mode
		if len(buf) < 8 {
			return 0, false, true, nil
		}
		screens := int(buf[6])
		total := 8 + screens*16
		if len(buf) < total {
			return 0, false, true, nil
		}
		return total, false, false, nil

	case 255: // QEMU client message (sub-type 0 = ExtendedKeyEvent = 12 bytes) — blocked in view-only mode
		if len(buf) < 2 {
			return 0, false, true, nil
		}
		if buf[1] == 0 {
			if len(buf) < 12 {
				return 0, false, true, nil
			}
			return 12, false, false, nil
		}
		return 0, false, false, fmt.Errorf("rfb: unsupported QEMU sub-message %d in view-only mode", buf[1])

	default:
		return 0, false, false, fmt.Errorf("rfb: unsupported client message type %d in view-only mode", buf[0])
	}
}
