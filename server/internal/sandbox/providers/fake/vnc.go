package fake

import (
	"bufio"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// FakeVNCServer is a lightweight, spec-compliant RFB 3.8 server over WebSocket (websockify-style).
// It backs unit tests and local dev/smoke verification of the Desktop tab (TON-225) without
// requiring Docker or X11/VNC binaries on the host.
type FakeVNCServer struct {
	srv *httptest.Server

	mu            sync.Mutex
	width         int
	height        int
	desktopName   string
	menuOpen      bool
	typed         string
	clipboard     string
	keyEvents     int
	pointerEvents int
	connections   int
	resizeEvents  int
	dirtyCh       chan struct{}
	serverClipCh  chan string
}

// FakeVNCStats captures interactions observed by FakeVNCServer (for tests).
type FakeVNCStats struct {
	Connections   int
	KeyEvents     int
	PointerEvents int
	ResizeEvents  int
	Clipboard     string
	Typed         string
	MenuOpen      bool
	Width         int
	Height        int
}

// NewFakeVNCServer starts an HTTP/WebSocket server speaking RFB 3.8 on /websockify (and /).
func NewFakeVNCServer(width, height int) *FakeVNCServer {
	if width <= 0 {
		width = 1280
	}
	if height <= 0 {
		height = 800
	}
	v := &FakeVNCServer{
		width:        width,
		height:       height,
		desktopName:  "Ubuntu 24.04 · XFCE",
		menuOpen:     true,
		dirtyCh:      make(chan struct{}, 1),
		serverClipCh: make(chan string, 4),
	}
	v.srv = httptest.NewServer(http.HandlerFunc(v.ServeHTTP))
	return v
}

// URL returns the base http://127.0.0.1:<port> URL of the fake VNC server.
func (v *FakeVNCServer) URL() string { return v.srv.URL }

// Close shuts down the fake VNC server.
func (v *FakeVNCServer) Close() {
	if v.srv != nil {
		v.srv.Close()
	}
}

// Stats returns interaction counters observed since creation.
func (v *FakeVNCServer) Stats() FakeVNCStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	return FakeVNCStats{
		Connections:   v.connections,
		KeyEvents:     v.keyEvents,
		PointerEvents: v.pointerEvents,
		ResizeEvents:  v.resizeEvents,
		Clipboard:     v.clipboard,
		Typed:         v.typed,
		MenuOpen:      v.menuOpen,
		Width:         v.width,
		Height:        v.height,
	}
}

// Resize updates the virtual desktop resolution and triggers an ExtendedDesktopSize + redraw
// for connected clients.
func (v *FakeVNCServer) Resize(width, height int) (int, int) {
	w := clampVNCSize(width, 320, 3840)
	h := clampVNCSize(height, 320, 2160)
	v.mu.Lock()
	changed := v.width != w || v.height != h
	v.width = w
	v.height = h
	if changed {
		v.resizeEvents++
	}
	v.mu.Unlock()
	if changed {
		v.markDirty()
	}
	return w, h
}

func clampVNCSize(v, lo, hi int) int {
	if v < lo {
		v = lo
	} else if v > hi {
		v = hi
	}
	return v &^ 1
}

// PushClipboard sends a ServerCutText message to connected VNC clients (for clipboard sync tests).
func (v *FakeVNCServer) PushClipboard(text string) {
	v.mu.Lock()
	v.clipboard = text
	v.mu.Unlock()
	select {
	case v.serverClipCh <- text:
	default:
	}
}

func (v *FakeVNCServer) markDirty() {
	select {
	case v.dirtyCh <- struct{}{}:
	default:
	}
}

var fakeVNCUpgrader = websocket.Upgrader{
	ReadBufferSize:  64 * 1024,
	WriteBufferSize: 64 * 1024,
	Subprotocols:    []string{"binary"},
	CheckOrigin:     func(*http.Request) bool { return true },
}

// wsStreamReader exposes sequential WebSocket binary frames as an io.Reader.
type wsStreamReader struct {
	conn *websocket.Conn
	cur  io.Reader
}

