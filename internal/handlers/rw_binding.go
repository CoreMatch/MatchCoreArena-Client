package handlers

import (
	"context"
	"crypto/rand"
	"errors"
	"strconv"

	"MatchCoreArena-Client/internal/models"
	"MatchCoreArena-Client/internal/rwlaunch"
	"MatchCoreArena-Client/internal/services"

	wails "github.com/wailsapp/wails/v2/pkg/runtime"
)

type rwConsentPrompt struct {
	ctx    context.Context
	id     string
	uid    string
	status models.RWBindingStatus
	answer chan bool
	sent   bool
}

func (h *AppHandler) bindingFlow(pin *services.RWSession) *rwlaunch.BindingFlow {
	return &rwlaunch.BindingFlow{
		Lookup: pin.BindingStatus, Decide: pin.DecideBinding, Cancel: pin.CancelPendingBinding,
		Ask: func(ctx context.Context, status models.RWBindingStatus) bool {
			uid := status.AccountUID
			if uid == 0 {
				var err error
				uid, err = pin.AccountUID(ctx)
				if err != nil {
					h.emitRWBinding("rw:binding-result", "account-unavailable")
					return false
				}
			}
			prompt := &rwConsentPrompt{ctx: ctx, id: rand.Text(), uid: strconv.FormatInt(uid, 10),
				status: status, answer: make(chan bool, 1)}
			return h.askRWBinding(prompt)
		},
		Finish: func(_ context.Context, result string) {
			h.emitRWBinding("rw:binding-result", result)
		},
	}
}

func (h *AppHandler) askRWBinding(prompt *rwConsentPrompt) bool {
	h.rwConsentMu.Lock()
	if prompt.ctx.Err() != nil {
		h.rwConsentMu.Unlock()
		return false
	}
	h.rwConsent = prompt
	h.rwConsentMu.Unlock()
	defer func() {
		h.rwConsentMu.Lock()
		if h.rwConsent == prompt {
			h.rwConsent = nil
		}
		h.rwConsentMu.Unlock()
		h.emitRWBinding("rw:binding-changed")
	}()
	if h.ctx != nil {
		wails.WindowShow(h.ctx)
		wails.WindowUnminimise(h.ctx)
	}
	h.emitRWBinding("rw:binding-changed")
	select {
	case answer := <-prompt.answer:
		return answer
	case <-prompt.ctx.Done():
		return false
	}
}

func (h *AppHandler) GetRWBindingPrompt() map[string]any {
	h.rwConsentMu.Lock()
	defer h.rwConsentMu.Unlock()
	p := h.rwConsent
	if p == nil || p.sent || p.ctx.Err() != nil {
		return nil
	}
	return map[string]any{"id": p.id, "account_uid": p.uid, "lobby": p.status.LobbyLabel,
		"game_name": p.status.GameName, "identity_ref": p.status.IdentityRef}
}

func (h *AppHandler) AnswerRWBindingPrompt(id string, confirm bool) error {
	h.rwConsentMu.Lock()
	defer h.rwConsentMu.Unlock()
	p := h.rwConsent
	if p == nil || p.id != id || p.sent || p.ctx.Err() != nil {
		return errors.New("this Rusted Warfare binding prompt is no longer active")
	}
	p.sent = true
	p.answer <- confirm
	return nil
}

func (h *AppHandler) emitRWBinding(name string, data ...any) {
	if h.ctx != nil {
		wails.EventsEmit(h.ctx, name, data...)
	}
}
