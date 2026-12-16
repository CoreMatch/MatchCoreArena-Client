package rwlaunch

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func adapterFixture(t *testing.T, mode string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exec.Command(executable, "-test.run=^TestAdapterChild$", "--", mode)
}

func TestAdapterChild(t *testing.T) {
	if len(os.Args) != 4 || os.Args[2] != "--" {
		return
	}
	var header [4]byte
	if _, err := io.ReadFull(os.Stdin, header[:]); err != nil {
		t.Fatal(err)
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > maxControlFrame {
		t.Fatal("invalid bootstrap length")
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(os.Stdin, payload); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stdin.Read(header[:]); !errors.Is(err, io.EOF) {
		t.Fatal("child stdin did not end after the bootstrap")
	}
	var frame struct {
		Type     string `json:"type"`
		Port     int    `json:"port"`
		LaunchID string `json:"launch_id"`
		Secret   string `json:"secret"`
	}
	if err := json.Unmarshal(payload, &frame); err != nil || frame.Type != "bootstrap" ||
		len(frame.Secret) != 43 || frame.Port <= 0 {
		t.Fatal("invalid child bootstrap")
	}
	for _, value := range append(os.Environ(), os.Args...) {
		if strings.Contains(value, frame.Secret) {
			t.Fatal("bootstrap secret was not confined to stdin")
		}
	}
	if os.Args[3] == "exit" {
		return
	}
	conn, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(frame.Port)), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := writeControlFrame(conn, map[string]any{
		"v": 1, "type": "launch.authenticate", "launch_id": frame.LaunchID, "secret": frame.Secret,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		t.Fatal(err)
	}
	const ready = `{"type":"launch.ready","v":1}`
	data := make([]byte, len(ready))
	if binary.BigEndian.Uint32(header[:]) != uint32(len(data)) {
		t.Fatal("invalid ready length")
	}
	if _, err := io.ReadFull(conn, data); err != nil || string(data) != ready {
		t.Fatal("invalid ready message")
	}
	if os.Args[3] == "ready-exit" {
		return
	}
	if _, err := conn.Read(header[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("expected session cancellation to close the socket: %v", err)
	}
}

func TestEnhancedProcessWaitsForReadyAndRevokesChannel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := adapterFixture(t, "ready")
	game, err := startEnhanced(ctx, cmd, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer game.channel.Close()
	if len(game.launchID) != 43 {
		t.Fatal("missing launch ID")
	}
	cancel()
	select {
	case <-game.Done():
		if err := game.Wait(); err != nil {
			t.Fatalf("child did not exit normally after channel closure: %v", err)
		}
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		t.Fatal("child did not receive channel closure")
	}
}

func TestEnhancedProcessRejectsChildExitBeforeReadiness(t *testing.T) {
	cmd := adapterFixture(t, "exit")
	game, err := startEnhanced(t.Context(), cmd, func() bool { return true })
	if game != nil || !errors.Is(err, errNotReady) {
		t.Fatalf("expected readiness failure: %v", err)
	}
	if cmd.ProcessState == nil || !cmd.ProcessState.Exited() {
		t.Fatal("child was not reaped")
	}
}
