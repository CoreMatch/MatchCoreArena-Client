package handlers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"

	"MatchCoreArena-Client/internal/config"
	"MatchCoreArena-Client/internal/models"
	"MatchCoreArena-Client/internal/services"
)

func TestRWBindingAnswerIsLocalAndSingleUse(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	prompt := &rwConsentPrompt{ctx: ctx, id: "current", answer: make(chan bool, 1)}
	h := &AppHandler{rwConsent: prompt}
	if err := h.AnswerRWBindingPrompt("old", true); err == nil {
		t.Fatal("stale dialog could confirm the current prompt")
	}
	if err := h.AnswerRWBindingPrompt("current", false); err != nil {
		t.Fatal(err)
	}
	if <-prompt.answer || h.GetRWBindingPrompt() != nil {
		t.Fatal("cancel did not consume the prompt")
	}
	if err := h.AnswerRWBindingPrompt("current", true); err == nil {
		t.Fatal("consumed prompt could be answered again")
	}
	h.rwConsent = &rwConsentPrompt{ctx: ctx, id: "next", answer: make(chan bool, 1)}
	cancel()
	if err := h.AnswerRWBindingPrompt("next", true); err == nil {
		t.Fatal("revoked launch could confirm a binding")
	}
}

func TestRWBindingPromptRevokedWhenAccountChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := services.NewAPIService("https://arena.example.invalid")
		h := &AppHandler{api: api, rw: services.NewRWService(api)}
		open := func(token string, uid int64) (*services.RWSession, string, <-chan bool) {
			h.SetToken(token)
			pin, err := h.rw.PinSession()
			if err != nil {
				t.Fatal(err)
			}
			reply := make(chan bool, 1)
			flow := h.bindingFlow(pin)
			go func() {
				reply <- flow.Ask(pin.Context(), models.RWBindingStatus{
					AccountUID: uid, LobbyLabel: "Arena Alpha", GameName: "Pilot", IdentityRef: "1234...5678",
				})
			}()
			synctest.Wait()
			prompt := h.GetRWBindingPrompt()
			id, ok := prompt["id"].(string)
			if !ok || id == "" {
				t.Fatal("pending prompt was not exposed to the desktop")
			}
			return pin, id, reply
		}

		first, staleID, firstAnswer := open("account-a", 41)
		if got := h.GetRWBindingPrompt()["account_uid"]; got != "41" {
			t.Fatalf("first prompt showed the wrong account: %v", got)
		}
		h.SetToken("account-b")
		if err := h.AnswerRWBindingPrompt(staleID, true); err == nil {
			t.Fatal("the previous account's dialog was able to confirm after replacement")
		}
		if h.GetRWBindingPrompt() != nil {
			t.Fatal("desktop could still read the old account's prompt")
		}
		if <-firstAnswer {
			t.Fatal("revoking the launch confirmed consent")
		}
		opaque := strings.Repeat("A", 43)
		if _, err := h.bindingFlow(first).Decide(t.Context(), opaque, opaque, "confirm"); !errors.Is(err, context.Canceled) {
			t.Fatalf("old launch could still submit confirmation: %v", err)
		}

		_, currentID, secondAnswer := open("account-b", 42)
		if currentID == staleID || h.GetRWBindingPrompt()["account_uid"] != "42" {
			t.Fatal("new prompt did not have its own identifier and account")
		}
		if err := h.AnswerRWBindingPrompt(staleID, true); err == nil {
			t.Fatal("old dialog could answer the new account's prompt")
		}
		if err := h.AnswerRWBindingPrompt(currentID, true); err != nil || !<-secondAnswer {
			t.Fatalf("the current account could not answer its own prompt: %v", err)
		}
	})
}

func TestRWLaunchDefaultsToOriginal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux launcher")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rustedWarfareLinux.sh"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "game-lib.jar"), []byte("stock"), 0644); err != nil {
		t.Fatal(err)
	}

	api := services.NewAPIService("https://arena.example")
	h := &AppHandler{
		config: &config.Config{RWGameDirectory: dir, ServerURL: "https://arena.example"},
		rw:     services.NewRWService(api),
	}
	if h.GetRWLaunchSettings()["enhanced_enabled"] != false {
		t.Fatal("Enhanced advertised without opt-in")
	}
	if err := h.LaunchRW(true); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("enhanced launch was not gated: %v", err)
	}
	if err := h.LaunchRW(false); err != nil {
		t.Fatalf("Original needs neither adapter nor login: %v", err)
	}
	if err := h.rwProcess.Wait(); err != nil {
		t.Fatal(err)
	}
	h.config.RWEnhancedEnabled = true
	h.config.ServerURL = "http://arena.example"
	if err := h.LaunchRW(true); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("enhanced launch allowed an insecure endpoint: %v", err)
	}
	h.config.ServerURL = "https://arena.example"
	if err := h.LaunchRW(true); err == nil || !strings.Contains(err.Error(), "signed-in") {
		t.Fatalf("enhanced launch allowed a signed-out user: %v", err)
	}
}
