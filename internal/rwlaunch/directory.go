package rwlaunch

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"MatchCoreArena-Client/internal/models"
)

const (
	directoryBudget = 5 * time.Second
	maxRequestIDs   = 65536
)

type lobbyReader func(context.Context) (*models.RWLobbySnapshot, error)

type approveConnection func(context.Context, string, string, string, models.RWLobby, string) error

type bindingObserver func(context.Context, string, string, models.RWLobby) bool

// serveChannel handles requests for one authenticated launch. approve must
// belong to the same pinned login as the process context.
func (p *enhancedProcess) serveChannel(list lobbyReader, approve approveConnection) error {
	ctx := p.ctx
	defer p.channel.Close()
	stop := context.AfterFunc(ctx, func() { p.channel.Close() })
	defer stop()
	seen := make(map[string]struct{})
	admission := launchAdmission{attempts: make(map[string]launchAttempt)}
	var dispatchMu sync.Mutex
	stopBinding := func() {}
	defer func() { stopBinding() }()
	observe := func(attempt string) {
		stopBinding()
		if attempt == "" || p.binding == nil {
			return
		}
		bindingCtx, cancel := context.WithCancel(ctx)
		stopBinding = cancel
		lobby := admission.attempts[attempt].lobby
		go func() {
			if !p.binding(bindingCtx, attempt, p.launchID, lobby) {
				return
			}
			refresh, cancel := context.WithTimeout(bindingCtx, directoryBudget)
			defer cancel()
			snapshot, err := list(refresh)
			dispatchMu.Lock()
			defer dispatchMu.Unlock()
			if err != nil || refresh.Err() != nil || !admission.canRetry(attempt, lobby, snapshot) {
				return
			}
			admission.retrySent = true
			if p.channel.SetWriteDeadline(time.Now().Add(directoryBudget)) != nil ||
				writeControlFrame(p.channel, map[string]any{
					"v": 1, "type": "connection.retry", "attempt_id": attempt,
					"lobby_id": lobby.ID, "host": lobby.Host, "port": lobby.Port,
				}) != nil {
				_ = p.channel.Close()
			}
		}()
	}
	for {
		fields, deadline, err := nextRequest(p.channel)
		if errors.Is(err, io.EOF) || ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		var id string
		if json.Unmarshal(fields["request_id"], &id) != nil || !validCorrelation(id) {
			return errControlFrame
		}
		if _, exists := seen[id]; exists || len(seen) >= maxRequestIDs {
			return errControlFrame
		}
		seen[id] = struct{}{}
		dispatchMu.Lock()
		err = p.channel.SetWriteDeadline(deadline)
		if err == nil {
			err = p.dispatch(ctx, deadline, id, fields, list, approve, &admission, observe)
		}
		dispatchMu.Unlock()
		if err != nil {
			return err
		}
	}
}

func (p *enhancedProcess) dispatch(ctx context.Context, deadline time.Time, id string,
	fields map[string]json.RawMessage, list lobbyReader, approve approveConnection, state *launchAdmission, observe func(string),
) error {
	call, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	switch {
	case len(fields) == 3 && isControlType(fields, "lobbies.read"):
		snapshot, err := respondWithDirectory(call, p.channel, id, list)
		state.snapshot = snapshot
		return err
	case approve != nil && isControlType(fields, "connection.approve"):
		request, err := readApproval(fields)
		if err != nil {
			return err
		}
		code := state.approve(call, p.launchID, request, approve)
		if call.Err() != nil {
			return call.Err()
		}
		if code == "" {
			observe("")
		}
		return writeResult(p.channel, "connection.result", id, code)
	case approve != nil && isControlType(fields, "game.status"):
		ended, err := state.recordStatus(fields)
		if err != nil {
			return err
		}
		if err := writeResult(p.channel, "game.status.result", id, ""); err != nil {
			return err
		}
		if ended != "" && state.current == "" {
			observe(ended)
		}
		return nil
	default:
		return errControlFrame
	}
}

func nextRequest(conn net.Conn) (map[string]json.RawMessage, time.Time, error) {
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		return nil, time.Time{}, err
	}
	var first [1]byte
	if _, err := io.ReadFull(conn, first[:]); err != nil {
		return nil, time.Time{}, err
	}
	deadline := time.Now().Add(directoryBudget)
	if err := conn.SetReadDeadline(deadline); err != nil {
		return nil, time.Time{}, err
	}
	fields, err := readControlObject(io.MultiReader(bytes.NewReader(first[:]), conn))
	return fields, deadline, err
}

func validCorrelation(id string) bool {
	if len(id) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(id)
	return err == nil && len(decoded) == 32
}

func respondWithDirectory(call context.Context, conn net.Conn, id string, list lobbyReader) (*models.RWLobbySnapshot, error) {
	snapshot, err := list(call)
	if call.Err() != nil {
		return nil, call.Err()
	}
	response := map[string]any{"v": 1, "type": "lobbies.result", "request_id": id}
	if err == nil && snapshot != nil {
		response["data"] = snapshot
		if err := writeControlFrame(conn, response); !errors.Is(err, errControlFrame) {
			return snapshot, err
		}
	}
	return nil, writeResult(conn, "lobbies.result", id, "rw_dependency_unavailable")
}

func writeResult(conn net.Conn, kind, id, code string) error {
	response := map[string]any{"v": 1, "type": kind, "request_id": id}
	if code != "" {
		response["error"] = code
	}
	return writeControlFrame(conn, response)
}