func (r *wsStreamReader) Read(p []byte) (int, error) {
	for {
		if r.cur == nil {
			_, rd, err := r.conn.NextReader()
			if err != nil {
				return 0, err
			}
			r.cur = rd
		}
		n, err := r.cur.Read(p)
		if err == io.EOF {
			r.cur = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

type rfbPixelFormat struct {
	bpp        byte
	depth      byte
	bigEndian  byte
	trueColor  byte
	redMax     uint16
	greenMax   uint16
	blueMax    uint16
	redShift   byte
	greenShift byte
	blueShift  byte
}

func defaultPixelFormat() rfbPixelFormat {
	return rfbPixelFormat{
		bpp: 32, depth: 24, bigEndian: 0, trueColor: 1,
		redMax: 255, greenMax: 255, blueMax: 255,
		redShift: 16, greenShift: 8, blueShift: 0,
	}
}

// ServeHTTP upgrades a WebSocket connection and runs the RFB 3.8 session.
func (v *FakeVNCServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := fakeVNCUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	v.mu.Lock()
	v.connections++
	width, height, name := v.width, v.height, v.desktopName
	v.mu.Unlock()

	var writeMu sync.Mutex
	writeBin := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return conn.WriteMessage(websocket.BinaryMessage, data)
	}

	br := bufio.NewReader(&wsStreamReader{conn: conn})

	// 1. ProtocolVersion handshake.
	if err := writeBin([]byte("RFB 003.008\n")); err != nil {
		return
	}
	var clientVer [12]byte
	if _, err := io.ReadFull(br, clientVer[:]); err != nil {
		return
	}
	// 2. Security handshake: 1 type = None (1).
	if err := writeBin([]byte{1, 1}); err != nil {
		return
	}
	var secType [1]byte
	if _, err := io.ReadFull(br, secType[:]); err != nil || secType[0] != 1 {
		return
	}
	// SecurityResult: OK (0).
	if err := writeBin([]byte{0, 0, 0, 0}); err != nil {
		return
	}
	// 3. ClientInit (1 byte shared flag).
	var clientInit [1]byte
	if _, err := io.ReadFull(br, clientInit[:]); err != nil {
		return
	}
	// 4. ServerInit.
	pf := defaultPixelFormat()
	initBuf := make([]byte, 24+len(name))
	binary.BigEndian.PutUint16(initBuf[0:2], uint16(width))
	binary.BigEndian.PutUint16(initBuf[2:4], uint16(height))
	initBuf[4] = pf.bpp
	initBuf[5] = pf.depth
	initBuf[6] = pf.bigEndian
	initBuf[7] = pf.trueColor
	binary.BigEndian.PutUint16(initBuf[8:10], pf.redMax)
	binary.BigEndian.PutUint16(initBuf[10:12], pf.greenMax)
	binary.BigEndian.PutUint16(initBuf[12:14], pf.blueMax)
	initBuf[14] = pf.redShift
	initBuf[15] = pf.greenShift
	initBuf[16] = pf.blueShift
	binary.BigEndian.PutUint32(initBuf[20:24], uint32(len(name)))
	copy(initBuf[24:], name)
	if err := writeBin(initBuf); err != nil {
		return
	}

	// Send pending server clipboard updates asynchronously.
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-done:
				return
			case txt := <-v.serverClipCh:
				msg := make([]byte, 8+len(txt))
				msg[0] = 3 // ServerCutText
				binary.BigEndian.PutUint32(msg[4:8], uint32(len(txt)))
				copy(msg[8:], txt)
				_ = writeBin(msg)
			}
		}
	}()

	const (
		encDesktopSize         int32 = -223
		encExtendedDesktopSize int32 = -308
	)
	var (
		fbDirty              atomic.Bool
		incWait              = make(chan struct{}, 1)
		encMu                sync.Mutex
		supportsExtSize      bool
		supportsDesktopSize  bool
		announcedExtSize     bool
		lastSentW, lastSentH = width, height
		pendingReason        uint16
		pendingReasonSet     bool
	)
	fbDirty.Store(true)

	encodeExtSizeRect := func(reason uint16, w, h int) []byte {
		// ExtendedDesktopSize pseudo-rect (encoding -308):
		// 12B rect header (x=reason, y=0 status OK, w, h, enc=-308) + 4B numScreens(1) + 16B screen.
		rect := make([]byte, 12+4+16)
		binary.BigEndian.PutUint16(rect[0:2], reason)
		binary.BigEndian.PutUint16(rect[2:4], 0)
		binary.BigEndian.PutUint16(rect[4:6], uint16(w))
		binary.BigEndian.PutUint16(rect[6:8], uint16(h))
		binary.BigEndian.PutUint32(rect[8:12], 0xFFFFFECC) // ExtendedDesktopSize (-308)
		rect[12] = 1 // 1 screen
		binary.BigEndian.PutUint32(rect[16:20], 1)
		binary.BigEndian.PutUint16(rect[24:26], uint16(w))
		binary.BigEndian.PutUint16(rect[26:28], uint16(h))
		return rect
	}

	encodeDesktopSizeRect := func(w, h int) []byte {
		rect := make([]byte, 12)
		binary.BigEndian.PutUint16(rect[4:6], uint16(w))
		binary.BigEndian.PutUint16(rect[6:8], uint16(h))
		binary.BigEndian.PutUint32(rect[8:12], 0xFFFFFF21) // DesktopSize (-223)
		return rect
	}

	sendFrame := func(curPF rfbPixelFormat) error {
		v.mu.Lock()
		w, h, menu, typed := v.width, v.height, v.menuOpen, v.typed
		v.mu.Unlock()

		encMu.Lock()
		ext := supportsExtSize
		dsize := supportsDesktopSize
		needAnnounce := ext && !announcedExtSize
		resized := w != lastSentW || h != lastSentH
		reason := uint16(0)
		if pendingReasonSet {
			reason = pendingReason
			pendingReasonSet = false
		}
		if needAnnounce {
			announcedExtSize = true
		}
		lastSentW, lastSentH = w, h
		encMu.Unlock()

		pixels := renderDesktopFramebuffer(w, h, menu, typed, curPF)
		rawRect := make([]byte, 12+len(pixels))
		binary.BigEndian.PutUint16(rawRect[4:6], uint16(w))
		binary.BigEndian.PutUint16(rawRect[6:8], uint16(h))
		binary.BigEndian.PutUint32(rawRect[8:12], 0) // Raw encoding
		copy(rawRect[12:], pixels)

		var rects [][]byte
		if (needAnnounce || resized) && ext {
			rects = append(rects, encodeExtSizeRect(reason, w, h))
		} else if resized && dsize {
			rects = append(rects, encodeDesktopSizeRect(w, h))
		}
		rects = append(rects, rawRect)

		totalLen := 4
		for _, r := range rects {
			totalLen += len(r)
		}
		msg := make([]byte, totalLen)
		msg[0] = 0 // FramebufferUpdate
		binary.BigEndian.PutUint16(msg[2:4], uint16(len(rects)))
		off := 4
		for _, r := range rects {
			copy(msg[off:], r)
			off += len(r)
		}
		return writeBin(msg)
	}

	var pfMu sync.Mutex
	curPF := pf

	// Background incremental updater: wakes when client asked for incremental update and scene changed.
	go func() {
		for {
			select {
			case <-done:
				return
			case <-v.dirtyCh:
				select {
				case <-incWait:
					pfMu.Lock()
					p := curPF
					pfMu.Unlock()
					_ = sendFrame(p)
				default:
					fbDirty.Store(true)
				}
			}
		}
	}()

	// 5. RFB client-to-server message loop.
	for {
		msgType, err := br.ReadByte()
		if err != nil {
			return
		}
		switch msgType {
		case 0: // SetPixelFormat (19 remaining bytes)
			var buf [19]byte
			if _, err := io.ReadFull(br, buf[:]); err != nil {
				return
			}
			pfMu.Lock()
			curPF = rfbPixelFormat{
				bpp:        buf[3],
				depth:      buf[4],
				bigEndian:  buf[5],
				trueColor:  buf[6],
				redMax:     binary.BigEndian.Uint16(buf[7:9]),
				greenMax:   binary.BigEndian.Uint16(buf[9:11]),
				blueMax:    binary.BigEndian.Uint16(buf[11:13]),
				redShift:   buf[13],
				greenShift: buf[14],
				blueShift:  buf[15],
			}
			pfMu.Unlock()

		case 2: // SetEncodings (3 + 4*count)
			var hdr [3]byte
			if _, err := io.ReadFull(br, hdr[:]); err != nil {
				return
			}
			count := int(binary.BigEndian.Uint16(hdr[1:3]))
			if count > 4096 {
				return
			}
			rawEnc := make([]byte, count*4)
			if _, err := io.ReadFull(br, rawEnc); err != nil {
				return
			}
			var hasExt, hasDS bool
			for i := 0; i < count; i++ {
				enc := int32(binary.BigEndian.Uint32(rawEnc[i*4 : i*4+4]))
				if enc == encExtendedDesktopSize {
					hasExt = true
				} else if enc == encDesktopSize {
					hasDS = true
				}
			}
			encMu.Lock()
			supportsExtSize = hasExt
			supportsDesktopSize = hasDS
			encMu.Unlock()

		case 3: // FramebufferUpdateRequest (9 remaining bytes)
			var req [9]byte
			if _, err := io.ReadFull(br, req[:]); err != nil {
				return
			}
			incremental := req[0] != 0
			if !incremental || fbDirty.Swap(false) {
				fbDirty.Store(false)
				pfMu.Lock()
				p := curPF
				pfMu.Unlock()
				if err := sendFrame(p); err != nil {
					return
				}
			} else {
				select {
				case incWait <- struct{}{}:
				default:
				}
			}

		case 4: // KeyEvent (7 remaining bytes)
			var ev [7]byte
			if _, err := io.ReadFull(br, ev[:]); err != nil {
				return
			}
			down := ev[0] != 0
			keysym := binary.BigEndian.Uint32(ev[3:7])
			v.mu.Lock()
			v.keyEvents++
			if down {
				switch {
				case keysym == 0xff08 && len(v.typed) > 0: // BackSpace
					v.typed = v.typed[:len(v.typed)-1]
				case keysym >= 0x20 && keysym <= 0x7e && len(v.typed) < 48:
					v.typed += string(rune(keysym))
				}
			}
			v.mu.Unlock()
			if down {
				v.markDirty()
			}

		case 5: // PointerEvent (5 remaining bytes)
			var ev [5]byte
			if _, err := io.ReadFull(br, ev[:]); err != nil {
				return
			}
			mask := ev[0]
			px := int(binary.BigEndian.Uint16(ev[1:3]))
			py := int(binary.BigEndian.Uint16(ev[3:5]))
			v.mu.Lock()
			v.pointerEvents++
			// Clicking the bottom-left Applications pill toggles the XFCE Applications menu.
			if mask&1 != 0 && px <= 130 && py >= v.height-36 {
				v.menuOpen = !v.menuOpen
				v.mu.Unlock()
				v.markDirty()
			} else {
				v.mu.Unlock()
			}

		case 6: // ClientCutText (7 + len)
			var hdr [7]byte
			if _, err := io.ReadFull(br, hdr[:]); err != nil {
				return
			}
			n := int(binary.BigEndian.Uint32(hdr[3:7]))
			if n < 0 || n > 1<<20 {
				return
			}
			txt := make([]byte, n)
			if _, err := io.ReadFull(br, txt); err != nil {
				return
			}
			v.mu.Lock()
			v.clipboard = string(txt)
			v.mu.Unlock()

		case 150: // EnableContinuousUpdates (9 remaining bytes)
			if _, err := io.CopyN(io.Discard, br, 9); err != nil {
				return
			}

		case 248: // Fence (8 + len)
			var hdr [8]byte
			if _, err := io.ReadFull(br, hdr[:]); err != nil {
				return
			}
			n := int(hdr[7])
			payload := make([]byte, n)
			if _, err := io.ReadFull(br, payload); err != nil {
				return
			}
			flags := binary.BigEndian.Uint32(hdr[3:7])
			if flags&0x80000000 != 0 {
				reply := make([]byte, 9+n)
				reply[0] = 248
				binary.BigEndian.PutUint32(reply[4:8], flags&^0x80000000)
				reply[8] = byte(n)
				copy(reply[9:], payload)
				_ = writeBin(reply)
			}

		case 251: // SetDesktopSize (7 + 16*screens)
			var hdr [7]byte
			if _, err := io.ReadFull(br, hdr[:]); err != nil {
				return
			}
			reqW := int(binary.BigEndian.Uint16(hdr[1:3]))
			reqH := int(binary.BigEndian.Uint16(hdr[3:5]))
			screens := int(hdr[5])
			if _, err := io.CopyN(io.Discard, br, int64(screens)*16); err != nil {
				return
			}
			encMu.Lock()
			pendingReason = 1 // client-initiated SetDesktopSize
			pendingReasonSet = true
			encMu.Unlock()
			v.Resize(reqW, reqH)

		case 255: // QEMU extended message (sub-type 0 = ExtendedKeyEvent = 11 bytes)
			sub, err := br.ReadByte()
			if err != nil {
				return
			}
			if sub == 0 {
				if _, err := io.CopyN(io.Discard, br, 10); err != nil {
					return
				}
				v.mu.Lock()
				v.keyEvents++
				v.mu.Unlock()
			} else {
				return
			}

		default:
			return
		}
	}
}

