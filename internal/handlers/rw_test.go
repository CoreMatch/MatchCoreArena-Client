package handlers

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"MatchCoreArena-Client/internal/config"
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
