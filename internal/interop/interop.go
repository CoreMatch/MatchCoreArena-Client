// Package interop formats credential-free assignments for the authenticated stream.
package interop

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"
)

const (
	ProtocolVersion    = 1
	bedWarsVersion     = 2
	handoffTTL         = 10 * time.Minute
	StateDelivered     = "delivered"
	StateMissingConfig = "missing_config"
	StateError         = "error"
)

// JoinTarget is where the receiver launches the game into.
type JoinTarget struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	GameVersion string `json:"game_version,omitempty"`
}

// HandoffMatch is the match summary carried by the payload. It never
// contains credentials or tokens (INTEROP-SPEC §5 credential firewall).
type HandoffMatch struct {
	GroupID     int64      `json:"group_id,omitempty"`
	ProfileUUID string     `json:"profile_uuid,omitempty"`
	MatchID     string     `json:"match_id"`
	Mode        string     `json:"mode"`
	MapName     string     `json:"map_name,omitempty"`
	JoinTarget  JoinTarget `json:"join_target"`
}

// HandoffPayload is the INTEROP-SPEC v1 payload.
type HandoffPayload struct {
	Version   int          `json:"version"`
	HandoffID string       `json:"handoff_id"`
	Nonce     string       `json:"nonce"`
	CreatedAt string       `json:"created_at"`
	ExpiresAt string       `json:"expires_at"`
	Match     HandoffMatch `json:"match"`
}

// Status is the delivery state consumed by the frontend.
type Status struct {
	State         string `json:"state"`
	HandoffID     string `json:"handoff_id,omitempty"`
	MatchID       string `json:"match_id,omitempty"`
	Host          string `json:"host,omitempty"`
	Port          int    `json:"port,omitempty"`
	GameReachable bool   `json:"game_reachable"`
	Detail        string `json:"detail,omitempty"`
}

// MatchInfo is everything the sender needs from the settled match.
// ServerHost/ServerPort carry the join_target the arena server attached to
// the formed group (contract v1.6.0); they take precedence over the local
// fallback configuration. Empty values mean "server provided nothing".
type MatchInfo struct {
	GroupID     int64
	ProfileUUID string
	GameVersion string
	ExpiresAt   string
	MatchID     int64
	MatchType   string
	MapName     string
	ServerHost  string
	ServerPort  int
}

// GameServer is the player-configured join target.
type GameServer struct {
	Host string
	Port int
}

func (info MatchInfo) handoffMatchID() string {
	if info.GroupID > 0 {
		return fmt.Sprintf("g-%d", info.GroupID)
	}
	return fmt.Sprintf("m-%d", info.MatchID)
}

type Sender interface{ Deliver(string, []byte) error }

func Send(sender Sender, info MatchInfo, fallback GameServer) (Status, error) {
	srv := GameServer{Host: info.ServerHost, Port: info.ServerPort}
	if info.GroupID == 0 && (!validHost(srv.Host) || srv.Port < 1 || srv.Port > 65535) {
		srv = fallback
	}
	if !validHost(srv.Host) || srv.Port < 1 || srv.Port > 65535 {
		return Status{State: StateMissingConfig, MatchID: info.handoffMatchID()}, nil
	}
	now := time.Now()
	version, expires := ProtocolVersion, now.Add(handoffTTL)
	matchID := info.handoffMatchID()
	if info.GroupID > 0 {
		version = bedWarsVersion
		deadline, err := time.Parse(time.RFC3339, info.ExpiresAt)
		if err != nil || !deadline.After(now) {
			return Status{}, errors.New("BedWars assignment expired")
		}
		if deadline.Before(expires) {
			expires = deadline
		}
	}

	payload := &HandoffPayload{
		Version:   version,
		HandoffID: newUUID(),
		Nonce:     newUUID(),
		CreatedAt: now.Format(time.RFC3339),
		ExpiresAt: expires.Format(time.RFC3339),
		Match: HandoffMatch{
			MatchID:     matchID,
			GroupID:     info.GroupID,
			ProfileUUID: info.ProfileUUID,
			Mode:        info.MatchType,
			MapName:     truncate(info.MapName, 64),
			JoinTarget:  JoinTarget{Host: srv.Host, Port: srv.Port, GameVersion: info.GameVersion},
		},
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return Status{}, err
	}
	if err = sender.Deliver(payload.HandoffID, data); err != nil {
		return Status{}, err
	}
	return Status{State: StateDelivered, HandoffID: payload.HandoffID, MatchID: matchID, Host: srv.Host, Port: srv.Port}, nil
}

var hostNameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// validHost mirrors the receiver's join_target.host gate (INTEROP-SPEC §5):
// an IP literal or an RFC-1123 hostname, ≤253 chars.
func validHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	return hostNameRe.MatchString(strings.ToLower(host))
}

// newUUID returns a random UUIDv4-shaped string (handoff ids and nonces).
func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func truncate(s string, max int) string {
	if len(s) > max {
		return s[:max]
	}
	return s
}
