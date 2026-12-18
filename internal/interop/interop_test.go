package interop

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestValidHost(t *testing.T) {
	valid := []string{"bw.match.local", "example.com", "a", "127.0.0.1", "::1"}
	for _, h := range valid {
		if !validHost(h) {
			t.Errorf("expected %q to be valid", h)
		}
	}
	invalid := []string{"", "bad host", "host;rm", "https://x", "a/b", strings.Repeat("a", 254), "host%20"}
	for _, h := range invalid {
		if validHost(h) {
			t.Errorf("expected %q to be invalid", h)
		}
	}
}

func TestNewUUIDShape(t *testing.T) {
	u := newUUID()
	if len(u) != 36 {
		t.Fatalf("unexpected uuid length: %q", u)
	}
	if u[14] != '4' {
		t.Fatalf("expected version 4, got %q", u)
	}
}

type capture struct{ payload HandoffPayload }

func (c *capture) Deliver(id string, body []byte) error { return json.Unmarshal(body, &c.payload) }
func TestDelivery(t *testing.T) {
	var c capture
	info := MatchInfo{MatchID: 1, MatchType: "1v1"}
	if s, _ := Send(&c, info, GameServer{}); s.State != StateMissingConfig {
		t.Fatal(s)
	}
	info.ServerHost = "bw.example.com"
	info.ServerPort = 25565
	s, err := Send(&c, info, GameServer{"other", 33})
	if err != nil || s.State != StateDelivered || c.payload.Match.JoinTarget.Host != info.ServerHost {
		t.Fatal(s, err)
	}
	info.GroupID = 42
	info.ProfileUUID = "profile"
	if _, err = Send(&c, info, GameServer{}); err == nil {
		t.Fatal("no expiry")
	}
	info.ExpiresAt = time.Now().Add(time.Minute).Format(time.RFC3339)
	s, err = Send(&c, info, GameServer{})
	if err != nil || s.HandoffID != c.payload.HandoffID || c.payload.Match.ProfileUUID != "profile" || c.payload.Match.MatchID != "g-42" {
		t.Fatal(s, err)
	}
}
