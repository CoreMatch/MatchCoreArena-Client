package models

import "time"

type RWLobby struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Players  int    `json:"players"`
	Capacity int    `json:"capacity"`
	Version  int    `json:"game_version"`
}

type RWLobbySnapshot struct {
	ObservedAt time.Time `json:"observed_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Lobbies    []RWLobby `json:"lobbies"`
}

type RWBindingStatus struct {
	AccountUID  int64     `json:"-"`
	State       string    `json:"state"`
	ExpiresAt   time.Time `json:"expires_at,omitempty"`
	IdentityRef string    `json:"identity_ref,omitempty"`
	GameName    string    `json:"game_name,omitempty"`
	LobbyLabel  string    `json:"lobby_label,omitempty"`
}
