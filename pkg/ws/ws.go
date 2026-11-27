package ws

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// Message opcodes defined by RFC 6455.
const (
	OpContinuation = 0x0
	OpText         = 0x1
	OpBinary       = 0x2
	OpClose        = 0x8
	OpPing         = 0x9
	OpPong         = 0xA
)

// Conn represents a thread-safe RFC 6455 WebSocket connection.
type Conn struct {
	raw      net.Conn
	br       *bufio.Reader
	isClient bool
	readMu   sync.Mutex
	writeMu  sync.Mutex
	closed   bool
	closeMu  sync.Mutex
}

// Dial connects to a ws:// or wss:// endpoint and completes the WebSocket upgrade handshake.
func Dial(ctx context.Context, rawURL string) (*Conn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse ws url: %w", err)
	}

	host := u.Host
	if !strings.Contains(host, ":") {
		if u.Scheme == "wss" {
			host += ":443"
		} else {
			host += ":80"
		}
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var netConn net.Conn
	if u.Scheme == "wss" {
		tlsDialer := &tls.Dialer{NetDialer: dialer}
		netConn, err = tlsDialer.DialContext(ctx, "tcp", host)
	} else {
		netConn, err = dialer.DialContext(ctx, "tcp", host)
	}
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", host, err)
	}

	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		_ = netConn.Close()
		return nil, fmt.Errorf("generate ws key: %w", err)
	}
	secKey := base64.StdEncoding.EncodeToString(keyBytes)

	path := u.RequestURI()
	if path == "" {
		path = "/"
	}

	req := fmt.Sprintf(
		"GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		path, u.Host, secKey,
	)
	if _, err := io.WriteString(netConn, req); err != nil {
		_ = netConn.Close()
		return nil, fmt.Errorf("write upgrade request: %w", err)
	}

	br := bufio.NewReaderSize(netConn, 64*1024)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		_ = netConn.Close()
		return nil, fmt.Errorf("read upgrade response: %w", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = netConn.Close()
		return nil, fmt.Errorf("unexpected status %d during ws upgrade", resp.StatusCode)
	}

	expectedAccept := computeAcceptKey(secKey)
	if resp.Header.Get("Sec-WebSocket-Accept") != expectedAccept {
		_ = netConn.Close()
		return nil, errors.New("invalid Sec-WebSocket-Accept header")
	}

	return &Conn{
		raw:      netConn,
		br:       br,
		isClient: true,
	}, nil
}

// Upgrade hijacks an incoming HTTP request and upgrades it to a WebSocket server connection.
func Upgrade(w http.ResponseWriter, r *http.Request) (*Conn, error) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return nil, errors.New("missing Upgrade: websocket header")
	}
	secKey := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if secKey == "" {
		return nil, errors.New("missing Sec-WebSocket-Key header")
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("response writer does not support hijacking")
	}
	netConn, rw, err := hj.Hijack()
	if err != nil {
		return nil, fmt.Errorf("hijack connection: %w", err)
	}

	accept := computeAcceptKey(secKey)
	resp := fmt.Sprintf(
		"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
		accept,
	)
	if _, err := rw.WriteString(resp); err != nil {
		_ = netConn.Close()
		return nil, fmt.Errorf("write 101 response: %w", err)
	}
	if err := rw.Flush(); err != nil {
		_ = netConn.Close()
		return nil, fmt.Errorf("flush 101 response: %w", err)
	}

	return &Conn{
		raw:      netConn,
		br:       rw.Reader,
		isClient: false,
	}, nil
}

