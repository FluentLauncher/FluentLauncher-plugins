package pluginsdk

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk/internal/rpc"
)

// HostAware opts in without changing the original Handler interface. Older
// hosts never call SetHost: optional functionality must handle a nil Host.
type HostAware interface{ SetHost(Host) }

// SettingsHandler receives configuration changes while the process is alive.
// Refresh with settings.get; enqueue UI work rather than waiting for painting.
type SettingsHandler interface{ SettingsChanged(context.Context) error }

// LocaleHandler receives launcher UI language changes while the process is alive.
// Implementing it advertises the "locale" capability automatically.
type LocaleHandler interface {
	LocaleChanged(ctx context.Context, locale string) error
}

type Host interface {
	Supports(service string, version int) bool
	Configuration() HostConfiguration
	Call(context.Context, string, any, any) error
}

type HostService struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
}
type HostConfiguration struct {
	APIVersion    int           `json:"apiVersion"`
	HostVersion   string        `json:"hostVersion"`
	Locale        string        `json:"locale"`
	DataDir       string        `json:"dataDir"`
	CacheDir      string        `json:"cacheDir"`
	OpenedAtLogin bool          `json:"openedAtLogin,omitempty"`
	Services      []HostService `json:"services"`
}

type RPCError = rpc.Error

type hostClient struct {
	peer          *rpc.Peer
	configuration HostConfiguration
}

func (h *hostClient) Supports(service string, version int) bool {
	for _, available := range h.configuration.Services {
		if available.Name == service && available.Version >= version {
			return true
		}
	}
	return false
}
func (h *hostClient) Configuration() HostConfiguration {
	configuration := h.configuration
	configuration.Services = append([]HostService(nil), configuration.Services...)
	return configuration
}
func (h *hostClient) Call(ctx context.Context, method string, params any, result any) error {
	if !h.Supports(method, 1) {
		return &RPCError{Code: -32601, Message: "host service is unavailable", Data: map[string]string{"kind": "unsupported"}}
	}
	raw, err := h.peer.Call(ctx, "host."+method, params, 0)
	if err != nil {
		return err
	}
	if result != nil {
		return json.Unmarshal(raw, result)
	}
	return nil
}

type Notice struct {
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Message   string `json:"message,omitempty"`
	ReplaceID string `json:"replaceId,omitempty"`
}

func Notify(ctx context.Context, host Host, notice Notice) error {
	if host == nil {
		return errors.New("host services require a newer launcher")
	}
	return host.Call(ctx, "ui.notify", notice, nil)
}

func ReadClipboardText(ctx context.Context, host Host) (string, error) {
	if host == nil {
		return "", errors.New("host services require a newer launcher")
	}
	var result struct {
		Text string `json:"text"`
	}
	err := host.Call(ctx, "clipboard.readText", nil, &result)
	return result.Text, err
}

func WriteClipboardText(ctx context.Context, host Host, text string) error {
	if host == nil {
		return errors.New("host services require a newer launcher")
	}
	return host.Call(ctx, "clipboard.writeText", map[string]string{"text": text}, nil)
}

func ShowQuery(ctx context.Context, host Host, query string) error {
	if host == nil {
		return errors.New("host services require a newer launcher")
	}
	return host.Call(ctx, "launcher.show", map[string]string{"query": query}, nil)
}

// ReadSelectionText captures the foreground application's selected text via the
// host's context.selection service (requires explicit user command/action).
func ReadSelectionText(ctx context.Context, host Host) (string, error) {
	if host == nil {
		return "", errors.New("host services require a newer launcher")
	}
	var result struct {
		Text string `json:"text"`
	}
	err := host.Call(ctx, "context.selection", nil, &result)
	return result.Text, err
}

// HideLauncher hides the search panel (requires explicit user command/action).
func HideLauncher(ctx context.Context, host Host) error {
	if host == nil {
		return errors.New("host services require a newer launcher")
	}
	return host.Call(ctx, "launcher.hide", nil, nil)
}

// GetHostContext fetches the latest host configuration (including current Locale and directories).
func GetHostContext(ctx context.Context, host Host) (HostConfiguration, error) {
	if host == nil {
		return HostConfiguration{}, errors.New("host services require a newer launcher")
	}
	var cfg HostConfiguration
	err := host.Call(ctx, "context.get", nil, &cfg)
	return cfg, err
}

// GetSettings reads all manifest-declared settings for this plugin.
func GetSettings(ctx context.Context, host Host) (map[string]json.RawMessage, error) {
	if host == nil {
		return nil, errors.New("host services require a newer launcher")
	}
	var result struct {
		Values map[string]json.RawMessage `json:"values"`
	}
	if err := host.Call(ctx, "settings.get", nil, &result); err != nil {
		return nil, err
	}
	if result.Values == nil {
		result.Values = map[string]json.RawMessage{}
	}
	return result.Values, nil
}

