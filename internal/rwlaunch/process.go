package rwlaunch

import (
	"context"
	"errors"
	"net"
	"os/exec"
)

var errNotReady = errors.New("RW adapter did not become ready")

type GameProcess struct {
	done chan struct{}
	err  error
}

func (p *GameProcess) Done() <-chan struct{} { return p.done }

// Wait may be called more than once. Only the process owner reaps the child.
func (p *GameProcess) Wait() error {
	<-p.done
	return p.err
}

func trackProcess(cmd *exec.Cmd, onExit func()) *GameProcess {
	p := &GameProcess{done: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		if onExit != nil {
			onExit()
		}
		close(p.done)
	}()
	return p
}

func (i Installation) StartOriginal() (*GameProcess, error) {
	cmd, err := i.OriginalCommand()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, errors.New("could not start Original Rusted Warfare")
	}
	return trackProcess(cmd, nil), nil
}

type enhancedProcess struct {
	*GameProcess
	ctx      context.Context
	channel  net.Conn
	launchID string
	binding  bindingObserver
}

// startEnhanced is only for the command built by the Linux game launcher.
// session owns future approvals, not the lifetime of an already admitted game.
func startEnhanced(session context.Context, cmd *exec.Cmd, sessionCurrent func() bool) (*enhancedProcess, error) {
	if session.Err() != nil || sessionCurrent == nil || !sessionCurrent() {
		return nil, errors.New("enhanced RW launch requires the current Arena session")
	}
	ctx, cancel := context.WithCancel(session)
	bootstrap, err := NewBootstrap(ctx)
	if err != nil {
		cancel()
		return nil, errNotReady
	}
	defer bootstrap.Close()

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, errNotReady
	}
	defer stdin.Close()
	if ctx.Err() != nil || cmd.Start() != nil {
		cancel()
		return nil, errNotReady
	}
	game := trackProcess(cmd, cancel)
	ready := false
	defer func() {
		if !ready {
			cancel()
			cmd.Process.Kill()
			game.Wait()
		}
	}()

	if err := bootstrap.WriteStdin(stdin); err != nil {
		return nil, errNotReady
	}
	if err := stdin.Close(); err != nil {
		return nil, errNotReady
	}
	channel, err := bootstrap.Accept(sessionCurrent)
	if err != nil {
		return nil, errNotReady
	}
	if ctx.Err() != nil {
		channel.Close()
		return nil, errNotReady
	}
	ready = true
	return &enhancedProcess{GameProcess: game, ctx: ctx, channel: channel, launchID: bootstrap.LaunchID()}, nil
}
