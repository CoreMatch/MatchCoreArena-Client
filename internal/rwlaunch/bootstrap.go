package rwlaunch

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	bootstrapBudget = 5 * time.Second
	maxControlFrame = 4096
)

var errAuthentication = errors.New("RW launch channel authentication failed")
var errControlFrame = errors.New("invalid RW control frame")

type Bootstrap struct {
	ctx      context.Context
	listener *net.TCPListener
	deadline time.Time
	cancel   context.CancelFunc
	once     sync.Once
	sent     atomic.Bool
	id       string
	secret   string
}

// NewBootstrap starts the single-peer admission window. The owner must cancel
// ctx when the pinned session or child process becomes invalid.
func NewBootstrap(ctx context.Context) (*Bootstrap, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(bootstrapBudget)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	if err := listener.SetDeadline(deadline); err != nil {
		listener.Close()
		return nil, err
	}
	b := &Bootstrap{ctx: ctx, listener: listener, deadline: deadline}
	b.id, b.secret = newCorrelation(), newCorrelation()
	window, cancel := context.WithDeadline(ctx, deadline)
	b.cancel = cancel
	context.AfterFunc(window, func() { listener.Close() })
	return b, nil
}

func newCorrelation() string {
	var nonce [32]byte
	rand.Read(nonce[:])
	return base64.RawURLEncoding.EncodeToString(nonce[:])
}

func (b *Bootstrap) LaunchID() string { return b.id }

// WriteStdin sends the private bootstrap directly to the child's stdin pipe.
// The caller closes that pipe after this write.
func (b *Bootstrap) WriteStdin(stdin io.Writer) error {
	if !b.sent.CompareAndSwap(false, true) || b.ctx.Err() != nil || !time.Now().Before(b.deadline) {
		return errors.New("RW launch bootstrap is no longer available")
	}
	return writeControlFrame(stdin, map[string]any{
		"v": 1, "type": "bootstrap", "port": b.listener.Addr().(*net.TCPAddr).Port,
		"launch_id": b.id, "secret": b.secret,
	})
}

func (b *Bootstrap) Close() {
	b.cancel()
	b.listener.Close()
}

// Accept consumes the entire bootstrap even when the first peer is rejected.
// sessionCurrent must check the launch account before readiness is sent.
func (b *Bootstrap) Accept(sessionCurrent func() bool) (net.Conn, error) {
	var conn net.Conn
	err := errAuthentication
	b.once.Do(func() {
		conn, err = b.accept(sessionCurrent)
	})
	return conn, err
}

func (b *Bootstrap) accept(sessionCurrent func() bool) (net.Conn, error) {
	socket, err := b.listener.AcceptTCP()
	b.Close()
	if err != nil {
		return nil, err
	}
	conn := &launchConn{Conn: socket}
	conn.stop = context.AfterFunc(b.ctx, func() { socket.Close() })
	ready := false
	defer func() {
		if !ready {
			conn.Close()
		}
	}()
	if err := conn.SetDeadline(b.deadline); err != nil {
		return nil, err
	}
	id, secret, err := readAuthentication(conn)
	if err != nil || subtle.ConstantTimeCompare([]byte(id), []byte(b.id))&
		subtle.ConstantTimeCompare([]byte(secret), []byte(b.secret)) != 1 ||
		sessionCurrent == nil || !sessionCurrent() || b.ctx.Err() != nil {
		return nil, errAuthentication
	}
	if err := writeControlFrame(conn, map[string]any{"v": 1, "type": "launch.ready"}); err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	ready = true
	return conn, nil
}

type launchConn struct {
	net.Conn
	stop func() bool
}

func (c *launchConn) Close() error {
	c.stop()
	return c.Conn.Close()
}

func writeControlFrame(w io.Writer, fields map[string]any) error {
	payload, err := json.Marshal(fields)
	limit := maxControlFrame
	if fields["type"] == "lobbies.result" {
		limit = 65536
	}
	if err != nil || len(payload) == 0 || len(payload) > limit {
		return errControlFrame
	}
	frame := binary.BigEndian.AppendUint32(nil, uint32(len(payload)))
	frame = append(frame, payload...)
	_, err = io.Copy(w, bytes.NewReader(frame))
	return err
}

func readAuthentication(r io.Reader) (id, secret string, err error) {
	fields, err := readControlObject(r)
	if err != nil || len(fields) != 4 || !isControlType(fields, "launch.authenticate") ||
		json.Unmarshal(fields["launch_id"], &id) != nil ||
		json.Unmarshal(fields["secret"], &secret) != nil ||
		len(id) != 43 || len(secret) != 43 {
		return "", "", errAuthentication
	}
	return id, secret, nil
}

func isControlType(fields map[string]json.RawMessage, expected string) bool {
	var version int
	var kind string
	return json.Unmarshal(fields["v"], &version) == nil && version == 1 &&
		json.Unmarshal(fields["type"], &kind) == nil && kind == expected
}

func readControlObject(r io.Reader) (map[string]json.RawMessage, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(header[:])
	if length == 0 || length > maxControlFrame {
		return nil, errControlFrame
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil || !utf8.Valid(payload) {
		return nil, errControlFrame
	}

	d := json.NewDecoder(bytes.NewReader(payload))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, errControlFrame
	}
	fields := make(map[string]json.RawMessage)
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || fields[key] != nil {
			return nil, errControlFrame
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, errControlFrame
		}
		fields[key] = value
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return nil, errControlFrame
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errControlFrame
	}
	return fields, nil
}
