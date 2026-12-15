// Package pluginsdk is the stable API for Go launcher plugins. A plugin is
// an executable that serves JSON-RPC over stdin/stdout with 4-byte
// big-endian length frames.
//
// A plugin lives in a directory with a plugin.json next to its executable:
//
//	{
//	  "id": "vendor.tool", "name": "示例", "version": "1.0.0",
//	  "protocolVersion": 1, "executable": "tool.exe",
//	  "keywords": ["tool"], "permissions": [], "description": "一句话说明"
//	}
//
// main then serves a Handler, ideally with ServeFromManifest so the id cannot
// drift from the manifest:
//
//	func main() {
//		if err := pluginsdk.ServeFromManifest(handler{}); err != nil {
//			log.Fatal(err)
//		}
//	}
package pluginsdk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk/internal/rpc"
)

const MaxMessageBytes = 4 << 20

// ProtocolVersion is the wire version this SDK speaks; it must match the
// manifest's protocolVersion and the launcher's own constant.
const ProtocolVersion = 1

// Action kinds the launcher understands. They are strings on the wire; these
// constants keep a typo from silently dropping the action, and the host's
// plugin diagnostics report the kind it refused.
const (
	// KindCopyText copies Value to the clipboard.
	KindCopyText = "copyText"
	// KindInvoke asks the plugin to handle the action through execute.
	KindInvoke = "invoke"
	// KindOpenURL opens an http or https URL from Value.
	KindOpenURL = "openUrl"
	// KindOpenPath opens an absolute path from Value.
	KindOpenPath = "openPath"
)

// Query is one search. Text is what the user typed after the keyword, or the
// whole input when the plugin answers every search (a global plugin); Keyword
// is the trigger that matched, and is empty for a global query. MaxResults is
// an upper bound, not a target: return fewer, or none, when nothing matches.
// QueryVersion counts the searches of this session and can be used to drop
// work that the next search has already made pointless.
type Query struct {
	Text         string `json:"text"`
	MaxResults   int    `json:"maxResults"`
	QueryVersion int64  `json:"queryVersion"`
	Keyword      string `json:"keyword,omitempty"`
}

// Action is one thing the user can do with a result. Kind must be one of the
// Kind* constants, and Value means what the kind needs: the text to copy, the
// URL to open, the absolute path to open, or, for KindInvoke, whatever the
// plugin wants to find again when Execute gets the action id.
type Action struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// Result is one row the launcher can show. ID identifies it inside the plugin
// (the host prefixes it), Title is required, and a result the launcher cannot
// read is dropped and reported in the plugin's diagnostics rather than shown
// empty.
type Result struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Subtitle    string   `json:"subtitle"`
	Actions     []Action `json:"actions"`
	PreviewText string   `json:"previewText,omitempty"`
}

type QueryResult struct {
	Results []Result `json:"results"`
}

// ExecuteRequest is the action the user picked, with the result it belonged
// to; a struct rather than two bare strings, which were easy to swap.
type ExecuteRequest struct {
	ResultID string `json:"resultId"`
	ActionID string `json:"actionId"`
}

type InitializeResult struct {
	ProtocolVersion int      `json:"protocolVersion"`
	PluginID        string   `json:"pluginId"`
	Capabilities    []string `json:"capabilities,omitempty"`
}

// ExecuteCommandRequest identifies a stable command declared in plugin.json.
type ExecuteCommandRequest struct {
	CommandID string `json:"commandId"`
}

// CommandHandler is optional. Implement it for result-independent invoke
// commands. Query-opening commands need no additional handler. Long-running
// interactive work should return after starting and complete asynchronously.
type CommandHandler interface {
	ExecuteCommand(context.Context, ExecuteCommandRequest) error
}

// ActivityHandler keeps interactive work alive across short execute RPCs.
// Return true while a capture, dialog, or image window (even hidden) exists.
// The host polls only before idle recycling; explicit stop still terminates it.
type ActivityHandler interface {
	HasActivity(context.Context) (bool, error)
}

type ActivityResult struct {
	Active bool `json:"active"`
}