// ---------------------------------------------------------------------------
// Simulated Ubuntu 24.04 XFCE + Chrome framebuffer renderer
// ---------------------------------------------------------------------------

type fbCanvas struct {
	w, h int
	buf  []byte
	pf   rfbPixelFormat
}

func (c *fbCanvas) put(x, y int, r, g, b byte) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	off := (y*c.w + x) * 4
	val := (uint32(r) << c.pf.redShift) | (uint32(g) << c.pf.greenShift) | (uint32(b) << c.pf.blueShift)
	if c.pf.bigEndian != 0 {
		binary.BigEndian.PutUint32(c.buf[off:off+4], val)
	} else {
		binary.LittleEndian.PutUint32(c.buf[off:off+4], val)
	}
}

func (c *fbCanvas) fillRect(x, y, w, h int, r, g, b byte) {
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			c.put(xx, yy, r, g, b)
		}
	}
}

func (c *fbCanvas) strokeRect(x, y, w, h int, r, g, b byte) {
	c.fillRect(x, y, w, 1, r, g, b)
	c.fillRect(x, y+h-1, w, 1, r, g, b)
	c.fillRect(x, y, 1, h, r, g, b)
	c.fillRect(x+w-1, y, 1, h, r, g, b)
}

func (c *fbCanvas) drawText(x, y, scale int, s string, r, g, b byte) {
	cx := x
	for _, ch := range strings.ToUpper(s) {
		glyph, ok := font5x7[ch]
		if !ok {
			cx += 6 * scale
			continue
		}
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for col := 0; col < 5; col++ {
				if bits&(1<<uint(4-col)) != 0 {
					c.fillRect(cx+col*scale, y+row*scale, scale, scale, r, g, b)
				}
			}
		}
		cx += 6 * scale
	}
}

