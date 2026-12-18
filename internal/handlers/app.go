package handlers

import (
	"MatchCoreArena-Client/internal/config"
	"MatchCoreArena-Client/internal/interop"
	"MatchCoreArena-Client/internal/services"
	"context"
	"fmt"
	ipc "github.com/CoreMatch/SamuelClient/desktopipc"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"sync"
)

type AppHandler struct {
	ctx    context.Context
	config *config.Config
	cfgMu  sync.Mutex
	api    *services.APIService

	user        *services.UserService
	friend      *services.FriendService
	ranking     *services.RankingService
	match       *services.MatchService
	matchmaking *services.MatchmakingService
}

func NewAppHandler() *AppHandler {
	cfg, _ := config.LoadConfig()
	if cfg == nil {
		cfg = &config.Config{ServerURL: "https://arena.mcnb.dev/"}
	}
	api := services.NewAPIService("https://arena.mcnb.dev/")

	h := &AppHandler{
		config: cfg,
		api:    api,

		user:        services.NewUserService(api),
		friend:      services.NewFriendService(api),
		ranking:     services.NewRankingService(api),
		match:       services.NewMatchService(api),
		matchmaking: services.NewMatchmakingService(api),
	}

	return h
}

func (h *AppHandler) SetContext(ctx context.Context) {
	h.ctx = ctx
}

func (h *AppHandler) Connect() error {
	return h.api.Connect(h.ctx, func() { runtime.EventsEmit(h.ctx, "arena:disconnected") })
}
func (h *AppHandler) Disconnect() { h.api.Disconnect() }

func (h *AppHandler) GetCurrentUser() (interface{}, error) {
	return h.user.GetCurrentUser()
}

// Friend methods
func (h *AppHandler) GetFriends() (interface{}, error) {
	return h.friend.GetFriends()
}

// Ranking methods
func (h *AppHandler) GetTopRankings(rankType string, limit, season int) (interface{}, error) {
	return h.ranking.GetTopRankings(rankType, limit, season)
}

func (h *AppHandler) GetMyRanking(rankType string, season int) (interface{}, error) {
	return h.ranking.GetMyRanking(rankType, season)
}

// GetRankingTiers returns the display-only tier ladder (contract v1.7.0);
// empty array = no tiers configured, no progress bar.
func (h *AppHandler) GetRankingTiers() (interface{}, error) {
	return h.ranking.GetRankingTiers()
}

// Match methods (read-only)
func (h *AppHandler) GetMatch(id int64) (interface{}, error) {
	return h.match.GetMatch(id)
}

func (h *AppHandler) GetMyMatches(pageNum, pageSize int) (interface{}, error) {
	return h.match.GetMyMatches(pageNum, pageSize)
}

// Matchmaking methods (the player's own queue operations)
func (h *AppHandler) JoinMatchmaking(matchType string, partyMembers []string) (interface{}, error) {
	return h.matchmaking.Join(matchType, partyMembers)
}

func (h *AppHandler) LeaveMatchmaking() error {
	return h.matchmaking.Leave()
}

func (h *AppHandler) GetMatchmakingStatus() (interface{}, error) {
	return h.matchmaking.Status()
}

// Party invite methods (contract 1.11.0). The invite flow is a precondition
// for party matchmaking: all non-caller members must have accepted an invite
// from the caller for the same match_type before the caller can put them in
// party_members for join. These methods expose that state machine.

// InviteParty sends party invites for a match type (only pending, no join).
// memberUUIDs must not include the caller; duplicates and unknown UUIDs fail.
func (h *AppHandler) InviteParty(matchType string, memberUUIDs []string) (interface{}, error) {
	return h.matchmaking.Invite(matchType, memberUUIDs)
}

// MyPartyInvites returns invites the user sent or received (newest first, max 50).
func (h *AppHandler) MyPartyInvites() (interface{}, error) {
	return h.matchmaking.MyInvites()
}

// AcceptPartyInvite accepts an incoming invite (terminal state, invitee only).
func (h *AppHandler) AcceptPartyInvite(id int64) (interface{}, error) {
	return h.matchmaking.AcceptInvite(id)
}

// RejectPartyInvite rejects an incoming invite (terminal state, invitee only).
func (h *AppHandler) RejectPartyInvite(id int64) (interface{}, error) {
	return h.matchmaking.RejectInvite(id)
}

// Match handoff methods (INTEROP-SPEC v1 sender side). The handoff never
// carries credentials; it only delivers the settled match summary plus the
// player-configured game server address to SamuelClient on this machine.

// PrepareHandoff starts the handoff delivery for a settled match.
// serverHost/serverPort carry the join_target the arena server attached to
// the formed group (may be empty); the local game-server configuration is
// the fallback.
func (h *AppHandler) PrepareHandoff(matchID int64, matchType, mapName, serverHost string, serverPort int) (interface{}, error) {
	return interop.Send(h.api.CurrentSession(), interop.MatchInfo{MatchID: matchID, MatchType: matchType, MapName: mapName, ServerHost: serverHost, ServerPort: serverPort}, h.currentGameServer())
}

func (h *AppHandler) GetGameServerConfig() (interface{}, error) {
	h.cfgMu.Lock()
	defer h.cfgMu.Unlock()
	return map[string]interface{}{
		"host": h.config.GameServerHost,
		"port": h.config.GameServerPort,
	}, nil
}

func (h *AppHandler) SetGameServerConfig(host string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	h.cfgMu.Lock()
	defer h.cfgMu.Unlock()
	h.config.GameServerHost = host
	h.config.GameServerPort = port
	return config.SaveConfig(h.config)
}

func (h *AppHandler) currentGameServer() interop.GameServer {
	h.cfgMu.Lock()
	defer h.cfgMu.Unlock()
	return interop.GameServer{Host: h.config.GameServerHost, Port: h.config.GameServerPort}
}

func (h *AppHandler) RejoinBedWars(groupID int64) (interface{}, error) {
	session := h.api.CurrentSession()
	if session == nil {
		return nil, ipc.ErrMissing
	}
	entry, err := h.matchmaking.Rejoin(groupID)
	if err != nil {
		return nil, err
	}
	if session != h.api.CurrentSession() {
		return nil, ipc.ErrMissing
	}
	return interop.Send(session, interop.MatchInfo{
		GroupID: entry.GroupID, MatchType: entry.MatchType, ProfileUUID: entry.ProfileUUID,
		ServerHost: entry.PublicJoinTarget.Host, ServerPort: entry.PublicJoinTarget.Port,
		GameVersion: entry.GameVersion, ExpiresAt: entry.ExpiresAt,
	}, interop.GameServer{})
}
