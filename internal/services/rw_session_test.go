package services

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"MatchCoreArena-Client/internal/models"
)

func TestRWApprovalCannotFollowAccountSwitch(t *testing.T) {
	headers := make(chan string, 2)
	canceled := make(chan struct{})
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		headers <- r.Header.Get("Authorization")
		if r.Header.Get("Authorization") == "Bearer account-a" {
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-ctx.Done():
			}
			return
		}
		io.WriteString(w, `{"success":true,"data":null}`)
	}))
	defer server.Close()
	api := NewAPIService(server.URL)
	rw := NewRWService(api)
	if _, err := rw.PinSession(); err == nil {
		t.Fatal("empty session was accepted")
	}
	api.SetToken("account-a")
	first, err := rw.PinSession()
	if err != nil {
		t.Fatal(err)
	}
	api.SetToken("account-a")
	if first.Context().Err() != nil {
		t.Fatal("installing the same credential invalidated its launch")
	}
	nonce := strings.Repeat("A", 43)
	lobby := models.RWLobby{ID: "mca-a", Host: "arena.example.invalid", Port: 5123}
	done := make(chan error, 1)
	go func() { done <- first.ApproveConnection(ctx, nonce, nonce, nonce, lobby, "") }()
	select {
	case header := <-headers:
		if header != "Bearer account-a" {
			t.Fatalf("unexpected authorization: %q", header)
		}
	case <-ctx.Done():
		t.Fatal("approval did not start")
	}
	api.SetToken("account-b")
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("in-flight approval was not canceled: %v", err)
	}
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("HTTP request did not observe cancellation")
	}
	if _, err := first.BindingStatus(ctx, nonce, nonce); !errors.Is(err, context.Canceled) {
		t.Fatalf("old launch could still look up binding: %v", err)
	}
	if _, err := first.DecideBinding(ctx, nonce, nonce, "confirm"); !errors.Is(err, context.Canceled) {
		t.Fatalf("old launch could still decide binding: %v", err)
	}
	second, err := rw.PinSession()
	if err != nil || second.Context().Err() != nil || first.Context().Err() == nil {
		t.Fatal("new credentials did not create an independent session")
	}
	select {
	case header := <-headers:
		t.Fatalf("old launch reached the network with %q", header)
	default:
	}
}

func TestLogoutRevokesRWSessionBeforeHTTPResult(t *testing.T) {
	header := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header <- r.Header.Get("Authorization")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	api := NewAPIService(server.URL)
	api.SetToken("original-session")
	rw := NewRWService(api)
	pin, err := rw.PinSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := NewAuthService(api).Logout(); err == nil {
		t.Fatal("remote logout error was hidden")
	}
	if <-header != "Bearer original-session" {
		t.Fatal("logout did not present the detached credential")
	}
	if !errors.Is(pin.Context().Err(), context.Canceled) {
		t.Fatal("failed remote logout left the local launch active")
	}
	if _, err := rw.PinSession(); err == nil {
		t.Fatal("logout left a credential available for another launch")
	}
}
