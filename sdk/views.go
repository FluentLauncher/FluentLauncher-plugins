package pluginsdk

import (
	"context"
	"encoding/json"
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
	ViewEventChange   = "change"
)

const (
	BlockHeading     = "heading"
	BlockBadges      = "badges"
	BlockButtons     = "buttons"
	BlockSection     = "section"
	BlockCallout     = "callout"
	BlockDivider     = "divider"
	BlockLoading     = "loading"
	BlockGrid        = "grid"
	BlockCollapsible = "collapsible"
	BlockControl     = "control"
)

const (
	ControlSwitch = "switch"
	ControlSlider = "slider"
	ControlSelect = "select"
	ControlNumber = "number"
	ControlText   = "text"
	ControlSecret = "secret"
	ControlChips  = "chips"
	ControlColor  = "color"
)

// Built-in icon names recognized by ViewButton.Icon on the launcher host.
const (
	IconBack       = "back"
	IconWindow     = "window"
	IconPin        = "pin"
	IconVolume     = "volume"
	IconStar       = "star"
	IconStarFilled = "star-filled"
	IconCopy       = "copy"
	IconRefresh    = "refresh"
	IconExternal   = "external"
	IconDownload   = "download"
	IconSwap       = "swap"
	IconCheck      = "check"
	IconTrash      = "trash"
	IconBook       = "book"
)

// EncodeOpenViewAction serializes an OpenViewAction for Action.Value when Kind == KindOpenView.
func EncodeOpenViewAction(action OpenViewAction) string {
	data, err := json.Marshal(action)
	if err != nil {
		return action.ViewID
	}
	return string(data)
}

// NewOpenViewAction builds a Result Action that opens a declarative plugin view.
func NewOpenViewAction(id, title, viewID string, params map[string]string, detached bool) Action {
	return Action{
		ID:    id,
		Title: title,
		Kind:  KindOpenView,
		Value: EncodeOpenViewAction(OpenViewAction{ViewID: viewID, Params: params, Detached: detached}),
	}
}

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
	Kind       string       `json:"kind"` // heading, badges, buttons, section, callout, divider, loading, grid, collapsible, control
	ID         string       `json:"id,omitempty"`
	Title      string       `json:"title,omitempty"`
	Subtitle   string       `json:"subtitle,omitempty"`
	Text       string       `json:"text,omitempty"`
	Muted      string       `json:"muted,omitempty"`
	Tone       string       `json:"tone,omitempty"` // info, success, warning, danger
	Selectable bool         `json:"selectable,omitempty"`
	Badges     []string     `json:"badges,omitempty"`
	Buttons    []ViewButton `json:"buttons,omitempty"`
	Columns    int          `json:"columns,omitempty"`   // grid: 1..3
	Collapsed  bool         `json:"collapsed,omitempty"` // collapsible initial state
	Children   []ViewBlock  `json:"children,omitempty"`  // grid / collapsible children
	Control    *ViewControl `json:"control,omitempty"`   // control block
}

type ViewControlOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type ViewControl struct {
	ID          string              `json:"id"`
	Kind        string              `json:"kind"` // switch, slider, select, number, text, chips, color
	Title       string              `json:"title"`
	Description string              `json:"description,omitempty"`
	Disabled    bool                `json:"disabled,omitempty"`
	Span        int                 `json:"span,omitempty"`
	BoolValue   bool                `json:"boolValue,omitempty"`
	NumberValue float64             `json:"numberValue,omitempty"`
	TextValue   string              `json:"textValue,omitempty"`
	Selected    []string            `json:"selected,omitempty"`
	Min         *float64            `json:"min,omitempty"`
	Max         *float64            `json:"max,omitempty"`
	Step        *float64            `json:"step,omitempty"`
	Unit        string              `json:"unit,omitempty"`
	Placeholder string              `json:"placeholder,omitempty"`
	Options     []ViewControlOption `json:"options,omitempty"`
	Swatches    []string            `json:"swatches,omitempty"`
}

// Float64 returns a pointer to v for optional numeric constraints like Min/Max/Step.
func Float64(v float64) *float64 { return &v }

// ControlBlock wraps a ViewControl into a ViewBlock of kind BlockControl.
func ControlBlock(ctrl ViewControl) ViewBlock {
	c := ctrl
	return ViewBlock{Kind: BlockControl, Control: &c}
}

// SwitchControl builds a toggle switch control block.
func SwitchControl(id, title, description string, value bool) ViewBlock {
	return ControlBlock(ViewControl{ID: id, Kind: ControlSwitch, Title: title, Description: description, BoolValue: value})
}

// TextControl builds a single-line text input control block.
func TextControl(id, title, description, value, placeholder string) ViewBlock {
	return ControlBlock(ViewControl{ID: id, Kind: ControlText, Title: title, Description: description, TextValue: value, Placeholder: placeholder})
}

// SecretControl builds a masked password/API-key input control block.
func SecretControl(id, title, description, value, placeholder string) ViewBlock {
	return ControlBlock(ViewControl{ID: id, Kind: ControlSecret, Title: title, Description: description, TextValue: value, Placeholder: placeholder})
}

// SelectControl builds a dropdown selector control block.
func SelectControl(id, title, description, value string, options []ViewControlOption) ViewBlock {
	return ControlBlock(ViewControl{ID: id, Kind: ControlSelect, Title: title, Description: description, TextValue: value, Options: options})
}

// SliderControl builds a numeric slider control block.
func SliderControl(id, title, description string, value, minV, maxV, step float64, unit string) ViewBlock {
	return ControlBlock(ViewControl{ID: id, Kind: ControlSlider, Title: title, Description: description, NumberValue: value, Min: Float64(minV), Max: Float64(maxV), Step: Float64(step), Unit: unit})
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

// OpenDesktopView opens a detached view from a native widget menu or double
// click. Pass the visible source HWND, including for a taskbar child window.
func OpenDesktopView(ctx context.Context, host Host, viewID string, sourceWindow uintptr) error {
	if host == nil || sourceWindow == 0 {
		return errors.New("desktop views require a host and a source window")
	}
	return host.Call(ctx, "view.open", map[string]any{
		"viewId": viewID, "detached": true, "sourceWindow": sourceWindow,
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
