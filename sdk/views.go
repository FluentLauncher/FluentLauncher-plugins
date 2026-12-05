package pluginsdk

import (
	"context"
	"errors"
)

// KindOpenView opens a declarative plugin view hosted natively by the launcher.
// Action.Value may be a plain viewId string or a JSON-encoded OpenViewAction.
const KindOpenView = "openView"

const (
	ViewLayoutListDetail = "list-detail"
	ViewLayoutSplitIO    = "split-io"
	ViewLayoutCard       = "card"
)

const (
	ViewEventTab      = "tab"
	ViewEventSearch   = "search"
	ViewEventSelect   = "select"
	ViewEventInput    = "input"
	ViewEventDropdown = "dropdown"
	ViewEventAction   = "action"
)

// OpenViewAction is the optional structured JSON payload for Action.Value when Kind == KindOpenView.
type OpenViewAction struct {
	ViewID   string            `json:"viewId"`
	Params   map[string]string `json:"params,omitempty"`
	Detached bool              `json:"detached,omitempty"`
}

// ViewOpenRequest is sent by the host when opening a plugin view session.
type ViewOpenRequest struct {
	SessionID string            `json:"sessionId"`
	ViewID    string            `json:"viewId"`
	Params    map[string]string `json:"params,omitempty"`
}

// ViewEvent is sent by the host when the user interacts with an open plugin view.
type ViewEvent struct {
	SessionID string `json:"sessionId"`
	ViewID    string `json:"viewId"`
	Type      string `json:"type"`
	TargetID  string `json:"targetId,omitempty"`
	Value     string `json:"value,omitempty"`
}

// ViewEventResult is returned by HandleViewEvent. View may be nil if no synchronous redraw is needed.
type ViewEventResult struct {
	View  *ViewModel `json:"view,omitempty"`
	Close bool       `json:"close,omitempty"`
}

// ViewCloseRequest is sent by the host when the user closes or navigates away from a view session.
type ViewCloseRequest struct {
	SessionID string `json:"sessionId"`
}

// ViewModel is the declarative state rendered natively by the launcher host.
type ViewModel struct {
	ViewID            string         `json:"viewId"`
	Title             string         `json:"title"`
	Subtitle          string         `json:"subtitle,omitempty"`
	Layout            string         `json:"layout"`
	Detachable        bool           `json:"detachable,omitempty"`
	Loading           bool           `json:"loading,omitempty"`
	StatusText        string         `json:"statusText,omitempty"`
	SearchPlaceholder string         `json:"searchPlaceholder,omitempty"`
	SearchValue       string         `json:"searchValue,omitempty"`
	Tabs              []ViewTab      `json:"tabs,omitempty"`
	ActiveTab         string         `json:"activeTab,omitempty"`
	Dropdowns         []ViewDropdown `json:"dropdowns,omitempty"`
	HeaderActions     []ViewButton   `json:"headerActions,omitempty"`
	Items             []ViewListItem `json:"items,omitempty"`
	SelectedItemID    string         `json:"selectedItemId,omitempty"`
	InputLabel             string         `json:"inputLabel,omitempty"`
	InputPlaceholder       string         `json:"inputPlaceholder,omitempty"`
	InputValue             string         `json:"inputValue,omitempty"`
	InlineInputLabel       string         `json:"inlineInputLabel,omitempty"`
	InlineInputPlaceholder string         `json:"inlineInputPlaceholder,omitempty"`
	InlineInputValue       string         `json:"inlineInputValue,omitempty"`
	InlineInputSubmitID    string         `json:"inlineInputSubmitId,omitempty"`
	InlineInputSubmitTitle string         `json:"inlineInputSubmitTitle,omitempty"`
	Blocks                 []ViewBlock    `json:"blocks,omitempty"`
	FooterActions     []ViewButton   `json:"footerActions,omitempty"`
}

type ViewTab struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Badge string `json:"badge,omitempty"`
}

type ViewDropdown struct {
	ID      string   `json:"id"`
	Label   string   `json:"label,omitempty"`
	Value   string   `json:"value"`
	Options []string `json:"options"`
}

type ViewButton struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Icon     string `json:"icon,omitempty"`
	Tone     string `json:"tone,omitempty"`
	Shortcut string `json:"shortcut,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

type ViewListItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Badge    string `json:"badge,omitempty"`
}

type ViewBlock struct {
	Kind       string       `json:"kind"` // heading, badges, buttons, section, callout, divider, loading
	Title      string       `json:"title,omitempty"`
	Subtitle   string       `json:"subtitle,omitempty"`
	Text       string       `json:"text,omitempty"`
	Muted      string       `json:"muted,omitempty"`
	Tone       string       `json:"tone,omitempty"` // info, success, warning, danger
	Selectable bool         `json:"selectable,omitempty"`
	Badges     []string     `json:"badges,omitempty"`
	Buttons    []ViewButton `json:"buttons,omitempty"`
}

// ViewHandler is optional. Implementing it advertises the "views.v1" capability
// so the launcher can host rich interactive views in-panel or in a detached window.
type ViewHandler interface {
	OpenView(ctx context.Context, req ViewOpenRequest) (ViewModel, error)
	HandleViewEvent(ctx context.Context, event ViewEvent) (ViewEventResult, error)
	CloseView(ctx context.Context, req ViewCloseRequest) error
}

// OpenHostView asks the host to open a plugin view (inline in the panel or in a detached window).
func OpenHostView(ctx context.Context, host Host, viewID string, params map[string]string, detached bool) error {
	if host == nil {
		return errors.New("host views require a newer launcher")
	}
	return host.Call(ctx, "view.open", map[string]any{
		"viewId":   viewID,
		"params":   params,
		"detached": detached,
	}, nil)
}

// UpdateHostView pushes an updated ViewModel asynchronously to an open host view session.
func UpdateHostView(ctx context.Context, host Host, sessionID string, view ViewModel) error {
	if host == nil {
		return errors.New("host views require a newer launcher")
	}
	return host.Call(ctx, "view.update", map[string]any{
		"sessionId": sessionID,
		"view":      view,
	}, nil)
}

// CloseHostView closes an open host view session.
func CloseHostView(ctx context.Context, host Host, sessionID string) error {
	if host == nil {
		return errors.New("host views require a newer launcher")
	}
	return host.Call(ctx, "view.close", map[string]any{
		"sessionId": sessionID,
	}, nil)
}
