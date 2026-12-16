package rwlaunch

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"MatchCoreArena-Client/internal/models"
)

func TestBindingFlowDecisionAndReconciliation(t *testing.T) {
	lobby := models.RWLobby{ID: "mca-a", Label: "Arena Alpha"}
	for _, tc := range []struct {
		name, outcome string
		answer        bool
		revoke        bool
		lost          bool
		lookupState   string
		want          []string
	}{
		{"confirm", "confirmed", true, false, false, "", []string{"lookup", "ask", "confirm", "confirmed"}},
		{"cancel", "cancelled", false, false, false, "", []string{"lookup", "ask", "cancel", "cancelled"}},
		{"revoked", "", true, true, false, "", []string{"lookup", "ask", "cleanup"}},
		{"reconciled", "confirmed", true, false, true, "confirmed", []string{"lookup", "ask", "confirm", "lookup", "confirmed"}},
		{"repeat confirm", "confirmed", true, false, true, "pending", []string{"lookup", "ask", "confirm", "lookup", "confirm", "confirmed"}},
		{"repeat cancel", "cancelled", false, false, true, "pending", []string{"lookup", "ask", "cancel", "lookup", "cancel", "cancelled"}},
		{"uncertain", "unverified", true, false, true, "pending", []string{"lookup", "ask", "confirm", "lookup", "confirm", "unverified"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, revoke := context.WithCancel(t.Context())
			defer revoke()
			attempt, launch := newCorrelation(), newCorrelation()
			check := func(gotAttempt, gotLaunch string) {
				if gotAttempt != attempt || gotLaunch != launch {
					t.Fatal("binding changed its correlation")
				}
			}
			lookups, decisions := 0, 0
			var calls []string
			b := BindingFlow{
				Lookup: func(_ context.Context, a, l string) (*models.RWBindingStatus, error) {
					check(a, l)
					calls = append(calls, "lookup")
					lookups++
					if lookups > 1 {
						return &models.RWBindingStatus{State: tc.lookupState}, nil
					}
					return &models.RWBindingStatus{State: "pending", LobbyLabel: lobby.Label,
						ExpiresAt: time.Now().Add(time.Minute)}, nil
				},
				Ask: func(prompt context.Context, status models.RWBindingStatus) bool {
					calls = append(calls, "ask")
					if deadline, ok := prompt.Deadline(); !ok || !deadline.Equal(status.ExpiresAt) {
						t.Fatal("prompt did not inherit binding expiry")
					}
					if tc.revoke {
						revoke()
					}
					return tc.answer
				},
				Decide: func(_ context.Context, a, l, decision string) (*models.RWBindingStatus, error) {
					check(a, l)
					calls = append(calls, decision)
					decisions++
					if tc.lost && (decisions == 1 || tc.outcome == "unverified") {
						return nil, errors.New("lost decision response")
					}
					return &models.RWBindingStatus{State: tc.outcome}, nil
				},
				Cancel: func(cleanup context.Context, a, l string) {
					check(a, l)
					if cleanup.Err() != nil {
						t.Fatal("best-effort cleanup incorrectly inherited launch cancellation")
					}
					calls = append(calls, "cleanup")
				},
				Finish: func(_ context.Context, result string) { calls = append(calls, result) },
			}
			if got := b.observe(ctx, attempt, launch, lobby); got != (tc.outcome == "confirmed") {
				t.Fatalf("unexpected retry permission: %v", got)
			}
			if !slices.Equal(calls, tc.want) {
				t.Fatalf("got %v, want %v", calls, tc.want)
			}
		})
	}
}
