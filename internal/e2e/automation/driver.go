package automation

import (
	"context"
	"time"
)

// Driver is the typed capability boundary to a live application. It is not a
// journey and not a verifier: each method reports what the driver directly
// observed or successfully delivered.
type Driver interface {
	Windows(ctx context.Context) ([]Window, error)
	Tree(ctx context.Context, window int) (Tree, error)
	Act(ctx context.Context, action ActRequest) error
	Input(ctx context.Context, window int, events []InputEvent) error
	Menu(ctx context.Context, window int, path []string) error
	Capture(ctx context.Context, window int) (Image, error)
	Idle(ctx context.Context, window int, timeout time.Duration) error
}

// ClientDriver adapts the automation protocol to Driver.
type ClientDriver struct{ Client *Client }

func (d ClientDriver) Windows(ctx context.Context) ([]Window, error) {
	var out struct {
		Windows []Window `json:"windows"`
	}
	if err := d.Client.Call(ctx, "windows", nil, &out); err != nil {
		return nil, err
	}
	return out.Windows, nil
}

func (d ClientDriver) Tree(ctx context.Context, window int) (Tree, error) {
	var out Tree
	err := d.Client.Call(ctx, "tree", windowParams{Window: window}, &out)
	return out, err
}

func (d ClientDriver) Act(ctx context.Context, action ActRequest) error {
	return d.Client.Call(ctx, "act", action, nil)
}

func (d ClientDriver) Input(ctx context.Context, window int, events []InputEvent) error {
	return d.Client.Call(ctx, "input", struct {
		Window int          `json:"window"`
		Events []InputEvent `json:"events"`
	}{window, events}, nil)
}

func (d ClientDriver) Menu(ctx context.Context, window int, path []string) error {
	return d.Client.Call(ctx, "menu", struct {
		Window int      `json:"window"`
		Path   []string `json:"path"`
	}{window, path}, nil)
}

func (d ClientDriver) Capture(ctx context.Context, window int) (Image, error) {
	var out Image
	err := d.Client.Call(ctx, "capture", windowParams{Window: window}, &out)
	return out, err
}

func (d ClientDriver) Idle(ctx context.Context, window int, timeout time.Duration) error {
	milliseconds := 0
	if timeout > 0 {
		milliseconds = int((timeout-1)/time.Millisecond + 1)
	}
	return d.Client.Call(ctx, "idle", struct {
		Window  int `json:"window"`
		Timeout int `json:"timeout"`
	}{window, milliseconds}, nil)
}

type windowParams struct {
	Window int `json:"window"`
}

// Window is one top-level native or web window.
type Window struct {
	ID            int    `json:"id"`
	Title         string `json:"title"`
	Kind          string `json:"kind"`
	URL           string `json:"url,omitempty"`
	Bounds        Rect   `json:"bounds"`
	ContentBounds Rect   `json:"contentBounds"`
	Focused       bool   `json:"focused"`
	Visible       bool   `json:"visible"`
}

// Rect is a rectangle in the units the automation server reports.
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Tree is the last accessibility frame of a native-UI window.
type Tree struct {
	Window        int      `json:"window"`
	Focus         string   `json:"focus,omitempty"`
	Nodes         []Node   `json:"nodes"`
	Announcements []string `json:"announcements,omitempty"`
}

// Node is one accessibility element. ID is the decimal string form the
// protocol uses so JavaScript clients do not round large IDs.
type Node struct {
	ID              string   `json:"id"`
	Parent          string   `json:"parent,omitempty"`
	Role            string   `json:"role"`
	Key             any      `json:"key,omitempty"`
	Label           string   `json:"label,omitempty"`
	Value           string   `json:"value,omitempty"`
	Placeholder     string   `json:"placeholder,omitempty"`
	Description     string   `json:"description,omitempty"`
	Bounds          Rect     `json:"bounds"`
	States          []string `json:"states,omitempty"`
	Actions         []string `json:"actions,omitempty"`
	Min             *float64 `json:"min,omitempty"`
	Max             *float64 `json:"max,omitempty"`
	Now             *float64 `json:"now,omitempty"`
	Step            *float64 `json:"step,omitempty"`
	KeyShortcuts    string   `json:"keyShortcuts,omitempty"`
	Selection       *[2]int  `json:"selection,omitempty"`
	Level           int      `json:"level,omitempty"`
	PosInSet        int      `json:"posInSet,omitempty"`
	SetSize         int      `json:"setSize,omitempty"`
	RowCount        int      `json:"rowCount,omitempty"`
	ColCount        int      `json:"colCount,omitempty"`
	RowIndex        int      `json:"rowIndex,omitempty"`
	ColIndex        int      `json:"colIndex,omitempty"`
	RowSpan         int      `json:"rowSpan,omitempty"`
	ColSpan         int      `json:"colSpan,omitempty"`
	Current         string   `json:"current,omitempty"`
	AutoComplete    string   `json:"autoComplete,omitempty"`
	RoleDescription string   `json:"roleDescription,omitempty"`
	HasPopup        string   `json:"hasPopup,omitempty"`
	Controls        []string `json:"controls,omitempty"`
	DescribedBy     []string `json:"describedBy,omitempty"`
	ErrorMessage    []string `json:"errorMessage,omitempty"`
	WebView         bool     `json:"webView,omitempty"`
}

// ActRequest is one assistive-technology action. Exactly one of ID or Key is
// set; the protocol enforces the same invariant, and authors should do so
// before recording a run.
type ActRequest struct {
	Window int    `json:"window"`
	ID     string `json:"id,omitempty"`
	Key    any    `json:"key,omitempty"`
	Action string `json:"action"`
	Text   string `json:"text,omitempty"`
	From   int    `json:"from,omitempty"`
	To     int    `json:"to,omitempty"`
}

// InputEvent is one raw input event accepted by the automation protocol.
type InputEvent struct {
	Type    string   `json:"type"`
	X       float64  `json:"x,omitempty"`
	Y       float64  `json:"y,omitempty"`
	Button  string   `json:"button,omitempty"`
	Clicks  int      `json:"clicks,omitempty"`
	DX      float64  `json:"dx,omitempty"`
	DY      float64  `json:"dy,omitempty"`
	Precise bool     `json:"precise,omitempty"`
	Key     string   `json:"key,omitempty"`
	Mods    []string `json:"mods,omitempty"`
	Text    string   `json:"text,omitempty"`
	Touch   bool     `json:"touch,omitempty"`
}

// Image is a captured PNG. It is internal evidence data: operations persist
// it as an artifact and return metadata rather than treating pixels as an
// ordinary response payload.
type Image struct {
	PNG    []byte `json:"png"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}