func computeAcceptKey(secKey string) string {
	h := sha1.New()
	_, _ = io.WriteString(h, secKey+wsGUID)
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// ReadMessage reads a complete WebSocket message, assembling fragmented frames and responding to pings.
func (c *Conn) ReadMessage() (opcode byte, payload []byte, err error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()

	var msgOpcode byte
	var assembled []byte

	for {
		fin, op, frameData, err := c.readFrame()
		if err != nil {
			return 0, nil, err
		}

		switch op {
		case OpPing:
			_ = c.WriteFrame(OpPong, frameData)
			continue
		case OpPong:
			continue
		case OpClose:
			_ = c.Close()
			return OpClose, frameData, io.EOF
		case OpText, OpBinary:
			msgOpcode = op
			assembled = append(assembled, frameData...)
		case OpContinuation:
			assembled = append(assembled, frameData...)
		default:
			return 0, nil, fmt.Errorf("unsupported ws opcode 0x%x", op)
		}

		if fin {
			return msgOpcode, assembled, nil
		}
	}
}

func (c *Conn) readFrame() (fin bool, opcode byte, payload []byte, err error) {
	var hdr [2]byte
	if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
		return false, 0, nil, err
	}

	fin = (hdr[0] & 0x80) != 0
	opcode = hdr[0] & 0x0F
	masked := (hdr[1] & 0x80) != 0
	length := uint64(hdr[1] & 0x7F)

	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}

	if length > 64*1024*1024 {
		return false, 0, nil, fmt.Errorf("frame payload too large: %d bytes", length)
	}

	var maskKey [4]byte
	if masked {
		if _, err := io.ReadFull(c.br, maskKey[:]); err != nil {
			return false, 0, nil, err
		}
	}

	payload = make([]byte, length)
	if length > 0 {
		if _, err := io.ReadFull(c.br, payload); err != nil {
			return false, 0, nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= maskKey[i%4]
			}
		}
	}

	return fin, opcode, payload, nil
}

// WriteText writes a UTF-8 text message.
func (c *Conn) WriteText(data []byte) error {
	return c.WriteFrame(OpText, data)
}

// WriteBinary writes a binary message.
func (c *Conn) WriteBinary(data []byte) error {
	return c.WriteFrame(OpBinary, data)
}

// WriteFrame writes a single WebSocket frame, applying client masking when required by RFC 6455.
func (c *Conn) WriteFrame(opcode byte, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	c.closeMu.Lock()
	if c.closed {
		c.closeMu.Unlock()
		return net.ErrClosed
	}
	c.closeMu.Unlock()

	n := len(payload)
	header := make([]byte, 0, 14)
	header = append(header, 0x80|opcode)

	var maskBit byte
	if c.isClient {
		maskBit = 0x80
	}

	switch {
	case n < 126:
		header = append(header, maskBit|byte(n))
	case n <= 65535:
		header = append(header, maskBit|126)
		var ext [2]byte
		binary.BigEndian.PutUint16(ext[:], uint16(n))
		header = append(header, ext[:]...)
	default:
		header = append(header, maskBit|127)
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		header = append(header, ext[:]...)
	}

	if c.isClient {
		var maskKey [4]byte
		if _, err := rand.Read(maskKey[:]); err != nil {
			return err
		}
		header = append(header, maskKey[:]...)
		masked := make([]byte, n)
		for i := range payload {
			masked[i] = payload[i] ^ maskKey[i%4]
		}
		if _, err := c.raw.Write(header); err != nil {
			return err
		}
		if n > 0 {
			if _, err := c.raw.Write(masked); err != nil {
				return err
			}
		}
		return nil
	}

	if _, err := c.raw.Write(header); err != nil {
		return err
	}
	if n > 0 {
		if _, err := c.raw.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

// Close sends a close frame and closes the underlying network connection.
func (c *Conn) Close() error {
	c.closeMu.Lock()
	if c.closed {
		c.closeMu.Unlock()
		return nil
	}
	c.closed = true
	c.closeMu.Unlock()

	_ = c.raw.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	// Best effort close frame; ignore write errors on teardown.
	c.writeMu.Lock()
	if c.isClient {
		_, _ = c.raw.Write([]byte{0x88, 0x80, 0, 0, 0, 0})
	} else {
		_, _ = c.raw.Write([]byte{0x88, 0x00})
	}
	c.writeMu.Unlock()
	return c.raw.Close()
}
