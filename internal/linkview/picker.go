package linkview

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// ChoiceRows keeps every wrapped path row attached to its exact choice.
func ChoiceRows[T any](targets []filelink.Target, wrap func(string) []T) (rows []T, items []int) {
	for index, target := range targets {
		for _, row := range wrap(target.Path) {
			rows = append(rows, row)
			items = append(items, index)
		}
	}
	return rows, items
}

func PathRows(method ansi.Method, targets []filelink.Target, width int) ([]string, []int) {
	return ChoiceRows(targets, func(path string) []string {
		path = strings.Map(func(r rune) rune {
			if unicode.Is(unicode.Cf, r) || unicode.IsControl(r) {
				return []rune(markdownview.FormatMark)[0]
			}
			return r
		}, path)
		var rows []string
		for _, span := range markdownview.WrapRanges(method, path, max(1, width), false) {
			rows = append(rows, path[span[0]:span[1]])
		}
		return rows
	})
}

func MoveChoice(index, delta, count int) int { return min(max(index+delta, 0), max(count-1, 0)) }

// Picker is used for a direct unresolved command and for a document's
// choice modal. Activation happens only on a drawn row or selected key.
type Picker struct {
	Targets                 []filelink.Target
	Index, Scroll           int
	width, height           int
	rows                    []int
	drawn                   int
	pressX, pressY, pressed int
	drag, pasting           bool
	follow                  bool
}

func NewPicker(targets []filelink.Target) *Picker {
	return &Picker{Targets: slices.Clone(targets), drawn: -1, pressed: -1, follow: true}
}

// Handle returns a choice, cancellation or no selection (-1, false).
func (p *Picker) Handle(msg tea.Msg) (int, bool) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width, p.height = msg.Width, msg.Height
		p.pressed, p.drawn = -1, -1
	case tea.PasteStartMsg:
		p.pasting = true
	case tea.PasteEndMsg:
		p.pasting = false
	case tea.KeyPressMsg:
		if p.pasting || msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0 {
			break
		}
		switch msg.Keystroke() {
		case "esc", "ctrl+c":
			return -1, true
		case "up":
			p.Index = MoveChoice(p.Index, -1, len(p.Targets))
			p.follow = true
		case "down":
			p.Index = MoveChoice(p.Index, 1, len(p.Targets))
			p.follow = true
		case "pgup":
			p.Scroll = max(0, p.Scroll-max(1, p.height-3))
			p.follow = false
		case "pgdown":
			p.Scroll += max(1, p.height-3)
			p.follow = false
		case "enter":
			if !msg.IsRepeat && p.drawn == p.Index {
				return p.Index, false
			}
		}
	case tea.MouseWheelMsg:
		p.follow = false
		switch msg.Button {
		case tea.MouseWheelUp:
			p.Scroll = max(0, p.Scroll-3)
		case tea.MouseWheelDown:
			p.Scroll += 3
		}
	case tea.MouseClickMsg:
		p.pressed, p.drag = -1, false
		if !p.pasting && msg.Button == tea.MouseLeft {
			p.pressX, p.pressY = msg.X, msg.Y
			if msg.Y == 0 && msg.X == spaceview.DialogCloseColumn(p.width) {
				p.pressed = -2
			} else if msg.Y > 0 && msg.Y <= len(p.rows) && msg.X >= 1 && msg.X < p.width-1 {
				p.pressed = p.rows[msg.Y-1]
			}
		}
	case tea.MouseMotionMsg:
		if msg.X != p.pressX || msg.Y != p.pressY {
			p.drag = true
		}
	case tea.MouseReleaseMsg:
		pressed := p.pressed
		p.pressed = -1
		if !p.pasting && !p.drag && msg.Button == tea.MouseLeft && msg.X == p.pressX && msg.Y == p.pressY {
			if pressed == -2 {
				return -1, true
			}
			if pressed >= 0 && msg.Y > 0 && msg.Y <= len(p.rows) && p.rows[msg.Y-1] == pressed {
				return pressed, false
			}
		}
	}
	return -1, false
}

func (p *Picker) View(width, height int, method ansi.Method, theme spaceview.Theme) tea.View {
	p.width, p.height = width, height
	p.drawn, p.rows = -1, nil
	v := tea.NewView("")
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	v.KeyboardEnhancements.ReportEventTypes = true
	if width < 8 || height < 4 {
		v.SetContent(markdownview.Truncate(method, "Resize to choose", width, "…"))
		return v
	}
	dialog := spaceview.DialogFrame{Theme: theme, Method: method, Width: width}
	rows, items := PathRows(method, p.Targets, width-6)
	visible := max(1, height-2)
	if p.follow {
		if pos := slices.Index(items, p.Index); pos >= 0 {
			p.Scroll = max(min(p.Scroll, pos), pos-visible+1)
		}
	}
	p.Scroll = min(p.Scroll, max(0, len(rows)-visible))
	lines := []string{dialog.Header("Choose a file")}
	for i := p.Scroll; i < min(len(rows), p.Scroll+visible); i++ {
		prefix := "  "
		if items[i] == p.Index && (i == p.Scroll || items[i-1] != p.Index) {
			p.drawn = p.Index
			prefix = spaceview.StyleText("▸ ", spaceview.Style{FG: theme.Brand, Bold: true})
		}
		lines = append(lines, dialog.Row(prefix+spaceview.StyleText(rows[i], spaceview.Style{FG: theme.Label})))
		p.rows = append(p.rows, items[i])
	}
	lines = append(lines, dialog.Row("↑↓ choose · Enter open"))
	v.SetContent(strings.Join(lines, "\n"))
	return v
}

