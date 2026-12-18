package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

// APISession pins authenticated work to a single locally installed credential.
// It becomes unusable as soon as that credential is replaced or cleared.
type APISession struct {
	api    *APIService
	token  string
	ctx    context.Context
	cancel context.CancelFunc
}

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

func (s *APIService) SetToken(token string) {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	if s.session != nil && s.session.token == token {
		return
	}
	s.detachSession()
	if token != "" {
		ctx, cancel := context.WithCancel(context.Background())
		s.session = &APISession{api: s, token: token, ctx: ctx, cancel: cancel}
	}
}

// detachSession requires sessionMu.
func (s *APIService) detachSession() string {
	if s.session == nil {
		return ""
	}
	token := s.session.token
	s.session.cancel()
	s.session = nil
	return token
}

func (s *APIService) CurrentSession() *APISession {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	return s.session
}

func (p *APISession) Context() context.Context { return p.ctx }

func (s *APIService) makeAuthenticatedRequest(method, endpoint string, body interface{}) ([]byte, error) {
	token := ""
	if session := s.CurrentSession(); session != nil {
		token = session.token
	}
	return s.makeRequestWithClient(context.Background(), method, endpoint, body, s.httpClient, token, 0)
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

	if resp.StatusCode >= 400 {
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
