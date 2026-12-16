package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"MatchCoreArena-Client/internal/models"
)

const (
	rwDirectoryPath     = "/api/rw/lobbies"
	rwDirectoryMaxBytes = 64 * 1024
	rwDirectoryMaxAge   = 15 * time.Second
	rwGameVersion       = 176
)

var (
	rwLobbyIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	rwOpaquePattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$`)
	rwDNSPartPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
)

type RWService struct {
	api *APIService
}

type RWSession struct {
	session *APISession
}

// PinSession captures the credential used for the launch and all subsequent
// approval and binding calls. It cannot follow account or token changes.
func (s *RWService) PinSession() (*RWSession, error) {
	pin := s.api.CurrentSession()
	if pin == nil || pin.ctx.Err() != nil {
		return nil, fmt.Errorf("RW launch requires a signed-in Arena session")
	}
	return &RWSession{session: pin}, nil
}

func (s *RWSession) Context() context.Context { return s.session.Context() }

func (s *RWSession) AccountUID(ctx context.Context) (int64, error) {
	raw, err := s.session.rwRequest(ctx, "GET", "/api/users/me", nil)
	if err != nil {
		return 0, fmt.Errorf("could not verify the Arena account")
	}
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			UID int64 `json:"uid"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &response) != nil || !response.Success || response.Data.UID <= 0 {
		return 0, fmt.Errorf("could not verify the Arena account")
	}
	return response.Data.UID, nil
}

// CancelPendingBinding can use the revoked launch credential solely for
// best-effort cancellation. It never follows a redirect or confirms a claim.
func (s *RWSession) CancelPendingBinding(ctx context.Context, attemptID, launchID string) {
	if !validRWOpaque(attemptID) || !validRWOpaque(launchID) {
		return
	}
	pin := s.session
	_, _ = pin.api.makeRequestWithClient(ctx, "POST", "/api/rw/bindings/decision", map[string]string{
		"attempt_id": attemptID, "launch_id": launchID, "decision": "cancel",
	}, pin.api.rwClient, pin.token, 64<<10)
}

func NewRWService(api *APIService) *RWService {
	return &RWService{api: api}
}

func (s *RWService) ListLobbies() (*models.RWLobbySnapshot, error) {
	return s.ListLobbiesContext(context.Background())
}

