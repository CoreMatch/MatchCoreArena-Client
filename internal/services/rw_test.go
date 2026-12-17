package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"MatchCoreArena-Client/internal/models"
)

func TestRWHTTPRejectsRedirectsAndRedactsFailures(t *testing.T) {
	const opaque = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const privateResponse = "private-fixture-credential"
	for _, code := range []int{http.StatusTemporaryRedirect, http.StatusUnauthorized} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			var redirected atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/redirected" {
					redirected.Store(true)
				}
				w.Header().Set("Location", "/redirected")
				w.WriteHeader(code)
				_, _ = fmt.Fprintf(w, `{"success":true,"message":%q,"data":{}}`, privateResponse)
			}))
			defer server.Close()
			api := NewAPIService(server.URL)
			api.SetToken("fixture-token")
			svc := NewRWService(api)
			lobby := models.RWLobby{ID: "mca-a", Host: "lobby.example.net", Port: 5123}
			approvalErr := svc.ApproveConnection(opaque, opaque, opaque, lobby, "")
			_, statusErr := svc.BindingStatus(opaque, opaque)
			_, decisionErr := svc.DecideBinding(opaque, opaque, "confirm")
			_, directoryErr := svc.ListLobbies()
			for _, err := range []error{approvalErr, statusErr, decisionErr, directoryErr} {
				if err == nil {
					t.Fatal("non-success status accepted")
				}
				if strings.Contains(err.Error(), privateResponse) || !strings.Contains(err.Error(), fmt.Sprint(code)) {
					t.Fatal("RW HTTP error exposed the response body or lost its status")
				}
			}
			if redirected.Load() {
				t.Fatal("RW HTTP request followed a redirect")
			}
		})
	}
}

func TestRWBindingAccountFromPendingStatusWithoutProfile(t *testing.T) {
	const opaque = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/rw/bindings/status" || r.Header.Get("Authorization") != "Bearer pinned" {
			t.Errorf("unexpected account lookup: %s", r.URL.Path)
		}
		w.Header().Set("X-Arena-Account-UID", "9223372036854775807")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
			"state": "pending", "expires_at": time.Now().Add(time.Minute), "identity_ref": "ABCD",
			"game_name": "Pilot", "lobby_label": "Arena",
		}})
	}))
	defer server.Close()
	api := NewAPIService(server.URL)
	api.SetToken("pinned")
	pin, err := NewRWService(api).PinSession()
	if err != nil {
		t.Fatal(err)
	}
	status, err := pin.BindingStatus(t.Context(), opaque, opaque)
	if err != nil || status.AccountUID != 9223372036854775807 {
		t.Fatalf("pending account was not read independently of profile: %v, %v", status, err)
	}
}

func TestRWRevokedCredentialCanOnlyCancelWithoutRedirect(t *testing.T) {
	const opaque = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	called := make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/rw/bindings/decision" || r.Header.Get("Authorization") != "Bearer original" {
			t.Errorf("unexpected cleanup request: %s", r.URL.Path)
		}
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["decision"] != "cancel" {
			t.Error("cleanup did not send only the cancel decision")
		}
		called <- struct{}{}
		http.Redirect(w, r, "/must-not-follow", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	api := NewAPIService(server.URL + "/")
	api.SetToken("original")
	pin, err := NewRWService(api).PinSession()
	if err != nil {
		t.Fatal(err)
	}
	api.SetToken("replacement")
	if _, err := pin.DecideBinding(context.Background(), opaque, opaque, "confirm"); err == nil {
		t.Fatal("revoked credential could confirm")
	}
	pin.CancelPendingBinding(t.Context(), opaque, opaque)
	if len(called) != 1 {
		t.Fatal("cleanup did not make exactly one same-origin request")
	}
}

func TestRWServiceListLobbiesIsAnonymousAndValidatesSnapshot(t *testing.T) {
	now := time.Now().UTC()
	snapshot := models.RWLobbySnapshot{
		ObservedAt: now.Add(-time.Second),
		ExpiresAt:  now.Add(14 * time.Second),
		Lobbies: []models.RWLobby{{
			ID: "mca-a", Label: "CoreMatch", Host: "lobby.example.net", Port: 5123,
			Players: 3, Capacity: 10, Version: rwGameVersion,
		}},
	}
	var gotAuthorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != rwDirectoryPath {
			t.Errorf("unexpected directory request: %s %s", r.Method, r.URL.Path)
		}
		gotAuthorization = r.Header.Get("Authorization")
		writeEnvelope(t, w, snapshot)
	}))
	defer server.Close()

	api := NewAPIService(server.URL)
	api.SetToken("must-not-leak")
	got, err := NewRWService(api).ListLobbies()
	if err != nil {
		t.Fatal(err)
	}
	if gotAuthorization != "" {
		t.Fatalf("public directory received Authorization header %q", gotAuthorization)
	}
	if len(got.Lobbies) != 1 || got.Lobbies[0].ID != "mca-a" {
		t.Fatalf("unexpected directory: %+v", got)
	}
}

