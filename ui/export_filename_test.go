package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ozemin/lazycut/video"
)

func TestExportFilenameBackspaceRemovesWholeRune(t *testing.T) {
	m := Model{player: &video.Player{}, exportFilename: "kış.mp4ö"}
	got, _ := m.handleExportModalKey(tea.KeyMsg{Type: tea.KeyBackspace})
	if name := got.(Model).exportFilename; name != "kış.mp4" {
		t.Errorf("exportFilename = %q, want %q", name, "kış.mp4")
	}
}
