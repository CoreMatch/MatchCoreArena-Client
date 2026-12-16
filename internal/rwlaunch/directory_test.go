package rwlaunch

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"MatchCoreArena-Client/internal/models"
)

func TestDirectoryRefreshAndReplay(t *testing.T) {
	server, peer := net.Pipe()
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(2 * time.Second))
	p := &enhancedProcess{ctx: t.Context(), channel: server}
	done := make(chan error, 1)
	go func() {
		calls := 0
		done <- p.serveChannel(func(ctx context.Context) (*models.RWLobbySnapshot, error) {
			calls++
			if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > directoryBudget {
				return nil, errors.New("missing directory deadline")
			}
			if calls == 2 {
				return nil, errors.New("private dependency failure")
			}
			return &models.RWLobbySnapshot{Lobbies: []models.RWLobby{}}, nil
		}, nil)
	}()

	request := map[string]any{"v": 1, "type": "lobbies.read"}
	for _, unavailable := range []bool{false, true} {
		id := newCorrelation()
		request["request_id"] = id
		if err := writeControlFrame(peer, request); err != nil {
			t.Fatal(err)
		}
		result, err := readControlObject(peer)
		var echoed, code string
		if err != nil || !isControlType(result, "lobbies.result") ||
			json.Unmarshal(result["request_id"], &echoed) != nil || echoed != id {
			t.Fatalf("invalid directory response: %v", err)
		}
		if unavailable {
			if result["data"] != nil || json.Unmarshal(result["error"], &code) != nil ||
				code != "rw_dependency_unavailable" {
				t.Fatal("directory error was not sanitized")
			}
		} else {
			var snapshot models.RWLobbySnapshot
			if result["error"] != nil || json.Unmarshal(result["data"], &snapshot) != nil ||
				snapshot.Lobbies == nil || len(snapshot.Lobbies) != 0 {
				t.Fatal("empty successful snapshot was not preserved")
			}
		}
	}
	if err := writeControlFrame(peer, request); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, errControlFrame) {
		t.Fatalf("expected duplicate request rejection, got %v", err)
	}
}

func TestDirectoryReadCancelledWithLaunch(t *testing.T) {
	server, peer := net.Pipe()
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(2 * time.Second))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := &enhancedProcess{ctx: ctx, channel: server}
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- p.serveChannel(func(ctx context.Context) (*models.RWLobbySnapshot, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}, nil)
	}()
	if err := writeControlFrame(peer, map[string]any{
		"v": 1, "type": "lobbies.read", "request_id": newCorrelation(),
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("directory request did not start")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected directory cancellation, got %v", err)
	}
}
