package tui

import (
	"cmp"
	"fmt"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"torro/internal/engine"
)

type client interface {
	Snapshot() engine.Snapshot
	Add(source, folder string) (bool, error)
	SetDefault(folder string) error
	Toggle(key string) error
	Remove(key string) error
	ChangeFolder(key, folder string) error
	Retry(key string) error
}

type screen int

const (
	list screen = iota
	add
	settings
	details
	remove
	changeFolder
)

type snapshotMsg engine.Snapshot
type refreshMsg struct{}
type resultMsg struct {
	err error
}
type Notice string

type model struct {
	client   client
	initial  string
	snapshot engine.Snapshot
	selected string
	width    int
	height   int
	screen   screen
	target   engine.Row
	fields   []textinput.Model
	field    int
	info     string
	running  bool
	welcome  bool
}

func New(client client, initial string) tea.Model {
	return &model{client: client, initial: initial, width: 80, height: 24, running: initial != "", welcome: true}
}

func (m *model) Init() tea.Cmd {
	update := m.refresh()
	if m.initial == "" {
		return update
	}
	source := m.initial
	return tea.Batch(update, operation(func() error {
		_, err := m.client.Add(source, "")
		return err
	}))
}

func (m *model) refresh() tea.Cmd {
	return func() tea.Msg { return snapshotMsg(m.client.Snapshot()) }
}

func refreshAfter(delay time.Duration) tea.Cmd {
	return tea.Tick(delay, func(time.Time) tea.Msg { return refreshMsg{} })
}

func operation(action func() error) tea.Cmd {
	return func() tea.Msg { return resultMsg{err: action()} }
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resizeFields()
	case snapshotMsg:
		oldIndex := m.index()
		m.snapshot = engine.Snapshot(msg)
		if m.index() == -1 && len(m.snapshot.Rows) != 0 {
			m.selected = m.snapshot.Rows[clamp(oldIndex, 0, len(m.snapshot.Rows)-1)].ID
		}
		return m, refreshAfter(time.Second)
	case refreshMsg:
		return m, m.refresh()
	case resultMsg:
		m.running = false
		if msg.err != nil {
			m.info = "Error: " + msg.err.Error()
		}
	case Notice:
		m.info = string(msg)
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m, m.key(msg)
	}
	if len(m.fields) != 0 {
		field, cmd := m.fields[m.field].Update(msg)
		m.fields[m.field] = field
		return m, cmd
	}
	return m, nil
}

func clamp(n, lower, upper int) int { return max(lower, min(n, upper)) }

func (m *model) index() int {
	for i, row := range m.snapshot.Rows {
		if row.ID == m.selected {
			return i
		}
	}
	return -1
}

func (m *model) key(key tea.KeyPressMsg) tea.Cmd {
	name := key.String()
	if name == "q" && len(m.fields) == 0 {
		return tea.Quit
	}
	if m.screen != list && name == "esc" {
		m.closeScreen()
		return nil
	}
	switch m.screen {
	case list:
		return m.listKey(name)
	case details:
		row := m.detailRow()
		if name == "enter" {
			m.closeScreen()
		} else if name == "f" && row.FolderError && !m.running {
			return m.folderForm(row)
		} else if name == "r" && row.Error != "" && !m.running {
			id := row.ID
			return m.run(func() error { return m.client.Retry(id) })
		}
	case remove:
		if name == "enter" || name == "y" {
			id := m.target.ID
			return m.run(func() error { return m.client.Remove(id) })
		}
	default:
		return m.formKey(key)
	}
	return nil
}

func (m *model) listKey(key string) tea.Cmd {
	if key == "?" {
		m.welcome = !m.welcome
		return nil
	}
	m.welcome = false
	switch key {
	case "up", "k", "down", "j", "home", "end", "pgup", "pgdown":
		m.move(key)
		return nil
	}
	if key == "enter" {
		if i := m.index(); i >= 0 {
			m.target, m.screen = m.snapshot.Rows[i], details
		}
		return nil
	}
	if m.running {
		return nil
	}
	switch key {
	case "a":
		m.info = ""
		return m.form(add, "", m.snapshot.DefaultDir)
	case "s":
		m.info = ""
		return m.form(settings, m.snapshot.DefaultDir)
	}
	i := m.index()
	if i < 0 {
		return nil
	}
	row := m.snapshot.Rows[i]
	switch key {
	case "d":
		m.target, m.screen = row, remove
	case "space":
		return m.run(func() error { return m.client.Toggle(row.ID) })
	case "r":
		if row.Error != "" {
			return m.run(func() error { return m.client.Retry(row.ID) })
		}
	case "f":
		if row.FolderError {
			return m.folderForm(row)
		}
	}
	return nil
}

