package rwlaunch

import (
	"context"
	"time"

	"MatchCoreArena-Client/internal/models"
)

// BindingFlow uses only the credential pinned to the launch. Ask cannot
// choose the account, attempt, launch, or network destination.
type BindingFlow struct {
	Lookup func(context.Context, string, string) (*models.RWBindingStatus, error)
	Decide func(context.Context, string, string, string) (*models.RWBindingStatus, error)
	Cancel func(context.Context, string, string)
	Ask    func(context.Context, models.RWBindingStatus) bool
	Finish func(context.Context, string)
}

func (b *BindingFlow) observe(ctx context.Context, attempt, launch string, lobby models.RWLobby) bool {
	if b == nil || b.Lookup == nil || b.Decide == nil || b.Ask == nil {
		return false
	}
	query, stop := context.WithTimeout(ctx, 5*time.Second)
	status := b.findPending(query, attempt, launch)
	stop()
	if status == nil {
		return false
	}
	cleanup := func() {
		if b.Cancel != nil {
			call, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			b.Cancel(call, attempt, launch)
		}
	}
	if status.LobbyLabel != lobby.Label || ctx.Err() != nil {
		cleanup()
		return false
	}
	prompt, dismiss := context.WithDeadline(ctx, status.ExpiresAt)
	confirm := b.Ask(prompt, *status)
	if prompt.Err() != nil {
		dismiss()
		cleanup()
		return false
	}
	dismiss()
	deadline := minDeadline(time.Now().Add(5*time.Second), status.ExpiresAt)
	call, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if call.Err() != nil {
		cleanup()
		return false
	}
	decision, expected := "cancel", "cancelled"
	if confirm {
		decision, expected = "confirm", "confirmed"
	}
	result, err := b.Decide(call, attempt, launch, decision)
	if (err != nil || result == nil) && ctx.Err() == nil {
		reconcile, end := context.WithDeadline(ctx, minDeadline(time.Now().Add(5*time.Second), status.ExpiresAt))
		result, err = b.Lookup(reconcile, attempt, launch)
		// A pending result may mean Cascade committed but its reply was lost.
		// Replay only the exact decision, never the game connection.
		if err == nil && result != nil && result.State == "pending" && reconcile.Err() == nil {
			result, err = b.Decide(reconcile, attempt, launch, decision)
		}
		end()
	}
	outcome := "unverified"
	if err == nil && result != nil {
		switch result.State {
		case expected, "expired", "conflict":
			outcome = result.State
		}
	}
	if b.Finish != nil && ctx.Err() == nil {
		b.Finish(ctx, outcome)
	}
	return confirm && outcome == "confirmed" && ctx.Err() == nil
}

func (b *BindingFlow) findPending(ctx context.Context, attempt, launch string) *models.RWBindingStatus {
	for ctx.Err() == nil {
		status, err := b.Lookup(ctx, attempt, launch)
		if err != nil || status == nil {
			return nil
		}
		if status.State == "pending" && status.ExpiresAt.After(time.Now()) {
			return status
		}
		if status.State != "waiting" {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(250 * time.Millisecond):
		}
	}
	return nil
}

func minDeadline(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