// Handler is what a plugin implements.
type Handler interface {
	// Query returns the results for one search. It runs on its own goroutine
	// and must stop when ctx is done: the host cancels the queries of a search
	// that the next keystroke replaced.
	Query(context.Context, Query) ([]Result, error)
	// Execute runs one action of one earlier result, for a KindInvoke action.
	Execute(context.Context, ExecuteRequest) error
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve runs the plugin on stdin/stdout until the host closes them. pluginID
// must equal the id in plugin.json: the launcher kills a plugin whose
// initialize reply names another id, and the plugin cannot tell why, so prefer
// ServeFromManifest.
func Serve(pluginID string, handler Handler) error {
	return ServeIO(pluginID, handler, os.Stdin, os.Stdout)
}

// ServeFromManifest is Serve with the id and requiredHostServices read once
// from the plugin.json next to the running executable, so they cannot drift apart.
func ServeFromManifest(handler Handler) error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法定位插件程序：%w", err)
	}
	id, required, err := readManifestMeta(filepath.Dir(executable))
	if err != nil {
		return err
	}
	server := &server{pluginID: id, handler: handler, output: os.Stdout, required: required}
	return server.run(bufio.NewReaderSize(os.Stdin, 64*1024))
}

// ManifestID reads the "id" from the plugin.json next to the executable.
func ManifestID() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("无法定位插件程序：%w", err)
	}
	return readManifestID(filepath.Dir(executable))
}

func readManifestID(dir string) (string, error) {
	id, _, err := readManifestMeta(dir)
	return id, err
}