func (m *model) move(key string) {
	count := len(m.snapshot.Rows)
	if count == 0 {
		return
	}
	i := m.index()
	switch key {
	case "up", "k":
		i--
	case "down", "j":
		i++
	case "home":
		i = 0
	case "end":
		i = count - 1
	case "pgup":
		i -= m.visibleRows()
	case "pgdown":
		i += m.visibleRows()
	}
	m.selected = m.snapshot.Rows[clamp(i, 0, count-1)].ID
}

func (m *model) folderForm(row engine.Row) tea.Cmd {
	m.target = row
	m.info = ""
	return m.form(changeFolder, m.snapshot.DefaultDir)
}

func (m *model) form(s screen, values ...string) tea.Cmd {
	m.screen, m.field = s, 0
	m.fields = make([]textinput.Model, len(values))
	for i, value := range values {
		input := textinput.New()
		input.Prompt = "> "
		input.SetValue(value)
		m.fields[i] = input
	}
	m.resizeFields()
	return m.fields[0].Focus()
}

func (m *model) resizeFields() {
	for i := range m.fields {
		m.fields[i].SetWidth(max(1, min(100, m.width-4)))
	}
}

func (m *model) formKey(key tea.KeyPressMsg) tea.Cmd {
	switch key.String() {
	case "tab", "shift+tab":
		if len(m.fields) > 1 {
			m.fields[m.field].Blur()
			m.field = 1 - m.field
			return m.fields[m.field].Focus()
		}
		return nil
	case "enter":
		value := m.fields[0].Value()
		switch m.screen {
		case add:
			folder := m.fields[1].Value()
			return m.run(func() error {
				_, err := m.client.Add(value, folder)
				return err
			})
		case settings:
			return m.run(func() error { return m.client.SetDefault(value) })
		case changeFolder:
			id := m.target.ID
			return m.run(func() error { return m.client.ChangeFolder(id, value) })
		}
	}
	field, cmd := m.fields[m.field].Update(key)
	m.fields[m.field] = field
	return cmd
}

func (m *model) run(action func() error) tea.Cmd {
	m.closeScreen()
	m.info = ""
	m.running = true
	return operation(action)
}

func (m *model) closeScreen() {
	m.screen, m.fields = list, nil
}

const listChromeLines = 7

func (m *model) visibleRows() int {
	height := max(1, m.height-listChromeLines-len(m.listHeader()))
	if m.width < 90 {
		height = max(1, height/2)
	}
	return height
}

func (m *model) View() tea.View {
	lines := []string{"Torro", ""}
	switch m.screen {
	case list:
		lines = append(m.listHeader(), m.listLines()...)
	case details:
		row := m.detailRow()
		lines = append(lines, display(row.Name), "Data path")
		lines = append(lines, m.wrap(row.Dir)...)
		lines = append(lines, fmt.Sprintf("Connected peers: %d", row.Peers))
		if row.TrackerAnnounce.IsZero() {
			lines = append(lines, "Tracker response: —")
		} else {
			lines = append(lines, "Last successful tracker request: "+row.TrackerAnnounce.Local().Format("2006-01-02 15:04:05"))
		}
		if row.Error != "" {
			lines = append(lines, m.wrap(row.Error)...)
			lines = append(lines, "r Retry")
		}
		if row.FolderError {
			lines = append(lines, "f Choose another folder")
		}
		lines = append(lines, "", "Esc Back")
	case remove:
		lines = append(lines, "Remove torrent “"+display(m.target.Name)+"” from the list?",
			"Downloaded files stay on disk.", "", "Enter Remove  Esc Cancel")
	default:
		lines = append(lines, m.formLines()...)
	}
	if m.running {
		lines = append(lines, "", "Working…")
	}
	if m.info != "" {
		lines = append(lines, "")
		lines = append(lines, m.wrap(m.info)...)
	}
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], max(1, m.width), "…")
	}
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}

