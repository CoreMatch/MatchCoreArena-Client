package services

import (
	"MatchCoreArena-Client/internal/models"
	"encoding/json"
	"errors"
	ipc "github.com/CoreMatch/SamuelClient/desktopipc"
	"net/http"
	"net/http/httptest"
	"testing"
)

// envelope 构造服务端成功响应体。
func envelope(t *testing.T, data any) []byte {
	t.Helper()
	body, err := json.Marshal(models.SuccessEnvelope{Success: true, Message: "ok", Data: data})
	if err != nil {
		t.Fatalf("failed to marshal envelope: %v", err)
	}
	return body
}

func TestAPIServiceSendsBearerToken(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write(envelope(t, nil))
	}))
	defer server.Close()

	api := testAPI(server.URL)

	if _, err := api.Get("/api/users/me"); err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if gotAuth != "Bearer test-token" {
		t.Fatalf("expected Bearer test-token, got %q", gotAuth)
	}
}

func TestAPIServiceErrorStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"success":false,"message":"unauthorized"}`))
	}))
	defer server.Close()

	api := testAPI(server.URL)
	if _, err := api.Get("/api/users/me"); err == nil {
		t.Fatal("expected error for 401 response, got nil")
	}
}

func TestMatchServiceGetMyMatches(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/matches/me" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.URL.Query().Get("page_num") != "1" || r.URL.Query().Get("page_size") != "20" {
			t.Errorf("unexpected query %s", r.URL.RawQuery)
		}
		w.Write(envelope(t, []models.Match{{
			ID: 7, MatchType: "1v1", Source: "virtual",
			SelfSummary: &models.SelfSummary{
				TeamID: "A", IsWinner: true, RankScoreDelta: 12, RankScoreAfter: 1012,
			},
		}}))
	}))
	defer server.Close()

	svc := NewMatchService(testAPI(server.URL))
	matches, err := svc.GetMyMatches(1, 20)
	if err != nil {
		t.Fatalf("GetMyMatches failed: %v", err)
	}
	if len(matches) != 1 || matches[0].ID != 7 || matches[0].MatchType != "1v1" {
		t.Fatalf("unexpected matches: %+v", matches)
	}
	ss := matches[0].SelfSummary
	if ss == nil || ss.TeamID != "A" || !ss.IsWinner || ss.IsDraw || ss.RankScoreDelta != 12 || ss.RankScoreAfter != 1012 {
		t.Fatalf("unexpected self summary: %+v", ss)
	}
}

func TestMatchServiceGetMatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/matches/42" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write(envelope(t, models.Match{
			ID:           42,
			WinnerTeamID: "A",
			Participants: []models.ParticipantDetail{{UID: 1, TeamID: "A", IsWinner: true, RankScoreBefore: 1000, RankScoreDelta: 12}},
		}))
	}))
	defer server.Close()

	svc := NewMatchService(testAPI(server.URL))
	match, err := svc.GetMatch(42)
	if err != nil {
		t.Fatalf("GetMatch failed: %v", err)
	}
	if match.ID != 42 || len(match.Participants) != 1 || match.Participants[0].RankScoreDelta != 12 {
		t.Fatalf("unexpected match: %+v", match)
	}
}

func TestRankingServiceGetTopRankings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/rankings/1v1" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.URL.Query().Get("limit") != "50" || r.URL.Query().Get("season") != "2" {
			t.Errorf("unexpected query %s", r.URL.RawQuery)
		}
		w.Write(envelope(t, map[string]any{
			"rankings":    []models.Ranking{{ID: 1, UserUID: 9, Score: 1500, RankPosition: 1, Season: 2}},
			"total_count": 42,
		}))
	}))
	defer server.Close()

	svc := NewRankingService(testAPI(server.URL))
	top, err := svc.GetTopRankings("1v1", 50, 2)
	if err != nil {
		t.Fatalf("GetTopRankings failed: %v", err)
	}
	if len(top.Rankings) != 1 || top.Rankings[0].Score != 1500 || top.Rankings[0].RankPosition != 1 {
		t.Fatalf("unexpected rankings: %+v", top)
	}
	if top.TotalCount != 42 {
		t.Fatalf("expected total_count 42, got %d", top.TotalCount)
	}
}

func TestRankingServiceGetTopRankingsLegacyArray(t *testing.T) {
	// Backwards-compat: older servers send a bare array instead of the
	// new {rankings, total_count} envelope.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(envelope(t, []models.Ranking{{ID: 5, Score: 900, RankPosition: 7}}))
	}))
	defer server.Close()

	svc := NewRankingService(testAPI(server.URL))
	top, err := svc.GetTopRankings("1v1", 100, 1)
	if err != nil {
		t.Fatalf("GetTopRankings legacy failed: %v", err)
	}
	if len(top.Rankings) != 1 || top.Rankings[0].Score != 900 {
		t.Fatalf("unexpected legacy rankings: %+v", top)
	}
}

func TestRankingServiceGetMyRanking(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/rankings/me" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write(envelope(t, models.Ranking{UserUID: 42, RankPosition: 3, Score: 1200}))
	}))
	defer server.Close()

	svc := NewRankingService(testAPI(server.URL))
	ranking, err := svc.GetMyRanking("2v2", 1)
	if err != nil {
		t.Fatalf("GetMyRanking failed: %v", err)
	}
	if ranking.RankPosition != 3 || ranking.Score != 1200 {
		t.Fatalf("unexpected ranking: %+v", ranking)
	}
}

func TestFriendServiceGetFriends(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/friends" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write(envelope(t, []models.Friend{{ID: 1, UserUID: 1001, FriendUID: 2001, Status: 1}}))
	}))
	defer server.Close()

	svc := NewFriendService(testAPI(server.URL))
	friends, err := svc.GetFriends()
	if err != nil {
		t.Fatalf("GetFriends failed: %v", err)
	}
	if len(friends) != 1 || friends[0].UserUID != 1001 || friends[0].FriendUID != 2001 || friends[0].Status != 1 {
		t.Fatalf("unexpected friends: %+v", friends)
	}
}

func TestUserServiceGetCurrentUser(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/users/me" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write(envelope(t, models.User{UID: 7, Level: 5, Experience: 320, RankScore: 1100, WinsCount: 3}))
	}))
	defer server.Close()

	svc := NewUserService(testAPI(server.URL))
	user, err := svc.GetCurrentUser()
	if err != nil {
		t.Fatalf("GetCurrentUser failed: %v", err)
	}
	if user.UID != 7 || user.Level != 5 || user.RankScore != 1100 || user.WinsCount != 3 {
		t.Fatalf("unexpected user: %+v", user)
	}
}

func TestMatchmakingServiceJoinSolo(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/matchmaking/join" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("failed to decode join body: %v", err)
		}
		if body["match_type"] != "1v1" || body["profile_uuid"] != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
			t.Errorf("unexpected join body: %v", body)
		}
		if _, present := body["party_members"]; present {
			t.Errorf("solo join must not send party_members: %v", body)
		}
		w.Write(envelope(t, []models.QueueEntry{{UID: 1, MatchType: "1v1", RankScore: 1000, EnqueuedAt: "2026-11-06T10:00:00Z"}}))
	}))
	defer server.Close()

	svc := NewMatchmakingService(testAPI(server.URL))
	entries, err := svc.Join("1v1", nil)
	if err != nil {
		t.Fatalf("Join failed: %v", err)
	}
	if len(entries) != 1 || entries[0].UID != 1 || entries[0].MatchType != "1v1" {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

func TestMatchmakingServiceJoinParty(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MatchType    string   `json:"match_type"`
			PartyMembers []string `json:"party_members"`
			ProfileUUID  string   `json:"profile_uuid"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("failed to decode join body: %v", err)
		}
		if body.MatchType != "2v2" || body.ProfileUUID != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" || len(body.PartyMembers) != 3 ||
			body.PartyMembers[0] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ||
			body.PartyMembers[1] != "aaaa" || body.PartyMembers[2] != "bbbb" {
			t.Errorf("unexpected join body: %+v", body)
		}
		w.Write(envelope(t, []models.QueueEntry{
			{UID: 1, MatchType: "2v2", PartyID: 9, EnqueuedAt: "2026-11-06T10:00:00Z"},
			{UID: 2, MatchType: "2v2", PartyID: 9, EnqueuedAt: "2026-11-06T10:00:00Z"},
		}))
	}))
	defer server.Close()

	svc := NewMatchmakingService(testAPI(server.URL))
	entries, err := svc.Join("2v2", []string{"aaaa", "bbbb"})
	if err != nil {
		t.Fatalf("Join failed: %v", err)
	}
	if len(entries) != 2 || entries[0].PartyID != 9 || entries[1].PartyID != 9 {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

func TestMatchmakingServiceAcceptInviteSendsSelectedProfile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/matchmaking/invites/42/accept" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			ProfileUUID string `json:"profile_uuid"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("failed to decode accept body: %v", err)
		}
		if body.ProfileUUID != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
			t.Errorf("profile_uuid = %q, want selected profile", body.ProfileUUID)
		}
		w.Write(envelope(t, models.PartyInvite{ID: 42, Status: "accepted", ProfileUUID: body.ProfileUUID}))
	}))
	defer server.Close()

	svc := NewMatchmakingService(testAPI(server.URL))
	inv, err := svc.AcceptInvite(42)
	if err != nil {
		t.Fatalf("AcceptInvite failed: %v", err)
	}
	if inv == nil || inv.ProfileUUID != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("unexpected invite: %+v", inv)
	}
}

