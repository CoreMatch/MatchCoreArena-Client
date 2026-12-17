package handlers

import (
	"context"
	"errors"
	"net/url"
	"runtime"

	"MatchCoreArena-Client/internal/config"
	"MatchCoreArena-Client/internal/rwlaunch"
	"MatchCoreArena-Client/internal/services"

	wails "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (h *AppHandler) GetRWLaunchSettings() map[string]any {
	h.cfgMu.Lock()
	defer h.cfgMu.Unlock()
	return map[string]any{
		"supported": runtime.GOOS == "linux",
		"enhanced_enabled": runtime.GOOS == "linux" && runtime.GOARCH == "amd64" &&
			h.config.RWEnhancedEnabled,
		"armorial_enabled": runtime.GOOS == "linux" && runtime.GOARCH == "amd64" && h.config.RWArmorial != nil,
		"directory":        h.config.RWGameDirectory,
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
	if err := h.rwIdle(); err != nil {
		return err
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

func (h *AppHandler) rwIdle() error {
	if h.rwProcess == nil {
		return nil
	}
	select {
	case <-h.rwProcess.Done():
		return nil
	default:
		return errors.New("Rusted Warfare is already running")
	}
}

func (h *AppHandler) armorialReady() error {
	if h.armorialSetupErr != nil {
		return h.armorialSetupErr
	}
	if h.armorial == nil || runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return errors.New("Armorial RW is unavailable in this Arena installation")
	}
	return nil
}

func (h *AppHandler) GetArmorialRWSelection() (services.ArmorialSelection, error) {
	if err := h.armorialReady(); err != nil {
		return services.ArmorialSelection{}, err
	}
	return h.armorial.Profiles()
}

func (h *AppHandler) CreateArmorialRWProfile(name string) error {
	if err := h.armorialReady(); err != nil {
		return err
	}
	return h.armorial.CreateProfile(name)
}

func (h *AppHandler) LaunchArmorialRW(profileID string) error {
	if err := h.armorialReady(); err != nil {
		return err
	}
	h.rwMu.Lock()
	defer h.rwMu.Unlock()
	if err := h.rwIdle(); err != nil {
		return err
	}
	h.cfgMu.Lock()
	dir := h.config.RWGameDirectory
	h.cfgMu.Unlock()
	install, err := rwlaunch.FindInstallation(dir)
	if err != nil {
		return err
	}
	if err = install.CheckEnhancedRuntime(); err != nil {
		return err
	}
	adapter, err := rwlaunch.BundledAdapter()
	if err != nil {
		return err
	}
	return h.armorial.Launch(profileID, func(ctx context.Context, credential rwlaunch.ArmorialCredential) error {
		h.rwProcess, err = install.StartArmorial(ctx, adapter, h.armorial.Root(), credential)
		return err
	})
}
