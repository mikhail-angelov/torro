package tui

import (
	_ "embed"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const repositoryURL = "https://github.com/mikhail-angelov/torro"

//go:embed toro.ansi
var bull string

func (m *model) listHeader() []string {
	if !m.welcome {
		return []string{"Torro", ""}
	}
	title := lipgloss.NewStyle().Bold(true).Render("Torro")
	link := lipgloss.NewStyle().Underline(true).Render(repositoryURL)
	about := []string{
		title,
		"Local BitTorrent client",
		"For macOS and Linux",
		"Download and seed",
		".torrent and magnet links",
		"",
		"By Mikhail Angelov",
	}
	art := strings.TrimRight(bull, "\r\n")
	artHeight := strings.Count(art, "\n") + 1
	minListLines := 2
	if m.width < 90 {
		minListLines = 4
	}
	if m.height < artHeight+6 ||
		(len(m.snapshot.Rows) > 1 && m.height < artHeight+1+listChromeLines+minListLines) {
		return append(about, link, "")
	}

	width := lipgloss.Width(art) + 3
	if m.width >= width+ansi.StringWidth(link) {
		header := lipgloss.JoinHorizontal(lipgloss.Center, art, "   ", strings.Join(append(about, link), "\n"))
		return append(strings.Split(header, "\n"), "")
	}
	if m.width >= width+lipgloss.Width(strings.Join(about, "\n")) {
		header := lipgloss.JoinHorizontal(lipgloss.Center, art, "   ", strings.Join(about, "\n"))
		return append(strings.Split(header, "\n"), link)
	}
	if m.width >= lipgloss.Width(art) && m.height >= artHeight+len(about)+7+minListLines {
		return append(strings.Split(art, "\n"), append(about, link, "")...)
	}
	return append(about, link, "")
}