func TestMatchmakingServiceJoinMapsProfileRequired(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, present := body["profile_uuid"]; present {
			t.Errorf("missing SC selection must not send a forged profile: %v", body)
		}
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"success":false,"message":"select a Minecraft profile","code":"mca_bedwars_profile_required","error":"mca_bedwars_profile_required"}`))
	}))
	defer server.Close()

	api := testAPI(server.URL)
	api.CurrentSession().peer.(*testPeer).profileErr = ipc.ErrProfile
	svc := NewMatchmakingService(api)
	if _, err := svc.Join("1v1", nil); !errors.Is(err, ipc.ErrProfile) {
		t.Fatalf("err = %v, want ipc.ErrProfile", err)
	}
}

func TestPartyRosterAddsSelfAndDeduplicates(t *testing.T) {
	roster, err := partyRoster("aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
		[]string{"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"})
	if err != nil {
		t.Fatal(err)
	}
	if len(roster) != 2 || roster[0] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || roster[1] != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("roster = %v", roster)
	}
}

func TestMatchmakingServiceLeave(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/matchmaking/leave" || r.Method != http.MethodDelete {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Write(envelope(t, nil))
	}))
	defer server.Close()

	svc := NewMatchmakingService(testAPI(server.URL))
	if err := svc.Leave(); err != nil {
		t.Fatalf("Leave failed: %v", err)
	}
}

func TestMatchmakingServiceStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/matchmaking/status" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write(envelope(t, models.MatchmakingStatus{
			InQueue:    true,
			QueueEntry: &models.QueueEntry{UID: 1, MatchType: "1v1", RankScore: 1000, EnqueuedAt: "2026-11-06T10:00:00Z"},
			RecentGroups: []models.FormedGroup{{
				GroupID:   7,
				MatchType: "1v1",
				FormedAt:  "2026-11-06T09:00:00Z",
				Members:   []models.GroupMember{{UID: 1, TeamID: "A", RankScore: 1000}, {UID: 2, TeamID: "B", RankScore: 1010}},
				// contract 1.10.0 room layer: reserved room plus the bound
				// sub-server address travel with the formed group.
				Room:       "arena-1",
				JoinTarget: &models.GroupJoinTarget{Host: "10.0.0.5", Port: 25566},
			}},
			QueueStats: models.QueueStats{Players: 12, Parties: 3, AverageWaitSeconds: 84},
		}))
	}))
	defer server.Close()

	svc := NewMatchmakingService(testAPI(server.URL))
	status, err := svc.Status()
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if !status.InQueue || status.QueueEntry == nil || status.QueueEntry.MatchType != "1v1" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if len(status.RecentGroups) != 1 || status.RecentGroups[0].GroupID != 7 || len(status.RecentGroups[0].Members) != 2 {
		t.Fatalf("unexpected recent groups: %+v", status.RecentGroups)
	}
	group := status.RecentGroups[0]
	if group.Room != "arena-1" {
		t.Errorf("recent group room = %q, want arena-1 (contract 1.10.0 room layer)", group.Room)
	}
	if group.JoinTarget == nil || group.JoinTarget.Host != "10.0.0.5" || group.JoinTarget.Port != 25566 {
		t.Errorf("unexpected recent group join_target: %+v", group.JoinTarget)
	}
	if status.QueueStats.Players != 12 || status.QueueStats.Parties != 3 || status.QueueStats.AverageWaitSeconds != 84 {
		t.Fatalf("unexpected queue stats: %+v", status.QueueStats)
	}
}

func TestRankingServiceGetMyRankingNotFound(t *testing.T) {
	// Server's typed 404 mca_ranking_not_found is the new "unranked" empty
	// state — swallowed into (nil, nil), not surfaced as a fault.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"success":false,"message":"not found","code":"mca_ranking_not_found","error":"mca_ranking_not_found","meta":{"request_id":"x"}}`))
	}))
	defer server.Close()

	svc := NewRankingService(testAPI(server.URL))
	ranking, err := svc.GetMyRanking("1v1", 1)
	if err != nil {
		t.Fatalf("expected the 404 mca_ranking_not_found to map to an empty result, got error: %v", err)
	}
	if ranking != nil {
		t.Fatalf("expected nil ranking for a missing row, got %+v", ranking)
	}
}