func renderDesktopFramebuffer(w, h int, menuOpen bool, typed string, pf rfbPixelFormat) []byte {
	c := &fbCanvas{w: w, h: h, buf: make([]byte, w*h*4), pf: pf}
	// Clean light XFCE desktop wallpaper (subtle cool neutral canvas).
	c.fillRect(0, 0, w, h, 246, 247, 249)
	// Subtle dot grid texture on wallpaper.
	for yy := 24; yy < h-40; yy += 32 {
		for xx := 24; xx < w; xx += 32 {
			c.put(xx, yy, 224, 228, 234)
		}
	}

	panelH := 32
	py := h - panelH
	narrow := w < 560

	// Browser window (Chromium) adapting cleanly from 390px mobile panes up to 1440px+ fullscreens.
	padX := 16
	if !narrow {
		padX = 36
	}
	leftOffset := padX
	if !narrow && menuOpen && w >= 860 {
		leftOffset = 210
	}
	bw := minInt(w-leftOffset-padX, 860)
	bh := minInt(py-48, 560)
	if bw >= 260 && bh >= 200 {
		bx := leftOffset + maxInt(0, (w-leftOffset-padX-bw)/2)
		by := maxInt(20, (py-bh)/2)
		// Window shadow & frame.
		c.fillRect(bx+2, by+3, bw, bh, 228, 231, 236)
		c.fillRect(bx, by, bw, bh, 255, 255, 255)
		c.strokeRect(bx, by, bw, bh, 209, 213, 219)
		// Window title / tab strip.
		c.fillRect(bx+1, by+1, bw-2, 34, 243, 244, 246)
		c.fillRect(bx+1, by+35, bw-2, 1, 229, 231, 235)
		// Active browser tab.
		tabW := minInt(190, bw-96)
		c.fillRect(bx+12, by+6, tabW, 29, 255, 255, 255)
		c.strokeRect(bx+12, by+6, tabW, 29, 229, 231, 235)
		c.drawText(bx+22, by+16, 1, "CHROME · LOCALHOST", 55, 65, 81)
		// Window buttons (right).
		c.fillRect(bx+bw-60, by+12, 9, 9, 209, 213, 219)
		c.fillRect(bx+bw-44, by+12, 9, 9, 209, 213, 219)
		c.fillRect(bx+bw-28, by+12, 9, 9, 209, 213, 219)
		// Address bar.
		c.fillRect(bx+1, by+36, bw-2, 34, 255, 255, 255)
		c.fillRect(bx+1, by+70, bw-2, 1, 229, 231, 235)
		c.fillRect(bx+14, by+42, bw-28, 22, 243, 244, 246)
		c.strokeRect(bx+14, by+42, bw-28, 22, 229, 231, 235)
		c.drawText(bx+24, by+50, 1, "HTTP://LOCALHOST:3000", 107, 114, 128)
		// Web page body.
		bodyPad := 20
		if !narrow {
			bodyPad = 32
		}
		titleScale := 2
		if narrow {
			titleScale = 1
		}
		c.drawText(bx+bodyPad, by+94, titleScale, "CLOUD DESKTOP", 24, 24, 27)
		c.drawText(bx+bodyPad, by+94+titleScale*12+6, 1, "UBUNTU 24.04 · XFCE4 · CHROMIUM", 113, 113, 122)

		cardTop := by + 144
		if narrow {
			// Stack compact info card inside narrow 390px pane.
			cardW := bw - bodyPad*2
			c.fillRect(bx+bodyPad, cardTop, cardW, 74, 250, 250, 251)
			c.strokeRect(bx+bodyPad, cardTop, cardW, 74, 228, 228, 231)
			c.drawText(bx+bodyPad+14, cardTop+16, 1, "WORKSPACE /WORKSPACE", 39, 39, 42)
			c.drawText(bx+bodyPad+14, cardTop+36, 1, "DISPLAY :1  VNC 5900", 113, 113, 122)
		} else {
			cardW := (bw - bodyPad*2 - 16) / 2
			if cardW > 120 {
				c.fillRect(bx+bodyPad, cardTop, cardW, 96, 250, 250, 251)
				c.strokeRect(bx+bodyPad, cardTop, cardW, 96, 228, 228, 231)
				c.drawText(bx+bodyPad+14, cardTop+18, 1, "WORKSPACE /WORKSPACE", 39, 39, 42)
				c.drawText(bx+bodyPad+14, cardTop+40, 1, "DISPLAY :1  VNC 5900", 113, 113, 122)
				c.fillRect(bx+bodyPad+16+cardW, cardTop, cardW, 96, 250, 250, 251)
				c.strokeRect(bx+bodyPad+16+cardW, cardTop, cardW, 96, 228, 228, 231)
				c.drawText(bx+bodyPad+30+cardW, cardTop+18, 1, "DEV SERVER READY", 39, 39, 42)
				c.drawText(bx+bodyPad+30+cardW, cardTop+40, 1, "PORT 6080 WEBSOCKIFY", 113, 113, 122)
			}
		}

		// Mini terminal strip at bottom of browser window showing live typed echo.
		if bh >= 340 {
			ty := by + bh - 112
			c.fillRect(bx+bodyPad, ty, bw-bodyPad*2, 88, 24, 24, 27)
			c.strokeRect(bx+bodyPad, ty, bw-bodyPad*2, 88, 63, 63, 70)
			c.drawText(bx+bodyPad+12, ty+14, 1, "USER@CLOUD:/WORKSPACE$ UNAME -A", 161, 161, 170)
			c.drawText(bx+bodyPad+12, ty+32, 1, "LINUX CLOUD 6.8 UBUNTU 24.04 X86_64", 134, 239, 172)
			prompt := "USER@CLOUD:/WORKSPACE$ " + typed
			c.drawText(bx+bodyPad+12, ty+54, 1, prompt, 244, 244, 245)
			cursorX := bx + bodyPad + 12 + len(prompt)*6
			if cursorX+6 < bx+bw-bodyPad-8 {
				c.fillRect(cursorX+1, ty+53, 6, 9, 244, 244, 245)
			}
		}
	}

	// Bottom XFCE panel bar.
	c.fillRect(0, py, w, panelH, 243, 244, 246)
	c.fillRect(0, py, w, 1, 209, 213, 219)
	// Applications button pill.
	c.fillRect(8, py+5, 114, 22, 229, 231, 235)
	c.strokeRect(8, py+5, 114, 22, 196, 200, 208)
	c.drawText(18, py+12, 1, "APPLICATIONS", 31, 41, 55)
	// Right clock.
	if w >= 280 {
		c.drawText(w-116, py+12, 1, "SAT 19 DEC 09:55", 107, 114, 128)
	}

	// XFCE Applications popup menu (bottom-left; shown on desktop widths so narrow mobile stays clean).
	if menuOpen && !narrow && h > 280 {
		items := []string{
			"RUN PROGRAM...",
			"TERMINAL EMULATOR",
			"FILE MANAGER",
			"WEB BROWSER",
			"SETTINGS",
			"ACCESSORIES",
			"DEVELOPMENT",
			"SYSTEM",
		}
		mh := len(items)*26 + 16
		mw := 178
		mx, my := 8, py-mh-4
		c.fillRect(mx+2, my+2, mw, mh, 224, 227, 232)
		c.fillRect(mx, my, mw, mh, 255, 255, 255)
		c.strokeRect(mx, my, mw, mh, 209, 213, 219)
		for i, item := range items {
			iy := my + 8 + i*26
			if i == 3 {
				c.fillRect(mx+4, iy-2, mw-8, 22, 243, 244, 246)
			}
			c.fillRect(mx+12, iy+4, 8, 8, 148, 163, 184)
			c.drawText(mx+26, iy+5, 1, item, 39, 39, 42)
		}
	}
	return c.buf
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Compact 5x7 bitmap font for uppercase ASCII + digits + common punctuation.
var font5x7 = map[rune][7]byte{
	' ': {0, 0, 0, 0, 0, 0, 0},
	'.': {0, 0, 0, 0, 0, 0x0C, 0x0C},
	':': {0, 0x0C, 0x0C, 0, 0x0C, 0x0C, 0},
	'/': {0x01, 0x02, 0x02, 0x04, 0x08, 0x08, 0x10},
	'-': {0, 0, 0, 0x1F, 0, 0, 0},
	'_': {0, 0, 0, 0, 0, 0, 0x1F},
	'$': {0x04, 0x0F, 0x14, 0x0E, 0x05, 0x1E, 0x04},
	'@': {0x0E, 0x11, 0x17, 0x15, 0x17, 0x10, 0x0E},
	'·': {0, 0, 0, 0x04, 0, 0, 0},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x06, 0x08, 0x10, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x12, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
}
