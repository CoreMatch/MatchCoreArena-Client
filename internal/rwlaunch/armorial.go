package rwlaunch

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

// ArmorialCredential is written only to the game's anonymous stdin pipe.
type ArmorialCredential struct {
	Issuer    string `json:"issuer"`
	ProfileID string `json:"profile_id"`
	LaunchID  string `json:"launch_id"`
	Token     string `json:"rw_token"`
}

func (i Installation) StartArmorial(ctx context.Context, adapter, root string, credential ArmorialCredential) (*GameProcess, error) {
	if ctx.Err() != nil || strings.ContainsAny(root, " \t\n\r\\") {
		return nil, errNotReady
	}
	settings, err := os.CreateTemp("", "armorial-rw-*.properties")
	if err != nil {
		return nil, errNotReady
	}
	defer os.Remove(settings.Name())
	_, writeErr := settings.WriteString("api_root=" + root + "\ncredential_input=stdin\n")
	if closeErr := settings.Close(); writeErr != nil || closeErr != nil {
		return nil, errNotReady
	}
	cmd, err := i.adapterCommand(adapter, "armorial-rw="+settings.Name())
	if err != nil {
		return nil, err
	}
	frame := struct {
		Version int    `json:"v"`
		Type    string `json:"type"`
		ArmorialCredential
	}{1, "rw.launch", credential}
	data, err := json.Marshal(frame)
	if err != nil || len(data) > 4096 {
		return nil, errNotReady
	}
	defer clear(data)
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	packet = append(packet, data...)
	defer clear(packet)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, errNotReady
	}
	defer stdin.Close()
	ready := &armorialReadiness{done: make(chan struct{})}
	cmd.Stdout = ready
	if ctx.Err() != nil || cmd.Start() != nil {
		return nil, errNotReady
	}
	game := trackProcess(cmd, nil)
	keep := false
	defer func() {
		if !keep {
			_ = cmd.Process.Kill()
			_ = game.Wait()
		}
	}()
	// The frame fits the bounded Linux pipe. Closing the writer is part of
	// the credential handoff and lets premain enforce exactly one frame.
	if ctx.Err() != nil {
		return nil, errNotReady
	}
	n, err := stdin.Write(packet)
	closeErr := stdin.Close()
	if err != nil || n != len(packet) || closeErr != nil {
		return nil, errNotReady
	}
	timeout := time.NewTimer(15 * time.Second)
	defer timeout.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-game.Done():
		return nil, errNotReady
	case <-timeout.C:
		return nil, errNotReady
	case <-ready.done:
		if ctx.Err() != nil {
			return nil, errors.New("Arena account changed during the RW launch")
		}
		keep = true
		return game, nil
	}
}

type armorialReadiness struct {
	done     chan struct{}
	line     []byte
	reported bool
}

func (r *armorialReadiness) Write(data []byte) (int, error) {
	const ready = "[RW-Mod-Injector] Armorial RW ready."
	if r.reported {
		return len(data), nil
	}
	for _, b := range data {
		if b == '\n' {
			if bytes.Equal(bytes.TrimSuffix(r.line, []byte("\r")), []byte(ready)) {
				close(r.done)
				r.reported = true
				return len(data), nil
			}
			r.line = r.line[:0]
		} else if len(r.line) <= len(ready)+1 {
			r.line = append(r.line, b)
		}
	}
	return len(data), nil
}
