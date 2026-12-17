package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"MatchCoreArena-Client/internal/config"
	"MatchCoreArena-Client/internal/rwlaunch"

	"github.com/gofrs/flock"
	"github.com/zalando/go-keyring"
)

var (
	armorialIssuer  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	armorialProfile = regexp.MustCompile(`^[0-9a-f]{32}$`)
	armorialPath    = regexp.MustCompile(`^(/[A-Za-z0-9_-]+)*/?$`)
)

const armorialKeyringService = "MatchCoreArena Armorial RW"

type ArmorialRW struct {
	api          *APIService
	satellite    *APIService
	root, issuer string
	operation    sync.Mutex
	memory       map[string]savedRWAccount
	accountUID   int64
}

type ArmorialProfile struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Default bool   `json:"is_default"`
}

type ArmorialSelection struct {
	Profiles []ArmorialProfile `json:"profiles"`
	Selected string            `json:"selected"`
}

type savedRWAccount struct {
	LastProfile string
	Logins      map[string]savedRWLogin
}

type savedRWLogin struct {
	armorialIssued
	ClientToken string
	Uncertain   bool
}

type armorialIssued struct {
	Issuer       string          `json:"issuer"`
	Token        string          `json:"rw_token"`
	TokenID      string          `json:"token_id"`
	Profile      ArmorialProfile `json:"selected_profile"`
	Build        int             `json:"game_version"`
	ExpiresAt    time.Time       `json:"expires_at"`
	RefreshUntil time.Time       `json:"refresh_until"`
}

type armorialInput struct {
	Issuer      string `json:"issuer"`
	ProfileID   string `json:"profile_id"`
	Build       int    `json:"game_version"`
	ClientToken string `json:"client_token"`
}

type armorialLaunch struct {
	Issuer    string          `json:"issuer"`
	LaunchID  string          `json:"launch_id"`
	Profile   ArmorialProfile `json:"selected_profile"`
	Build     int             `json:"game_version"`
	ExpiresAt time.Time       `json:"expires_at"`
}

func armorialHTTPS(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		u.RawQuery == "" && !u.ForceQuery && !strings.Contains(raw, "#") && armorialPath.MatchString(u.EscapedPath())
}

func NewArmorialRW(api *APIService, trust config.RWArmorialTrust) (*ArmorialRW, error) {
	endpoint, endpointOK := armorialHTTPS(trust.APIRoot)
	origin, originOK := armorialHTTPS(trust.ArenaOrigin)
	arena, arenaOK := armorialHTTPS(api.baseURL)
	if !endpointOK || !originOK || !arenaOK || !armorialIssuer.MatchString(trust.Issuer) ||
		(origin.Path != "" && origin.Path != "/") || origin.Host != arena.Host {
		return nil, errors.New("Armorial RW requires an explicitly trusted service for this Arena account")
	}
	root := strings.TrimRight(endpoint.String(), "/")
	client := NewAPIService(root)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client.rwClient.Transport = transport
	return &ArmorialRW{api: api, satellite: client, root: root, issuer: trust.Issuer, memory: make(map[string]savedRWAccount)}, nil
}

func (s *ArmorialRW) Root() string { return s.root }

func armorialResponse(raw []byte, value any) error {
	var envelope struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
		Meta    struct {
			RequestID string `json:"request_id"`
		} `json:"meta"`
	}
	if json.Unmarshal(raw, &envelope) != nil || !envelope.Success || envelope.Meta.RequestID == "" ||
		len(envelope.Data) == 0 || envelope.Data[0] != '{' || json.Unmarshal(envelope.Data, value) != nil {
		return errors.New("invalid Armorial RW response")
	}
	return nil
}

func (s *ArmorialRW) request(ctx context.Context, method, path, token string, input, output any) error {
	raw, err := s.satellite.makeRWRequest(ctx, method, path, input, token, 65536, nil)
	if err != nil {
		return err
	}
	return armorialResponse(raw, output)
}

