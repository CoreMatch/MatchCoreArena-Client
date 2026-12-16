package rwlaunch

import (
	"context"
	"encoding/json"
	"time"

	"MatchCoreArena-Client/internal/models"
)

type launchAdmission struct {
	snapshot  *models.RWLobbySnapshot
	attempts  map[string]launchAttempt
	current   string
	latest    string
	retrySent bool
}

func (a *launchAdmission) canRetry(attempt string, original models.RWLobby, fresh *models.RWLobbySnapshot) bool {
	if a.retrySent || a.latest != attempt || a.current != "" ||
		a.attempts[attempt].state != "disconnected" || fresh == nil ||
		!fresh.ExpiresAt.After(time.Now()) {
		return false
	}
	for _, row := range fresh.Lobbies {
		if row.ID == original.ID && row.Host == original.Host && row.Port == original.Port &&
			row.Version == 176 && row.Players < row.Capacity {
			return true
		}
	}
	return false
}

type launchAttempt struct {
	lobby   models.RWLobby
	state   string
	initial bool
}

type approvalRequest struct {
	id, challenge, previous string
	lobby, host             string
	port                    int
}

func readApproval(fields map[string]json.RawMessage) (approvalRequest, error) {
	var r approvalRequest
	if len(fields) < 8 || len(fields) > 9 ||
		json.Unmarshal(fields["attempt_id"], &r.id) != nil || !validCorrelation(r.id) ||
		json.Unmarshal(fields["challenge"], &r.challenge) != nil || !validCorrelation(r.challenge) ||
		json.Unmarshal(fields["lobby_id"], &r.lobby) != nil || r.lobby == "" ||
		json.Unmarshal(fields["host"], &r.host) != nil || r.host == "" ||
		json.Unmarshal(fields["port"], &r.port) != nil || r.port < 1 || r.port > 65535 {
		return approvalRequest{}, errControlFrame
	}
	if len(fields) == 9 && (json.Unmarshal(fields["previous_attempt_id"], &r.previous) != nil ||
		!validCorrelation(r.previous) || r.previous == r.id) {
		return approvalRequest{}, errControlFrame
	}
	return r, nil
}

func (a *launchAdmission) approve(ctx context.Context, launchID string, r approvalRequest, call approveConnection) string {
	if _, exists := a.attempts[r.id]; exists {
		return "rw_attempt_conflict"
	}
	lobby, ok := a.selection(r)
	if !ok {
		return "rw_selection_invalid"
	}
	if err := call(ctx, r.id, r.challenge, launchID, lobby, r.previous); err != nil {
		return "rw_auth_refused"
	}
	if r.previous != "" {
		parent := a.attempts[r.previous]
		parent.state = "transferred"
		a.attempts[r.previous] = parent
		a.current = ""
	}
	a.attempts[r.id] = launchAttempt{lobby: lobby, state: "approved", initial: r.previous == ""}
	a.latest = r.id
	return ""
}

func (a *launchAdmission) selection(r approvalRequest) (models.RWLobby, bool) {
	if r.previous != "" {
		parent := a.attempts[r.previous]
		if a.current != r.previous || parent.state != "connected" ||
			parent.lobby.ID != r.lobby || parent.lobby.Host != r.host {
			return models.RWLobby{}, false
		}
		// The adapter enforces the authenticated ready allow-list. The Arena
		// server independently verifies the exact transfer registration and port.
		parent.lobby.Port = r.port
		return parent.lobby, true
	}
	if a.snapshot != nil && a.snapshot.ExpiresAt.After(time.Now()) {
		for _, lobby := range a.snapshot.Lobbies {
			if lobby.ID == r.lobby && lobby.Host == r.host && lobby.Port == r.port {
				return lobby, true
			}
		}
	}
	return models.RWLobby{}, false
}

func (a *launchAdmission) recordStatus(fields map[string]json.RawMessage) (string, error) {
	var state, id string
	if json.Unmarshal(fields["state"], &state) != nil ||
		(state != "connected" && state != "disconnected" && state != "failed") {
		return "", errControlFrame
	}
	if len(fields) == 4 {
		return "", nil
	}
	if len(fields) != 5 || json.Unmarshal(fields["attempt_id"], &id) != nil || !validCorrelation(id) {
		return "", errControlFrame
	}
	attempt, known := a.attempts[id]
	if !known && state == "failed" {
		// Failure may precede approval; it does not establish an attempt for consent.
		return "", nil
	}
	switch state {
	case "connected":
		if attempt.state != "approved" || a.current != "" {
			return "", errControlFrame
		}
		a.current = id
	default:
		if attempt.state != "approved" && attempt.state != "connected" && attempt.state != "transferred" {
			return "", errControlFrame
		}
		if a.current == id {
			a.current = ""
		}
	}
	ended := ""
	if state == "disconnected" && a.latest == id && attempt.initial &&
		(attempt.state == "approved" || attempt.state == "connected") {
		ended = id
	}
	attempt.state = state
	a.attempts[id] = attempt
	return ended, nil
}