func (m *model) detailRow() engine.Row {
	if i := m.index(); i >= 0 && m.snapshot.Rows[i].ID == m.target.ID {
		return m.snapshot.Rows[i]
	}
	return m.target
}

func (m *model) wrap(value string) []string {
	return strings.Split(ansi.Hardwrap(display(value), max(1, m.width), true), "\n")
}

func (m *model) listLines() []string {
	lines := make([]string, 0)
	if len(m.snapshot.Rows) == 0 {
		lines = append(lines, "No torrents yet")
	} else {
		count := m.visibleRows()
		selected := max(0, m.index())
		start := clamp(selected-count+1, 0, max(0, len(m.snapshot.Rows)-count))
		end := min(start+count, len(m.snapshot.Rows))
		if m.width >= 90 {
			lines = append(lines, tableLine(" ", "Name", "Status", "%", "↓ B/s", "↑ B/s", "Seeds", "Leechers", "Peers", "ETA", m.width))
		}
		for _, row := range m.snapshot.Rows[start:end] {
			lines = append(lines, rowLines(row, row.ID == m.selected, m.width)...)
		}
		row := m.snapshot.Rows[selected]
		if row.Error != "" {
			lines = append(lines, display(row.Error), "r Retry")
		}
		if row.FolderError {
			lines = append(lines, "f Choose another folder")
		}
	}
	return append(lines, "", "↑↓ Navigate  a Add  Enter Details  Space Pause/Resume",
		"d Remove  s Settings  ? About Torro  q / Ctrl+C Quit")
}

func (m *model) formLines() []string {
	var lines []string
	switch m.screen {
	case add:
		lines = []string{"Add torrent", "", "Magnet link or .torrent path",
			m.fields[0].View(), "", "Download folder", m.fields[1].View(),
			"", "Tab Next field  Enter Add  Esc Cancel"}
	case settings:
		lines = []string{"Settings", "", "Default download folder", m.fields[0].View(),
			"", "Enter Save  Esc Cancel"}
	case changeFolder:
		lines = []string{"Choose another folder", "", display(m.target.Name),
			"Current path: " + display(m.target.Dir), "", "Download folder", m.fields[0].View(),
			"", "Enter Verify and save  Esc Cancel"}
	}
	return lines
}

func display(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}

func tableLine(marker, name, status, progress, download, upload, seeds, leeches, peers, eta string, width int) string {
	return marker + " " + cell(name, width-78) + " " + cell(status, 16) + " " +
		cell(progress, 7) + " " + cell(download, 8) + " " + cell(upload, 8) + " " +
		cell(seeds, 5) + " " + cell(leeches, 8) + " " + cell(peers, 5) + " " + eta
}

func cell(value string, width int) string {
	value = ansi.Truncate(value, width, "…")
	return value + strings.Repeat(" ", max(0, width-ansi.StringWidth(value)))
}

func rowLines(row engine.Row, selected bool, width int) []string {
	marker := " "
	if selected {
		marker = "›"
	}
	progress, seeds, leeches := "—", "—", "—"
	if row.Metadata && row.Total > 0 {
		progress = fmt.Sprintf("%.1f%%", float64(row.Completed)*100/float64(row.Total))
	}
	if !row.TrackerAnnounce.IsZero() {
		seeds, leeches = fmt.Sprint(row.Seeds), fmt.Sprint(row.Leeches)
	}
	download, upload := fmt.Sprint(row.Download), fmt.Sprint(row.Upload)
	eta, state := duration(row.ETA), status(row)
	name := display(cmp.Or(row.Name, row.ID))
	if width >= 90 {
		return []string{tableLine(marker, name, state, progress, download, upload, seeds, leeches, fmt.Sprint(row.Peers), eta, width)}
	}
	return []string{fmt.Sprintf("%s %s  %s  %s", marker, cell(name, max(1, width-28)), state, progress),
		fmt.Sprintf("  Peers %d  ↓%s ↑%s B/s  Seeds %s  Leechers %s  ETA %s", row.Peers, download, upload, seeds, leeches, eta)}
}