type resolveResult struct{ result filelink.SearchResult }
type resolveTick struct{}
type checkedTarget struct {
	target filelink.Target
	err    error
	chosen bool
}

type initialResolution struct {
	ctx             context.Context
	search          *filelink.Search
	input           filelink.Input
	picker          *Picker
	result          filelink.SearchResult
	target          filelink.Target
	width, height   int
	busy, cancelled bool
	manualRetry     bool
}

func (m *initialResolution) lookup() tea.Cmd {
	if m.busy {
		return nil
	}
	m.busy = true
	return func() tea.Msg { return resolveResult{m.search.FindInputs(m.ctx, []filelink.Input{m.input})[m.input]} }
}
func (m *initialResolution) Init() tea.Cmd {
	if m.picker != nil {
		return nil
	}
	return m.lookup()
}
func (m *initialResolution) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		m.width, m.height = size.Width, size.Height
	}
	if m.picker != nil {
		index, cancel := m.picker.Handle(msg)
		if cancel {
			m.cancelled = true
			return m, tea.Quit
		}
		if index >= 0 {
			target := m.picker.Targets[index]
			m.picker = nil
			return m, m.check(target, true)
		}
		return m, nil
	}
	switch msg := msg.(type) {
	case checkedTarget:
		m.busy = false
		if msg.err == nil {
			m.target = msg.target
			return m, tea.Quit
		}
		m.result = filelink.SearchResult{Err: msg.err}
		if msg.chosen {
			m.manualRetry = true
			return m, nil
		}
		return m, tea.Tick(time.Second, func(time.Time) tea.Msg { return resolveTick{} })
	case resolveResult:
		m.busy = false
		m.result = msg.result
		switch len(m.result.Matches) {
		case 1:
			return m, m.check(m.result.Matches[0], false)
		case 0:
			return m, tea.Tick(time.Second, func(time.Time) tea.Msg { return resolveTick{} })
		default:
			m.picker = NewPicker(m.result.Matches)
		}
	case resolveTick:
		if m.manualRetry {
			return m, nil
		}
		return m, m.lookup()
	case tea.KeyPressMsg:
		switch msg.Keystroke() {
		case "q", "esc", "ctrl+c":
			m.cancelled = true
			return m, tea.Quit
		case "r":
			m.manualRetry = false
			return m, m.lookup()
		}
	}
	return m, nil
}
func (m *initialResolution) check(target filelink.Target, chosen bool) tea.Cmd {
	m.busy = true
	return func() tea.Msg {
		_, err := m.search.Check(m.ctx, target)
		return checkedTarget{target, err, chosen}
	}
}
func (m *initialResolution) View() tea.View {
	if m.picker != nil {
		return m.picker.View(m.width, m.height, ansi.WcWidth, spaceview.NewTheme(true, nil, nil))
	}
	message := "Searching for file…"
	lostRoot := errors.Is(m.result.Err, filelink.ErrSearchRootUnavailable) && !errors.Is(m.result.Err, filelink.ErrSearchRootRefused)
	if m.manualRetry || lostRoot {
		message = "File unavailable. Press r to search again."
		if m.result.Err != nil && !lostRoot {
			message += "\n" + markdownview.Plain(m.result.Err.Error())
		}
	} else if m.result.Err != nil {
		message = markdownview.Plain(m.result.Err.Error())
	} else if m.result.Roots != nil && len(m.result.Roots) == 0 {
		message = "No shared folders to search"
	} else if m.result.Roots != nil {
		message = fmt.Sprintf("File not found in %s. Watching for it.", strings.Join(m.result.Roots, ", "))
		var paths []filelink.Target
		for target := range m.result.Refusals {
			paths = append(paths, target)
		}
		slices.SortFunc(paths, func(a, b filelink.Target) int { return strings.Compare(a.Path, b.Path) })
		for _, target := range paths {
			message += "\n" + markdownview.Plain(target.Path+": "+m.result.Refusals[target].Error())
		}
	}
	v := tea.NewView(message + "\n r refresh · q quit")
	v.AltScreen = true
	return v
}

// ResolveInitial waits only until a path is selected. Once it returns, the
// normal Follow view can pin its reader, registration, format and title.
func ResolveInitial(ctx context.Context, search *filelink.Search, input filelink.Input) (filelink.Target, bool, error) {
	result := search.FindInputs(ctx, []filelink.Input{input})[input]
	if errors.Is(result.Err, filelink.ErrSearchRootRefused) {
		return filelink.Target{}, false, result.Err
	}
	if len(result.Matches) == 1 {
		t := result.Matches[0]
		_, err := search.Check(ctx, t)
		if err == nil {
			return t, true, nil
		}
	}
	m := &initialResolution{ctx: ctx, search: search, input: input, result: result}
	if len(result.Matches) > 1 {
		m.picker = NewPicker(result.Matches)
	}
	_, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithoutSignalHandler()).Run()
	if err != nil {
		return filelink.Target{}, false, err
	}
	if m.cancelled || m.target.Path == "" {
		return filelink.Target{}, false, nil
	}
	return m.target, true, nil
}