func TestRWServiceRejectsInvalidSnapshotsAsAWhole(t *testing.T) {
	now := time.Now().UTC()
	valid := models.RWLobbySnapshot{
		ObservedAt: now.Add(-time.Second),
		ExpiresAt:  now.Add(14 * time.Second),
		Lobbies: []models.RWLobby{{
			ID: "mca-a", Label: "CoreMatch", Host: "lobby.example.net", Port: 5123,
			Players: 3, Capacity: 10, Version: rwGameVersion,
		}},
	}
	tests := []struct {
		name   string
		mutate func(*models.RWLobbySnapshot)
	}{
		{"expired", func(s *models.RWLobbySnapshot) { s.ExpiresAt = now }},
		{"future observation", func(s *models.RWLobbySnapshot) { s.ObservedAt = now.Add(time.Second) }},
		{"wrong game version", func(s *models.RWLobbySnapshot) { s.Lobbies[0].Version++ }},
		{"full lobby", func(s *models.RWLobbySnapshot) { s.Lobbies[0].Players = s.Lobbies[0].Capacity }},
		{"IP endpoint", func(s *models.RWLobbySnapshot) { s.Lobbies[0].Host = "203.0.113.1" }},
		{"ambiguous duplicate ID", func(s *models.RWLobbySnapshot) {
			s.Lobbies = append(s.Lobbies, s.Lobbies[0])
		}},
		{"unsafe label", func(s *models.RWLobbySnapshot) { s.Lobbies[0].Label = "Join,now" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			snapshot := valid
			snapshot.Lobbies = append([]models.RWLobby(nil), valid.Lobbies...)
			test.mutate(&snapshot)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeEnvelope(t, w, snapshot)
			}))
			defer server.Close()
			if _, err := NewRWService(NewAPIService(server.URL)).ListLobbies(); err == nil {
				t.Fatal("invalid snapshot was accepted")
			}
		})
	}
}

func TestPublicAPIResponseLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 32)))
	}))
	defer server.Close()
	if _, err := NewAPIService(server.URL).GetPublic("/", 16); err == nil {
		t.Fatal("oversized public response was accepted")
	}
}

func TestRWAuthorizationServiceUsesAuthenticatedEndpoints(t *testing.T) {
	const opaque = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	expiration := time.Now().Add(time.Minute).UTC()
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Authorization") != "Bearer user-token" {
			t.Errorf("expected authenticated request, got %q", r.Header.Get("Authorization"))
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/api/rw/approval":
			if body["attempt_id"] != opaque || body["challenge"] != opaque || body["launch_id"] != opaque ||
				body["lobby_id"] != "mca-a" || body["host"] != "lobby.example.net" || body["port"] != float64(5123) ||
				body["previous_attempt_id"] != opaque {
				t.Errorf("unexpected approval body: %+v", body)
			}
			writeEnvelope(t, w, map[string]any{})
		case "/api/rw/bindings/status":
			if body["attempt_id"] != opaque || body["launch_id"] != opaque {
				t.Errorf("unexpected binding lookup body: %+v", body)
			}
			writeEnvelope(t, w, models.RWBindingStatus{
				State: "pending", ExpiresAt: expiration, IdentityRef: "AB12CD34",
				GameName: "Player", LobbyLabel: "CoreMatch",
			})
		case "/api/rw/bindings/decision":
			if body["decision"] != "confirm" {
				t.Errorf("unexpected decision body: %+v", body)
			}
			writeEnvelope(t, w, models.RWBindingStatus{State: "confirmed"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	api := NewAPIService(server.URL)
	api.SetToken("user-token")
	svc := NewRWService(api)
	lobby := models.RWLobby{ID: "mca-a", Host: "lobby.example.net", Port: 5123}
	if err := svc.ApproveConnection(opaque, opaque, opaque, lobby, opaque); err != nil {
		t.Fatal(err)
	}
	status, err := svc.BindingStatus(opaque, opaque)
	if err != nil || status.State != "pending" || status.IdentityRef != "AB12CD34" {
		t.Fatalf("unexpected pending binding status: %+v, %v", status, err)
	}
	status, err = svc.DecideBinding(opaque, opaque, "confirm")
	if err != nil || status.State != "confirmed" {
		t.Fatalf("unexpected decision result: %+v, %v", status, err)
	}
	if requests != 3 {
		t.Fatalf("received %d requests, want 3", requests)
	}
}

func writeEnvelope(t *testing.T, w http.ResponseWriter, data any) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"success": true, "data": data})
	if err != nil {
		t.Fatal(err)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintln(w, string(raw))
}
