package services

import (
	"context"
	ipc "github.com/CoreMatch/SamuelClient/desktopipc"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testPeer struct {
	ctx        context.Context
	cancel     context.CancelFunc
	calls      atomic.Int32
	subject    string
	profile    ipc.Profile
	profileErr error
}

func (p *testPeer) Context() context.Context { return p.ctx }
func (p *testPeer) Close()                   { p.cancel() }
func (p *testPeer) Subject() string {
	if p.subject != "" {
		return p.subject
	}
	return "owner"
}
func (p *testPeer) Acquire(context.Context) (ipc.Grant, error) {
	p.calls.Add(1)
	return ipc.Grant{Subject: p.Subject(), Token: "test-token", Expires: time.Now().Add(time.Minute)}, nil
}
func (p *testPeer) Reacquire(context.Context) (ipc.Grant, error) {
	p.calls.Add(1)
	return ipc.Grant{Subject: p.Subject(), Token: "replacement", Expires: time.Now().Add(time.Minute)}, nil
}
func (p *testPeer) MinecraftProfile(context.Context) (ipc.Profile, error) {
	if p.profileErr != nil {
		return ipc.Profile{}, p.profileErr
	}
	if p.profile.ID == "" {
		return ipc.Profile{}, ipc.ErrProfile
	}
	return p.profile, nil
}
func (p *testPeer) Handoff(context.Context, string, []byte) error { return nil }
func testAPI(base string) *APIService {
	ctx, cancel := context.WithCancel(context.Background())
	s := NewAPIService(base)
	s.session = &APISession{peer: &testPeer{
		ctx: ctx, cancel: cancel,
		subject: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		profile: ipc.Profile{ID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Name: "Alex"},
	}}
	return s
}

func TestOnlyReplayReadsOnExplicitExpiry(t *testing.T) {
	for _, method := range []string{"GET", "POST"} {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if r.Header.Get("Authorization") == "Bearer test-token" {
				w.WriteHeader(401)
				w.Write([]byte(`{"code":"oauth_token_expired"}`))
			}
		}))
		api := testAPI(server.URL)
		_, err := api.makeAuthenticatedRequest(method, "/", nil)
		if method == "GET" && (err != nil || requests.Load() != 2) || method == "POST" && (err == nil || requests.Load() != 1) {
			t.Fatal(method, err)
		}
		server.Close()
	}
}
func TestSessionLossCancelsRequests(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	api := testAPI(server.URL)
	var wg sync.WaitGroup
	p := api.CurrentSession()
	for range 10 {
		wg.Go(func() {
			if _, err := p.token(""); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if p.peer.(*testPeer).calls.Load() != 1 {
		t.Fatal("duplicate acquisition")
	}
	wg.Go(func() {
		if _, err := api.Get("/"); err == nil {
			t.Error("stale result")
		}
	})
	<-started
	api.Disconnect()
	wg.Wait()
	if _, err := api.Get("/"); err == nil || p.grant.Token != "" {
		t.Fatal("stale session")
	}
}