// SetSetting updates a single manifest-declared setting. Set silent=true to
// suppress the SettingsChanged echo back to this plugin instance.
func SetSetting(ctx context.Context, host Host, key string, value any, silent ...bool) error {
	if host == nil {
		return errors.New("host services require a newer launcher")
	}
	req := map[string]any{"key": key, "value": value}
	if len(silent) > 0 && silent[0] {
		req["silent"] = true
	}
	return host.Call(ctx, "settings.set", req, nil)
}

// SetSettings atomically validates and persists multiple manifest-declared settings
// in one disk write. Set silent=true to suppress the SettingsChanged echo.
func SetSettings(ctx context.Context, host Host, values map[string]any, silent ...bool) error {
	if host == nil {
		return errors.New("host services require a newer launcher")
	}
	if len(values) == 0 {
		return nil
	}
	req := map[string]any{"values": values}
	if len(silent) > 0 && silent[0] {
		req["silent"] = true
	}
	return host.Call(ctx, "settings.set", req, nil)
}

// GetSecret reads a Windows DPAPI-protected secret stored for this plugin.
func GetSecret(ctx context.Context, host Host, key string) (string, bool, error) {
	if host == nil {
		return "", false, errors.New("host services require a newer launcher")
	}
	var result struct {
		Value string `json:"value"`
		Found bool   `json:"found"`
	}
	if err := host.Call(ctx, "secrets.get", map[string]string{"key": key}, &result); err != nil {
		return "", false, err
	}
	return result.Value, result.Found, nil
}

// SetSecret encrypts and stores a secret bound to the current Windows user.
func SetSecret(ctx context.Context, host Host, key, value string) error {
	if host == nil {
		return errors.New("host services require a newer launcher")
	}
	return host.Call(ctx, "secrets.set", map[string]string{"key": key, "value": value}, nil)
}

// DeleteSecret removes a stored secret key for this plugin.
func DeleteSecret(ctx context.Context, host Host, key string) error {
	if host == nil {
		return errors.New("host services require a newer launcher")
	}
	return host.Call(ctx, "secrets.delete", map[string]string{"key": key}, nil)
}

// FileFilter describes one file extension group for native file dialogs.
type FileFilter struct {
	Name       string   `json:"name"`
	Extensions []string `json:"extensions"`
}

// OpenDialogOptions configures dialogs.open.
type OpenDialogOptions struct {
	Title       string       `json:"title,omitempty"`
	DefaultPath string       `json:"defaultPath,omitempty"`
	Directory   bool         `json:"directory,omitempty"`
	Multiple    bool         `json:"multiple,omitempty"`
	Filters     []FileFilter `json:"filters,omitempty"`
}

// SaveDialogOptions configures dialogs.save.
type SaveDialogOptions struct {
	Title       string       `json:"title,omitempty"`
	DefaultPath string       `json:"defaultPath,omitempty"`
	Filters     []FileFilter `json:"filters,omitempty"`
}

// OpenFileDialog shows a native file or folder picker (requires explicit user action).
func OpenFileDialog(ctx context.Context, host Host, opts OpenDialogOptions) ([]string, error) {
	if host == nil {
		return nil, errors.New("host services require a newer launcher")
	}
	var result struct {
		Paths []string `json:"paths"`
	}
	if err := host.Call(ctx, "dialogs.open", opts, &result); err != nil {
		return nil, err
	}
	return result.Paths, nil
}

// SaveFileDialog shows a native save file dialog (requires explicit user action).
func SaveFileDialog(ctx context.Context, host Host, opts SaveDialogOptions) (string, error) {
	if host == nil {
		return "", errors.New("host services require a newer launcher")
	}
	var result struct {
		Path string `json:"path"`
	}
	if err := host.Call(ctx, "dialogs.save", opts, &result); err != nil {
		return "", err
	}
	return result.Path, nil
}

// OpenShell opens an HTTP(S) URL or absolute file path via the host shell.
func OpenShell(ctx context.Context, host Host, target string) error {
	if host == nil {
		return errors.New("host services require a newer launcher")
	}
	return host.Call(ctx, "shell.open", map[string]string{"target": target}, nil)
}

// RevealInExplorer highlights an absolute path in File Explorer via the host shell.
func RevealInExplorer(ctx context.Context, host Host, path string) error {
	if host == nil {
		return errors.New("host services require a newer launcher")
	}
	return host.Call(ctx, "shell.reveal", map[string]string{"path": path}, nil)
}