func (s *ArmorialRW) current() (*APISession, int64, error) {
	pin := s.api.CurrentSession()
	if pin == nil || pin.ctx.Err() != nil {
		return nil, 0, errors.New("Armorial RW launch requires a signed-in Arena session")
	}
	body, err := pin.rwRequest(pin.ctx, "GET", "/api/users/me", nil)
	if err != nil {
		return nil, 0, err
	}
	uid, err := decodeArenaRWAccount(body)
	if err != nil {
		return nil, 0, err
	}
	s.accountUID = uid
	return pin, uid, nil
}

func (s *ArmorialRW) profiles(pin *APISession) ([]ArmorialProfile, error) {
	var metadata struct {
		Issuer    string `json:"issuer"`
		Builds    []int  `json:"game_versions"`
		Protocols []int  `json:"verification_versions"`
	}
	if err := s.request(pin.ctx, "GET", "/v1/metadata", "", nil, &metadata); err != nil {
		return nil, err
	}
	if metadata.Issuer != s.issuer || !slices.Contains(metadata.Builds, rwGameVersion) || !slices.Contains(metadata.Protocols, 2) {
		return nil, errors.New("Armorial RW service identity or compatibility changed")
	}
	var selection ArmorialSelection
	if err := s.request(pin.ctx, "GET", "/v1/profiles", pin.token, nil, &selection); err != nil {
		return nil, err
	}
	ids := make(map[string]bool)
	defaults := 0
	for _, profile := range selection.Profiles {
		if !validArmorialProfile(profile.ID) || profile.Name == "" || ids[profile.ID] {
			return nil, errors.New("invalid Armorial RW profile list")
		}
		ids[profile.ID] = true
		if profile.Default {
			defaults++
		}
	}
	if (len(selection.Profiles) != 0 && defaults != 1) || selection.Profiles == nil {
		return nil, errors.New("invalid Armorial RW default profile")
	}
	return selection.Profiles, nil
}

func validArmorialProfile(id string) bool {
	return armorialProfile.MatchString(id) && id != strings.Repeat("0", 32)
}

func selectArmorialProfile(profiles []ArmorialProfile, explicit, last string) string {
	var defaultID, lastID string
	for _, profile := range profiles {
		if profile.ID == explicit {
			return explicit
		}
		if profile.ID == last {
			lastID = last
		}
		if profile.Default {
			defaultID = profile.ID
		}
	}
	if explicit != "" {
		return ""
	}
	if lastID != "" {
		return lastID
	}
	return defaultID
}

func (s *ArmorialRW) Profiles() (ArmorialSelection, error) {
	s.operation.Lock()
	defer s.operation.Unlock()
	pin, uid, err := s.current()
	if err != nil {
		return ArmorialSelection{}, err
	}
	profiles, err := s.profiles(pin)
	if err != nil {
		return ArmorialSelection{}, err
	}
	key := s.cacheKey(uid)
	saved, _ := s.load(key)
	return ArmorialSelection{profiles, selectArmorialProfile(profiles, "", saved.LastProfile)}, pin.ctx.Err()
}

func (s *ArmorialRW) CreateProfile(name string) error {
	s.operation.Lock()
	defer s.operation.Unlock()
	pin, _, err := s.current()
	if err != nil {
		return err
	}
	if _, err = s.profiles(pin); err != nil {
		return err
	}
	var profile ArmorialProfile
	return s.request(pin.ctx, "POST", "/v1/profiles", pin.token, map[string]string{"name": name}, &profile)
}

func (s *ArmorialRW) cacheKey(uid int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%d", s.api.baseURL, s.root, s.issuer, uid, rwGameVersion)))
	return hex.EncodeToString(sum[:])
}

func lockRWCache(ctx context.Context, key string) (func(), error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir = filepath.Join(dir, "MatchCoreArena", "rw")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, key+".lock"))
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ok, err := lock.TryLockContext(wait, 50*time.Millisecond)
	if !ok || err != nil {
		return nil, errors.New("Armorial RW credential cache is busy")
	}
	return func() { _ = lock.Close() }, nil
}