func (s *RWService) ListLobbiesContext(ctx context.Context) (*models.RWLobbySnapshot, error) {
	raw, err := s.api.GetPublicContext(ctx, rwDirectoryPath, rwDirectoryMaxBytes)
	if err != nil {
		return nil, fmt.Errorf("failed to read RW lobby directory: %w", err)
	}
	var envelope struct {
		Success bool            `json:"success"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || !envelope.Success {
		return nil, fmt.Errorf("invalid RW lobby directory response")
	}
	var snapshot models.RWLobbySnapshot
	if err := json.Unmarshal(envelope.Data, &snapshot); err != nil {
		return nil, fmt.Errorf("invalid RW lobby directory data")
	}
	if err := validateRWSnapshot(&snapshot, time.Now().UTC()); err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func (s *RWService) ApproveConnection(
	attemptID, challenge, launchID string,
	lobby models.RWLobby,
	previousAttemptID string,
) error {
	pin, err := s.PinSession()
	if err != nil {
		return err
	}
	return pin.ApproveConnection(context.Background(), attemptID, challenge, launchID, lobby, previousAttemptID)
}

func (s *RWSession) ApproveConnection(
	ctx context.Context,
	attemptID, challenge, launchID string,
	lobby models.RWLobby,
	previousAttemptID string,
) error {
	if !validRWOpaque(attemptID) || !validRWOpaque(challenge) || !validRWOpaque(launchID) ||
		(previousAttemptID != "" && !validRWOpaque(previousAttemptID)) || !validRWSelection(lobby) {
		return fmt.Errorf("invalid RW connection approval")
	}
	body := map[string]any{
		"attempt_id": attemptID, "challenge": challenge, "launch_id": launchID,
		"lobby_id": lobby.ID, "host": lobby.Host, "port": lobby.Port,
	}
	if previousAttemptID != "" {
		body["previous_attempt_id"] = previousAttemptID
	}
	raw, err := s.session.post(ctx, "/api/rw/approval", body)
	if err != nil {
		return fmt.Errorf("failed to approve RW connection: %w", err)
	}
	return requireRWAcknowledgement(raw)
}

func (s *RWService) BindingStatus(attemptID, launchID string) (*models.RWBindingStatus, error) {
	pin, err := s.PinSession()
	if err != nil {
		return nil, err
	}
	return pin.BindingStatus(context.Background(), attemptID, launchID)
}

func (s *RWSession) BindingStatus(ctx context.Context, attemptID, launchID string) (*models.RWBindingStatus, error) {
	if !validRWOpaque(attemptID) || !validRWOpaque(launchID) {
		return nil, fmt.Errorf("invalid RW binding lookup")
	}
	var headers http.Header
	raw, err := s.session.rwRequestWithHeaders(ctx, "POST", "/api/rw/bindings/status", map[string]string{
		"attempt_id": attemptID, "launch_id": launchID,
	}, &headers)
	if err != nil {
		return nil, fmt.Errorf("failed to read RW binding status: %w", err)
	}
	var envelope struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || !envelope.Success {
		return nil, fmt.Errorf("invalid RW binding status response")
	}
	var status models.RWBindingStatus
	if err := json.Unmarshal(envelope.Data, &status); err != nil || !validRWBindingStatus(status) {
		return nil, fmt.Errorf("invalid RW binding status data")
	}
	if status.State == "pending" {
		if uid, err := strconv.ParseInt(headers.Get("X-Arena-Account-UID"), 10, 64); err == nil && uid > 0 {
			status.AccountUID = uid
		}
	}
	return &status, nil
}

func (s *RWService) DecideBinding(attemptID, launchID, decision string) (*models.RWBindingStatus, error) {
	pin, err := s.PinSession()
	if err != nil {
		return nil, err
	}
	return pin.DecideBinding(context.Background(), attemptID, launchID, decision)
}

func (s *RWSession) DecideBinding(ctx context.Context, attemptID, launchID, decision string) (*models.RWBindingStatus, error) {
	if !validRWOpaque(attemptID) || !validRWOpaque(launchID) || (decision != "confirm" && decision != "cancel") {
		return nil, fmt.Errorf("invalid RW binding decision")
	}
	raw, err := s.session.post(ctx, "/api/rw/bindings/decision", map[string]string{
		"attempt_id": attemptID, "launch_id": launchID, "decision": decision,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to submit RW binding decision: %w", err)
	}
	var envelope struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || !envelope.Success {
		return nil, fmt.Errorf("invalid RW binding decision response")
	}
	var status models.RWBindingStatus
	if err := json.Unmarshal(envelope.Data, &status); err != nil || !validRWBindingStatus(status) {
		return nil, fmt.Errorf("invalid RW binding decision data")
	}
	return &status, nil
}

func requireRWAcknowledgement(raw []byte) error {
	var envelope struct {
		Success bool `json:"success"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || !envelope.Success {
		return fmt.Errorf("invalid RW approval response")
	}
	return nil
}

func validateRWSnapshot(snapshot *models.RWLobbySnapshot, now time.Time) error {
	if snapshot.ObservedAt.IsZero() || snapshot.ExpiresAt.IsZero() || snapshot.ObservedAt.After(now) ||
		!snapshot.ExpiresAt.After(now) || snapshot.ExpiresAt.Sub(snapshot.ObservedAt) > rwDirectoryMaxAge ||
		snapshot.ExpiresAt.Before(snapshot.ObservedAt) || snapshot.Lobbies == nil || len(snapshot.Lobbies) > 64 {
		return fmt.Errorf("RW lobby directory is stale or malformed")
	}
	ids, labels, endpoints := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, lobby := range snapshot.Lobbies {
		labelKey := strings.ToLower(lobby.Label)
		endpoint := net.JoinHostPort(lobby.Host, strconv.Itoa(lobby.Port))
		if !rwLobbyIDPattern.MatchString(lobby.ID) || !validRWLabel(lobby.Label) || !validRWDNSHost(lobby.Host) ||
			lobby.Port < 1 || lobby.Port > 65535 || lobby.Players < 0 || lobby.Capacity < 1 ||
			lobby.Players >= lobby.Capacity || lobby.Version != rwGameVersion ||
			ids[lobby.ID] || labels[labelKey] || endpoints[endpoint] {
			return fmt.Errorf("RW lobby directory contains an invalid or ambiguous entry")
		}
		ids[lobby.ID], labels[labelKey], endpoints[endpoint] = true, true, true
	}
	return nil
}

func validRWSelection(lobby models.RWLobby) bool {
	return rwLobbyIDPattern.MatchString(lobby.ID) && validRWDNSHost(lobby.Host) &&
		lobby.Port >= 1 && lobby.Port <= 65535
}

func validRWOpaque(value string) bool {
	return rwOpaquePattern.MatchString(value)
}

func validRWLabel(label string) bool {
	return utf8.ValidString(label) && label != "" && strings.TrimSpace(label) == label &&
		len(utf16.Encode([]rune(label))) <= 15 && !strings.ContainsAny(label, ",<>:/\\&") &&
		!strings.ContainsFunc(label, unicode.IsControl)
}

func validRWDNSHost(host string) bool {
	if host == "" || len(host) > 253 || !strings.Contains(host, ".") || net.ParseIP(host) != nil ||
		strings.ToLower(host) != host || strings.HasSuffix(host, ".") ||
		strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return false
	}
	parts := strings.Split(host, ".")
	if !strings.ContainsAny(parts[len(parts)-1], "abcdefghijklmnopqrstuvwxyz") {
		return false
	}
	return !slices.ContainsFunc(parts, func(part string) bool { return !rwDNSPartPattern.MatchString(part) })
}

func validRWBindingStatus(status models.RWBindingStatus) bool {
	switch status.State {
	case "waiting", "confirmed", "cancelled", "expired", "conflict":
		return true
	case "pending":
		return status.ExpiresAt.After(time.Now()) && status.IdentityRef != "" && len(status.IdentityRef) <= 12 &&
			status.GameName != "" && len(status.GameName) <= 64 && validRWLabel(status.LobbyLabel)
	default:
		return false
	}
}
