package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	ipc "github.com/CoreMatch/SamuelClient/desktopipc"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type APIService struct {
	baseURL    string
	httpClient *http.Client
	sessionMu  sync.Mutex
	session    *APISession
}

type peer interface {
	Context() context.Context
	Acquire(context.Context) (ipc.Grant, error)
	Reacquire(context.Context) (ipc.Grant, error)
	MinecraftProfile(context.Context) (ipc.Profile, error)
	Handoff(context.Context, string, []byte) error
	Subject() string
	Close()
}
type APISession struct {
	peer  peer
	mu    sync.Mutex
	grant ipc.Grant
}

var errExpired = errors.New("oauth_token_expired")
var errRejected = errors.New("oauth_invalid_grant")

func NewAPIService(baseURL string) *APIService {
	return &APIService{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (s *APIService) Connect(ctx context.Context, lost func()) error {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	if s.session != nil && s.session.peer.Context().Err() == nil {
		return nil
	}
	conn, err := ipc.Dial(ctx)
	if err != nil {
		return err
	}
	p := &APISession{peer: conn}
	if _, err = p.token(""); err != nil {
		conn.Close()
		return err
	}
	s.session = p
	go func() {
		defer func() {
			s.sessionMu.Lock()
			if s.session == p {
				s.session = nil
				lost()
			}
			s.sessionMu.Unlock()
			p.clear()
		}()
		for {
			p.mu.Lock()
			until := time.Until(p.grant.Expires)
			p.mu.Unlock()
			select {
			case <-conn.Context().Done():
				return
			case <-time.After(until):
				if _, err := p.token(""); err != nil {
					return
				}
			}
		}
	}()
	return nil
}

func (p *APISession) clear() {
	p.peer.Close()
	p.mu.Lock()
	p.grant = ipc.Grant{}
	p.mu.Unlock()
}

func (p *APISession) Context() context.Context {
	if p == nil || p.peer == nil {
		return context.Background()
	}
	return p.peer.Context()
}

func (p *APISession) Subject() string {
	if p == nil || p.peer == nil {
		return ""
	}
	return p.peer.Subject()
}

// MinecraftProfile reads the current non-secret selection from SamuelClient.
// It never caches the profile in MCA so switching roles affects the next
// queue action immediately.
func (p *APISession) MinecraftProfile(ctx context.Context) (ipc.Profile, error) {
	if p == nil || p.peer == nil || p.peer.Context().Err() != nil || ctx.Err() != nil {
		return ipc.Profile{}, ipc.ErrMissing
	}
	profile, err := p.peer.MinecraftProfile(ctx)
	if err != nil {
		return ipc.Profile{}, err
	}
	if p.peer.Context().Err() != nil {
		return ipc.Profile{}, ipc.ErrMissing
	}
	return profile, nil
}
func (s *APIService) Disconnect() {
	s.sessionMu.Lock()
	p := s.session
	s.session = nil
	s.sessionMu.Unlock()
	if p != nil {
		p.clear()
	}
}

func (s *APIService) CurrentSession() *APISession {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	return s.session
}

func (p *APISession) token(rejected string) (string, error) {
	if p == nil {
		return "", ipc.ErrMissing
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	ctx := p.peer.Context()
	if ctx.Err() != nil {
		return "", ipc.ErrMissing
	}
	if p.grant.Token != rejected && p.grant.Expires.After(time.Now()) {
		return p.grant.Token, nil
	}
	issue := p.peer.Acquire
	if rejected != "" {
		issue = p.peer.Reacquire
	}
	g, err := issue(ctx)
	if err != nil || g.Subject != p.peer.Subject() || g.Token == "" || g.Token == rejected || !g.Expires.After(time.Now()) || ctx.Err() != nil {
		p.peer.Close()
		p.grant = ipc.Grant{}
		return "", ipc.ErrMissing
	}
	p.grant = g
	return g.Token, nil
}

func (p *APISession) Deliver(id string, data []byte) error {
	if _, err := p.token(""); err != nil {
		return err
	}
	return p.peer.Handoff(p.peer.Context(), id, data)
}
func (s *APIService) makeAuthenticatedRequest(method, endpoint string, body interface{}) ([]byte, error) {
	p := s.CurrentSession()
	token, err := p.token("")
	if err != nil {
		return nil, err
	}
	ctx := p.peer.Context()
	send := func() ([]byte, error) {
		return s.makeRequestWithClient(ctx, method, endpoint, body, s.httpClient, token, 8<<20)
	}
	data, err := send()
	if errors.Is(err, errExpired) {
		token, err = p.token(token)
		if err != nil {
			return nil, err
		}
		if method != "GET" {
			return nil, errExpired
		}
		data, err = send()
	}
	if errors.Is(err, errRejected) || errors.Is(err, errExpired) {
		p.clear()
	}
	if ctx.Err() != nil || s.CurrentSession() != p {
		return nil, ipc.ErrMissing
	}
	return data, err
}

func (s *APIService) makeRequestWithClient(
	ctx context.Context,
	method, endpoint string,
	body interface{},
	client *http.Client,
	token string,
	maxResponseBytes int64,
) ([]byte, error) {
	url := strings.TrimRight(s.baseURL, "/") + "/" + strings.TrimLeft(endpoint, "/")

	var reqBody io.Reader
	if body != nil {
		jsonBody, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request body: %w", err)
		}
		reqBody = bytes.NewBuffer(jsonBody)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to make request: %w", err)
	}
	defer resp.Body.Close()

	reader := io.Reader(resp.Body)
	if maxResponseBytes > 0 {
		reader = io.LimitReader(resp.Body, maxResponseBytes+1)
	}
	respBody, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	if maxResponseBytes > 0 && int64(len(respBody)) > maxResponseBytes {
		return nil, fmt.Errorf("API response exceeds %d bytes", maxResponseBytes)
	}

	if resp.StatusCode == http.StatusUnauthorized {
		var failure struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(respBody, &failure) == nil && failure.Code == "oauth_token_expired" {
			return nil, errExpired
		}
		return nil, errRejected
	}
	if resp.StatusCode >= 400 {
		var failure struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(respBody, &failure)
		switch failure.Code {
		case "mca_bedwars_profile_required", "mca_bedwars_profile_not_owned":
			return nil, ipc.ErrProfile
		case "mca_bedwars_profile_unavailable":
			return nil, ipc.ErrAssignment
		}
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(respBody))
	}
	return respBody, nil
}

func (s *APIService) Get(endpoint string) ([]byte, error) {
	return s.makeAuthenticatedRequest("GET", endpoint, nil)
}

func (s *APIService) Post(endpoint string, body interface{}) ([]byte, error) {
	return s.makeAuthenticatedRequest("POST", endpoint, body)
}

// Delete 仅用于玩家自己的排队操作（离开匹配队列）；对局数据写接口
// 不经过本客户端（见 knowledge 0010/0011）。
func (s *APIService) Delete(endpoint string) ([]byte, error) {
	return s.makeAuthenticatedRequest("DELETE", endpoint, nil)
}
