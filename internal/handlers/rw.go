package handlers

import (
	"errors"
	"net/url"
	"runtime"

	"MatchCoreArena-Client/internal/config"
	"MatchCoreArena-Client/internal/rwlaunch"

	wails "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (h *AppHandler) GetRWLaunchSettings() map[string]any {
	h.cfgMu.Lock()
	defer h.cfgMu.Unlock()
	return map[string]any{
		"supported": runtime.GOOS == "linux",
		"enhanced_enabled": runtime.GOOS == "linux" && runtime.GOARCH == "amd64" &&
			h.config.RWEnhancedEnabled,
		"directory": h.config.RWGameDirectory,
	}
}

func (h *AppHandler) SelectRWGameDirectory() (string, error) {
	if runtime.GOOS != "linux" || h.ctx == nil {
		return "", errors.New("RW directory selection is available only in the Linux app")
	}
	dir, err := wails.OpenDirectoryDialog(h.ctx, wails.OpenDialogOptions{
		Title: "Select the Rusted Warfare installation",
	})
	if err != nil || dir == "" {
		return "", err
	}
	if _, err := rwlaunch.FindInstallation(dir); err != nil {
		return "", err
	}
	h.cfgMu.Lock()
	defer h.cfgMu.Unlock()
	next := *h.config
	next.RWGameDirectory = dir
	if err := config.SaveConfig(&next); err != nil {
		return "", errors.New("could not save the Rusted Warfare installation folder")
	}
	*h.config = next
	return dir, nil
}

func (h *AppHandler) LaunchRW(enhanced bool) error {
	h.rwMu.Lock()
	defer h.rwMu.Unlock()
	if h.rwProcess != nil {
		select {
		case <-h.rwProcess.Done():
		default:
			return errors.New("Rusted Warfare is already running")
		}
	}
	h.cfgMu.Lock()
	cfg := *h.config
	h.cfgMu.Unlock()
	if enhanced {
		if !cfg.RWEnhancedEnabled {
			return errors.New("Enhanced Rusted Warfare is disabled")
		}
		origin, err := url.Parse(cfg.ServerURL)
		if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || origin.User != nil {
			return errors.New("Enhanced Rusted Warfare requires an HTTPS Arena endpoint")
		}
	}
	install, err := rwlaunch.FindInstallation(cfg.RWGameDirectory)
	if err != nil {
		return err
	}
	if !enhanced {
		h.rwProcess, err = install.StartOriginal()
		return err
	}
	pin, err := h.rw.PinSession()
	if err != nil {
		return err
	}
	adapter, err := rwlaunch.BundledAdapter()
	if err != nil {
		return err
	}
	h.rwProcess, err = install.StartEnhanced(pin.Context(), adapter, h.rw.ListLobbiesContext,
		pin.ApproveConnection, h.bindingFlow(pin))
	return err
}
