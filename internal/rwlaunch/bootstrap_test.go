package rwlaunch

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

func openTestBootstrap(t *testing.T) (*Bootstrap, net.Conn, map[string]any, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b, err := NewBootstrap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	var stdin bytes.Buffer
	if err := b.WriteStdin(&stdin); err != nil {
		t.Fatal(err)
	}
	if err := b.WriteStdin(io.Discard); err == nil {
		t.Fatal("bootstrap was sent twice")
	}
	data := stdin.Bytes()
	var frame map[string]any
	if len(data) < 4 || int(binary.BigEndian.Uint32(data)) != len(data)-4 ||
		json.Unmarshal(data[4:], &frame) != nil || frame["type"] != "bootstrap" ||
		frame["launch_id"] != b.LaunchID() {
		t.Fatal("invalid bootstrap frame")
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(frame["port"].(float64))))
	peer, err := net.DialTimeout("tcp4", address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	if err := peer.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	frame["type"] = "launch.authenticate"
	delete(frame, "port")
	return b, peer, frame, cancel
}

func TestBootstrapReadyAndCancellation(t *testing.T) {
	b, peer, auth, cancel := openTestBootstrap(t)
	if err := writeControlFrame(peer, auth); err != nil {
		t.Fatal(err)
	}
	conn, err := b.Accept(func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var header [4]byte
	if _, err := io.ReadFull(peer, header[:]); err != nil {
		t.Fatal(err)
	}
	want := `{"type":"launch.ready","v":1}`
	if int(binary.BigEndian.Uint32(header[:])) != len(want) {
		t.Fatal("invalid ready frame length")
	}
	payload := make([]byte, len(want))
	if _, err := io.ReadFull(peer, payload); err != nil || string(payload) != want {
		t.Fatalf("invalid ready frame: %v", err)
	}
	if again, err := b.Accept(func() bool { return true }); again != nil || err == nil {
		t.Fatal("accepted a second peer")
	}
	cancel()
	if _, err := peer.Read(header[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("expected channel closure on cancellation, got %v", err)
	}
}

func TestBootstrapRejectsFirstPeer(t *testing.T) {
	for _, name := range []string{"wrong secret", "changed account", "unknown field", "duplicate field"} {
		t.Run(name, func(t *testing.T) {
			b, peer, auth, _ := openTestBootstrap(t)
			switch name {
			case "wrong secret":
				auth["secret"] = newCorrelation()
			case "unknown field":
				auth["extra"] = true
			}
			if name == "duplicate field" {
				payload, err := json.Marshal(auth)
				if err != nil {
					t.Fatal(err)
				}
				payload = append(payload[:len(payload)-1], `,"v":1}`...)
				frame := binary.BigEndian.AppendUint32(nil, uint32(len(payload)))
				if _, err := peer.Write(append(frame, payload...)); err != nil {
					t.Fatal(err)
				}
			} else if err := writeControlFrame(peer, auth); err != nil {
				t.Fatal(err)
			}
			if conn, err := b.Accept(func() bool { return name != "changed account" }); conn != nil ||
				!errors.Is(err, errAuthentication) {
				t.Fatalf("expected authentication rejection, got %v", err)
			}
			if again, err := b.Accept(func() bool { return true }); again != nil || err == nil {
				t.Fatal("failed authentication did not consume the bootstrap")
			}
		})
	}
}