func TestRankingServiceGetMyRankingServerFault(t *testing.T) {
	// A real server fault (500 internal_error) must propagate as an error,
	// not be silently treated as unranked.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"success":false,"message":"internal error","code":"internal_error","error":"internal_error","meta":{"request_id":"x"}}`))
	}))
	defer server.Close()

	svc := NewRankingService(testAPI(server.URL))
	if _, err := svc.GetMyRanking("1v1", 1); err == nil {
		t.Fatal("expected server fault to propagate as error, got nil")
	}
}

func TestRankingServiceGetMyRankingTransportError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	server.Close()

	svc := NewRankingService(testAPI(server.URL))
	if _, err := svc.GetMyRanking("1v1", 1); err == nil {
		t.Fatal("expected transport error, got nil")
	}
}

func TestRankingServiceGetRankingTiers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/rankings/tiers" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write(envelope(t, []models.RankTier{
			{Name: "Bronze", MinScore: 0},
			{Name: "Gold", MinScore: 1400},
		}))
	}))
	defer server.Close()

	svc := NewRankingService(testAPI(server.URL))
	tiers, err := svc.GetRankingTiers()
	if err != nil {
		t.Fatalf("GetRankingTiers failed: %v", err)
	}
	if len(tiers) != 2 || tiers[0].Name != "Bronze" || tiers[1].MinScore != 1400 {
		t.Fatalf("unexpected tiers: %+v", tiers)
	}
}

func TestRankingServiceGetRankingTiersEmpty(t *testing.T) {
	// Unconfigured ladder = empty array, a valid answer (no progress bar),
	// not an error.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(envelope(t, []models.RankTier{}))
	}))
	defer server.Close()

	svc := NewRankingService(testAPI(server.URL))
	tiers, err := svc.GetRankingTiers()
	if err != nil {
		t.Fatalf("GetRankingTiers failed: %v", err)
	}
	if len(tiers) != 0 {
		t.Fatalf("expected empty tiers, got %+v", tiers)
	}
}
