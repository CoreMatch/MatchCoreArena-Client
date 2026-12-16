package rwlaunch

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"MatchCoreArena-Client/internal/models"
)

const (
	directoryBudget = 5 * time.Second
	maxRequestIDs   = 65536
)

type lobbyReader func(context.Context) (*models.RWLobbySnapshot, error)

// serveDirectory handles the anonymous refresh operation for one authenticated
// game. No other operation is dispatched until admission handlers are wired.
func (p *enhancedProcess) serveDirectory(list lobbyReader) error {
	ctx := p.ctx
	defer p.channel.Close()
	stop := context.AfterFunc(ctx, func() { p.channel.Close() })
	defer stop()
	seen := make(map[string]struct{})
	for {
		fields, deadline, err := nextRequest(p.channel)
		if errors.Is(err, io.EOF) || ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		var id string
		if len(fields) != 3 || !isControlType(fields, "lobbies.read") ||
			json.Unmarshal(fields["request_id"], &id) != nil || !validCorrelation(id) {
			return errControlFrame
		}
		if _, exists := seen[id]; exists || len(seen) >= maxRequestIDs {
			return errControlFrame
		}
		seen[id] = struct{}{}
		if err := respondWithDirectory(ctx, p.channel, deadline, id, list); err != nil {
			return err
		}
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
	if err := conn.SetDeadline(deadline); err != nil {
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

func respondWithDirectory(ctx context.Context, conn net.Conn, deadline time.Time, id string, list lobbyReader) error {
	call, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	snapshot, err := list(call)
	if err := call.Err(); err != nil {
		return err
	}
	response := map[string]any{"v": 1, "type": "lobbies.result", "request_id": id}
	if err == nil && snapshot != nil {
		response["data"] = snapshot
		if err := writeControlFrame(conn, response); !errors.Is(err, errControlFrame) {
			return err
		}
		delete(response, "data")
	}
	response["error"] = "rw_dependency_unavailable"
	return writeControlFrame(conn, response)
}