func readManifestMeta(dir string) (string, []HostService, error) {
	path := filepath.Join(dir, "plugin.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, fmt.Errorf("插件程序同目录缺少 plugin.json（%s）", path)
		}
		return "", nil, fmt.Errorf("无法读取 %s：%w", path, err)
	}
	var manifest struct {
		ID       string        `json:"id"`
		Required []HostService `json:"requiredHostServices"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", nil, fmt.Errorf("plugin.json 格式错误：%w", err)
	}
	if manifest.ID == "" {
		return "", nil, errors.New("plugin.json 缺少 id")
	}
	return manifest.ID, manifest.Required, nil
}

func ServeIO(pluginID string, handler Handler, input io.Reader, output io.Writer) error {
	server := &server{pluginID: pluginID, handler: handler, output: output}
	return server.run(input)
}

type server struct {
	pluginID   string
	handler    Handler
	output     io.Writer
	peer       atomic.Pointer[rpc.Peer]
	configured atomic.Bool
	required   []HostService
}

func (s *server) run(input io.Reader) error {
	peer := rpc.New(input, s.output, "p:", func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		return s.handle(ctx, request{JSONRPC: "2.0", Method: method, Params: params})
	})
	s.peer.Store(peer)
	return peer.Wait()
}

func (s *server) handle(ctx context.Context, req request) (any, error) {
	if len(s.required) > 0 && !s.configured.Load() {
		switch req.Method {
		case "query", "execute", "executeCommand", "openView", "viewEvent", "closeView":
			return nil, errors.New("插件需要新版宿主提供所需服务，请更新 FluentLauncher")
		}
	}
	switch req.Method {
	case "initialize":
		result := InitializeResult{ProtocolVersion: ProtocolVersion, PluginID: s.pluginID}
		if _, ok := s.handler.(CommandHandler); ok {
			result.Capabilities = append(result.Capabilities, "executeCommand")
		}
		if _, ok := s.handler.(ActivityHandler); ok {
			result.Capabilities = append(result.Capabilities, "activity")
		}
		if _, ok := s.handler.(ThemeHandler); ok {
			result.Capabilities = append(result.Capabilities, "theme")
		}
		if _, ok := s.handler.(HostAware); ok {
			result.Capabilities = append(result.Capabilities, "hostServices.v1")
		}
		if _, ok := s.handler.(SettingsHandler); ok {
			result.Capabilities = append(result.Capabilities, "settings")
		}
		if _, ok := s.handler.(LocaleHandler); ok {
			result.Capabilities = append(result.Capabilities, "locale")
		}
		if _, ok := s.handler.(ViewHandler); ok {
			result.Capabilities = append(result.Capabilities, "views.v1")
		}
		return result, nil
	case "configureHost":
		handler, ok := s.handler.(HostAware)
		if !ok {
			return nil, errors.New("插件未实现 hostServices.v1")
		}
		var configuration HostConfiguration
		if err := json.Unmarshal(req.Params, &configuration); err != nil {
			return nil, err
		}
		if configuration.APIVersion != 1 {
			return nil, errors.New("unsupported host API version")
		}
		for _, required := range s.required {
			found := false
			for _, available := range configuration.Services {
				if available.Name == required.Name && available.Version >= required.Version {
					found = true
				}
			}
			if !found {
				return nil, fmt.Errorf("required host service unavailable: %s", required.Name)
			}
		}
		peer := s.peer.Load()
		if peer == nil {
			return nil, errors.New("host connection is not ready")
		}
		handler.SetHost(&hostClient{peer: peer, configuration: configuration})
		s.configured.Store(true)
		return map[string]any{}, nil
	case "settingsChanged":
		handler, ok := s.handler.(SettingsHandler)
		if !ok {
			return nil, errors.New("插件未实现 settings")
		}
		return map[string]any{}, handler.SettingsChanged(ctx)
	case "localeChanged":
		handler, ok := s.handler.(LocaleHandler)
		if !ok {
			return nil, errors.New("插件未实现 locale")
		}
		var payload struct {
			Locale string `json:"locale"`
		}
		if err := json.Unmarshal(req.Params, &payload); err != nil {
			return nil, err
		}
		return map[string]any{}, handler.LocaleChanged(ctx, payload.Locale)
	case "setTheme":
		handler, ok := s.handler.(ThemeHandler)
		if !ok {
			return nil, errors.New("插件未实现 theme")
		}
		var theme Theme
		if err := json.Unmarshal(req.Params, &theme); err != nil {
			return nil, err
		}
		return map[string]any{}, handler.SetTheme(ctx, theme)
	case "activity":
		handler, ok := s.handler.(ActivityHandler)
		if !ok {
			return nil, errors.New("插件未实现 activity")
		}
		active, err := handler.HasActivity(ctx)
		return ActivityResult{Active: active}, err
	case "ping":
		return "pong", nil
	case "query":
		var query Query
		if err := json.Unmarshal(req.Params, &query); err != nil {
			return nil, fmt.Errorf("查询参数无效：%w", err)
		}
		results, err := s.handler.Query(ctx, query)
		if err != nil {
			return nil, err
		}
		if results == nil {
			results = []Result{}
		}
		return QueryResult{Results: results}, nil
	case "executeCommand":
		handler, ok := s.handler.(CommandHandler)
		if !ok {
			return nil, errors.New("插件未实现 executeCommand")
		}
		var command ExecuteCommandRequest
		if err := json.Unmarshal(req.Params, &command); err != nil || command.CommandID == "" {
			return nil, errors.New("命令参数无效")
		}
		if err := handler.ExecuteCommand(ctx, command); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	case "execute":
		var execute ExecuteRequest
		if err := json.Unmarshal(req.Params, &execute); err != nil {
			return nil, fmt.Errorf("动作参数无效：%w", err)
		}
		if err := s.handler.Execute(ctx, execute); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	case "openView":
		handler, ok := s.handler.(ViewHandler)
		if !ok {
			return nil, errors.New("插件未实现 views.v1")
		}
		var openReq ViewOpenRequest
		if err := json.Unmarshal(req.Params, &openReq); err != nil || openReq.SessionID == "" || openReq.ViewID == "" {
			return nil, errors.New("视图参数无效")
		}
		return handler.OpenView(ctx, openReq)
	case "viewEvent":
		handler, ok := s.handler.(ViewHandler)
		if !ok {
			return nil, errors.New("插件未实现 views.v1")
		}
		var event ViewEvent
		if err := json.Unmarshal(req.Params, &event); err != nil || event.SessionID == "" || event.Type == "" {
			return nil, errors.New("视图事件参数无效")
		}
		return handler.HandleViewEvent(ctx, event)
	case "closeView":
		handler, ok := s.handler.(ViewHandler)
		if !ok {
			return nil, errors.New("插件未实现 views.v1")
		}
		var closeReq ViewCloseRequest
		if err := json.Unmarshal(req.Params, &closeReq); err != nil || closeReq.SessionID == "" {
			return nil, errors.New("关闭视图参数无效")
		}
		if err := handler.CloseView(ctx, closeReq); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	}
	return nil, fmt.Errorf("不支持的方法 %q", req.Method)
}