func (s *ArmorialRW) load(key string) (savedRWAccount, bool) {
	saved := savedRWAccount{Logins: make(map[string]savedRWLogin)}
	secret, err := keyring.Get(armorialKeyringService, key)
	persistent := err == nil || errors.Is(err, keyring.ErrNotFound)
	if err == nil {
		if json.Unmarshal([]byte(secret), &saved) != nil || saved.Logins == nil {
			saved = savedRWAccount{Logins: make(map[string]savedRWLogin)}
			persistent = false
		}
	}
	if current, exists := s.memory[key]; exists {
		for id, login := range current.Logins {
			saved.Logins[id] = login
		}
		if current.LastProfile != "" {
			saved.LastProfile = current.LastProfile
		}
	}
	return saved, persistent
}

func (s *ArmorialRW) save(key string, saved savedRWAccount, persistent bool) {
	if persistent {
		raw, err := json.Marshal(saved)
		if err == nil {
			err = keyring.Set(armorialKeyringService, key, string(raw))
		}
		if err == nil {
			delete(s.memory, key)
			return
		}
	}
	s.memory[key] = saved
}

func newArmorialSecret() string {
	var raw [32]byte
	rand.Read(raw[:])
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func (s *ArmorialRW) issue(ctx context.Context, pin *APISession, login savedRWLogin, profile string, refresh bool) (savedRWLogin, error) {
	token, path := pin.token, "/v1/auth/exchange"
	if refresh {
		token, path = login.Token, "/v1/auth/refresh"
	} else {
		login.ClientToken = newArmorialSecret()
	}
	input := armorialInput{s.issuer, profile, rwGameVersion, login.ClientToken}
	var next armorialIssued
	if err := s.request(ctx, "POST", path, token, input, &next); err != nil {
		if refresh {
			return savedRWLogin{}, errors.New("RW token rotation could not be confirmed. Sign out to revoke the saved login before retrying")
		}
		return savedRWLogin{}, errors.New("Armorial RW token exchange could not be confirmed")
	}
	if next.Issuer != s.issuer || next.Build != rwGameVersion || next.Profile.ID != profile ||
		!validRWOpaque(next.Token) || !validRWOpaque(next.TokenID) || !next.ExpiresAt.After(time.Now()) ||
		!next.RefreshUntil.After(next.ExpiresAt) || (refresh && next.TokenID != login.TokenID) {
		return savedRWLogin{}, errors.New("Armorial RW returned a mismatched login")
	}
	return savedRWLogin{armorialIssued: next, ClientToken: login.ClientToken}, nil
}

func (s *ArmorialRW) Launch(profileID string, spawn func(context.Context, rwlaunch.ArmorialCredential) error) error {
	s.operation.Lock()
	defer s.operation.Unlock()
	pin, uid, err := s.current()
	if err != nil {
		return err
	}
	profiles, err := s.profiles(pin)
	if err != nil {
		return err
	}
	key := s.cacheKey(uid)
	unlock, err := lockRWCache(pin.ctx, key)
	if err != nil {
		return err
	}
	defer unlock()
	saved, persistent := s.load(key)
	profile := selectArmorialProfile(profiles, profileID, saved.LastProfile)
	if profile == "" {
		if len(profiles) == 0 {
			return errors.New("Create an Armorial RW profile before launching online")
		}
		return errors.New("The selected Armorial RW profile is no longer active")
	}
	login := saved.Logins[profile]
	if login.Uncertain {
		return errors.New("A previous RW token rotation is unresolved. Sign out to revoke the saved login")
	}
	now := time.Now()
	if !login.ExpiresAt.After(now) {
		refresh := login.RefreshUntil.After(now)
		if refresh {
			login.Uncertain = true
			saved.Logins[profile] = login
			s.save(key, saved, persistent)
		}
		if err = pin.ctx.Err(); err != nil {
			return err
		}
		// Observe the bounded outcome even if account replacement starts while
		// a mutating request is in flight. Revocation waits for this operation.
		login, err = s.issue(context.Background(), pin, login, profile, refresh)
		if err != nil {
			return err
		}
		saved.Logins[profile] = login
		s.save(key, saved, persistent)
	}
	if login.Profile.ID != profile || login.Issuer != s.issuer || login.Build != rwGameVersion ||
		!validRWOpaque(login.Token) || !validRWOpaque(login.ClientToken) || !validRWOpaque(login.TokenID) {
		return errors.New("Armorial RW cached login is invalid")
	}
	if err = pin.ctx.Err(); err != nil {
		return err
	}
	var launch armorialLaunch
	input := armorialInput{s.issuer, profile, rwGameVersion, login.ClientToken}
	err = s.request(context.Background(), "POST", "/v1/auth/launch", login.Token, input, &launch)
	if err != nil {
		return errors.New("Armorial RW could not allocate a launch for this login")
	}
	credential := rwlaunch.ArmorialCredential{Issuer: s.issuer, ProfileID: profile, LaunchID: launch.LaunchID, Token: login.Token}
	if launch.Issuer != s.issuer || launch.Profile.ID != profile || launch.Build != rwGameVersion ||
		!validRWOpaque(launch.LaunchID) || !launch.ExpiresAt.After(time.Now()) || launch.ExpiresAt.After(login.ExpiresAt) {
		return errors.New("Armorial RW returned a mismatched launch")
	}
	if err = pin.ctx.Err(); err == nil {
		err = spawn(pin.ctx, credential)
	}
	if err != nil {
		if revokeErr := s.revoke(pin.token, map[string]string{"launch_id": launch.LaunchID}); revokeErr != nil {
			return errors.Join(err, errors.New("Could not revoke the obsolete Armorial RW launch. Sign out to revoke its login"))
		}
		return err
	}
	saved.LastProfile = profile
	s.save(key, saved, persistent)
	return nil
}

func (s *ArmorialRW) revoke(token string, input map[string]string) error {
	return s.request(context.Background(), "POST", "/v1/auth/revoke", token, input, &struct{}{})
}

func (s *ArmorialRW) account(token string) (int64, error) {
	body, err := s.api.makeRWRequest(context.Background(), "GET", "/api/users/me", nil, token, 65536, nil)
	if err != nil {
		return 0, err
	}
	return decodeArenaRWAccount(body)
}

func decodeArenaRWAccount(body []byte) (int64, error) {
	var result struct {
		Success bool `json:"success"`
		Data    struct {
			UID int64 `json:"uid"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &result) != nil || !result.Success || result.Data.UID <= 0 {
		return 0, errors.New("Could not verify the Arena account for Armorial RW")
	}
	return result.Data.UID, nil
}

// BeforeTransition cancels pending handoffs immediately, then reconciles the
// old account's login families before the caller gives up its Core bearer.
func (s *ArmorialRW) BeforeTransition(next string) error {
	pin := s.api.CurrentSession()
	if pin == nil || pin.token == next {
		return nil
	}
	pin.cancel()
	s.operation.Lock()
	defer s.operation.Unlock()
	current := s.accountUID
	if current == 0 {
		current, _ = s.account(pin.token)
	}
	var nextUID int64
	if next != "" {
		var err error
		nextUID, err = s.account(next)
		if err != nil {
			return err
		}
		if current == nextUID {
			s.accountUID = nextUID
			return nil
		}
	}
	if current != 0 {
		key := s.cacheKey(current)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		unlock, err := lockRWCache(ctx, key)
		if err != nil {
			return err
		}
		defer unlock()
		saved, persistent := s.load(key)
		for _, login := range saved.Logins {
			if err = s.revoke(pin.token, map[string]string{"token_id": login.TokenID}); err != nil {
				return fmt.Errorf("Armorial RW logout could not revoke a saved login: %w", err)
			}
		}
		if persistent {
			if err = keyring.Delete(armorialKeyringService, key); err != nil && !errors.Is(err, keyring.ErrNotFound) {
				return errors.New("Armorial RW logins were revoked but could not be removed from the keyring")
			}
		}
		delete(s.memory, key)
	}
	s.accountUID = nextUID
	return nil
}
