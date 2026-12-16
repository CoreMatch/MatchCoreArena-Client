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

func TestLaunchChannelApprovalAndTransfer(t *testing.T) {
	server, peer := net.Pipe()
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(5 * time.Second))
	p := &enhancedProcess{ctx: t.Context(), channel: server, launchID: newCorrelation()}
	lobby := models.RWLobby{ID: "mca-a", Host: "arena.example.invalid", Port: 5123}
	type observedBinding struct {
		ctx             context.Context
		attempt, launch string
		lobby           models.RWLobby
	}
	binding := make(chan observedBinding, 1)
	p.binding = func(ctx context.Context, attempt, launch string, selected models.RWLobby) {
		binding <- observedBinding{ctx, attempt, launch, selected}
	}
	initial, transfer, challenge := newCorrelation(), newCorrelation(), newCorrelation()
	type approval struct {
		attempt, challenge, launch, previous string
		lobby                                models.RWLobby
	}
	calls := make(chan approval, 8)
	done := make(chan error, 1)
	go func() {
		done <- p.serveChannel(func(context.Context) (*models.RWLobbySnapshot, error) {
			now := time.Now()
			return &models.RWLobbySnapshot{ObservedAt: now, ExpiresAt: now.Add(10 * time.Second),
				Lobbies: []models.RWLobby{lobby}}, nil
		}, func(_ context.Context, id, challenge, launch string, selected models.RWLobby, previous string) error {
			calls <- approval{id, challenge, launch, previous, selected}
			return nil
		})
	}()
	exchange := func(request map[string]any, response, wantCode string) {
		t.Helper()
		id := newCorrelation()
		request["v"], request["request_id"] = 1, id
		if err := writeControlFrame(peer, request); err != nil {
			t.Fatal(err)
		}
		result, err := readControlObject(peer)
		var gotID, code string
		if err != nil || !isControlType(result, response) ||
			json.Unmarshal(result["request_id"], &gotID) != nil || gotID != id {
			t.Fatalf("invalid %s response: %v", response, err)
		}
		if result["error"] != nil && json.Unmarshal(result["error"], &code) != nil {
			t.Fatal("malformed error field")
		}
		if code != wantCode {
			t.Fatalf("got error %q, want %q", code, wantCode)
		}
	}
	request := map[string]any{"type": "connection.approve", "attempt_id": initial, "challenge": challenge,
		"lobby_id": lobby.ID, "host": lobby.Host, "port": lobby.Port}
	exchange(request, "connection.result", "rw_selection_invalid")
	exchange(map[string]any{"type": "lobbies.read"}, "lobbies.result", "")
	request["host"] = "other.example.invalid"
	exchange(request, "connection.result", "rw_selection_invalid")
	request["host"] = lobby.Host
	exchange(request, "connection.result", "")
	exchange(request, "connection.result", "rw_attempt_conflict")

	request["attempt_id"], request["previous_attempt_id"], request["port"] = transfer, initial, 5124
	exchange(request, "connection.result", "rw_selection_invalid")
	exchange(map[string]any{"type": "game.status", "attempt_id": initial, "state": "connected"},
		"game.status.result", "")
	exchange(request, "connection.result", "")
	request["attempt_id"] = newCorrelation()
	exchange(request, "connection.result", "rw_selection_invalid")

	start := approval{initial, challenge, p.launchID, "", lobby}
	jump := lobby
	jump.Port = 5124
	for _, want := range []approval{start, {transfer, challenge, p.launchID, initial, jump}} {
		select {
		case got := <-calls:
			if got != want {
				t.Fatal("approval did not preserve the launch and selected target")
			}
		default:
			t.Fatal("expected one more server approval")
		}
	}
	if len(calls) != 0 {
		t.Fatal("rejected request reached server approval")
	}
	exchange(map[string]any{"type": "game.status", "attempt_id": initial, "state": "disconnected"},
		"game.status.result", "")
	exchange(map[string]any{"type": "game.status", "attempt_id": transfer, "state": "connected"},
		"game.status.result", "")
	exchange(map[string]any{"type": "game.status", "attempt_id": transfer, "state": "disconnected"},
		"game.status.result", "")
	firstUse := newCorrelation()
	request["attempt_id"], request["port"] = firstUse, lobby.Port
	delete(request, "previous_attempt_id")
	exchange(request, "connection.result", "")
	exchange(map[string]any{"type": "game.status", "attempt_id": firstUse, "state": "connected"},
		"game.status.result", "")
	exchange(map[string]any{"type": "game.status", "attempt_id": firstUse, "state": "disconnected"},
		"game.status.result", "")
	var observed observedBinding
	select {
	case observed = <-binding:
		if observed.attempt != firstUse || observed.launch != p.launchID || observed.lobby != lobby {
			t.Fatal("consent lookup was not tied to the latest disconnected initial attempt")
		}
	case <-time.After(time.Second):
		t.Fatal("initial disconnect did not invoke consent lookup")
	}
	request["launch_id"] = newCorrelation()
	if err := writeControlFrame(peer, request); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, errControlFrame) {
		t.Fatalf("injected launch ID did not close the channel: %v", err)
	}
	if observed.ctx.Err() == nil {
		t.Fatal("channel failure did not revoke the consent prompt")
	}
}

func TestExpiredDirectoryCannotApprove(t *testing.T) {
	lobby := models.RWLobby{ID: "mca-a", Host: "arena.example.invalid", Port: 5123}
	state := launchAdmission{snapshot: &models.RWLobbySnapshot{
		ExpiresAt: time.Now().Add(-time.Second), Lobbies: []models.RWLobby{lobby},
	}}
	if _, ok := state.selection(approvalRequest{lobby: lobby.ID, host: lobby.Host, port: lobby.Port}); ok {
		t.Fatal("expired directory allowed a new connection")
	}
}
