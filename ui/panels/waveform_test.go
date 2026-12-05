package panels

import (
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/ozemin/lazycut/video"
)

var sgr = regexp.MustCompile("\x1b\\[[0-9;]*m")

func TestWaveformLinesStates(t *testing.T) {
	tests := []struct {
		name       string
		state      video.WaveformState
		peaks      []float32
		line1      string
		line2Empty bool
	}{
		{"loading", video.WaveformLoading, nil, "analyzing audio", true},
		{"unavailable", video.WaveformUnavailable, nil, "no audio track", true},
		{"ready", video.WaveformReady, []float32{1, 1, 1, 1}, "  ⣿⣿", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l1, l2 := waveformLines(tt.peaks, tt.state, 2, 1, make([]bool, 2))
			l1, l2 = sgr.ReplaceAllString(l1, ""), sgr.ReplaceAllString(l2, "")
			if !strings.Contains(l1, tt.line1) {
				t.Errorf("line1 = %q, want it to contain %q", l1, tt.line1)
			}
			if got := strings.TrimSpace(l2) == ""; got != tt.line2Empty {
				t.Errorf("line2 = %q, empty=%v, want empty=%v", l2, got, tt.line2Empty)
			}
		})
	}
}

func TestWaveformRows(t *testing.T) {
	tests := []struct {
		name        string
		peaks       []float32
		width       int
		top, bottom string
	}{
		{"full", []float32{1, 1}, 1, "⣿", "⣿"},
		{"silent", []float32{0, 0}, 1, "⠀", "⠀"},
		{"one dot left", []float32{0.25, 0}, 1, "⡀", "⠁"},
		{"two dots right", []float32{0, 0.5}, 1, "⢠", "⠘"},
		{"quiet audio still shows one dot", []float32{0.084, 0.084}, 1, "⣀", "⠉"},
		{"below silence floor is empty", []float32{0.005, 0.005}, 1, "⠀", "⠀"},
		{"downsample takes max", []float32{0, 1, 0, 0.25}, 1, "⣇", "⡏"},
		{"upsample repeats", []float32{1}, 2, "⣿⣿", "⣿⣿"},
		{"no peaks", nil, 3, "⠀⠀⠀", "⠀⠀⠀"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			top, bottom := waveformRows(tt.peaks, tt.width)
			if string(top) != tt.top || string(bottom) != tt.bottom {
				t.Errorf("waveformRows(%v, %d) = %q / %q, want %q / %q",
					tt.peaks, tt.width, string(top), string(bottom), tt.top, tt.bottom)
			}
		})
	}
}

func TestWaveformLinesSelectionColors(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI256)
	defer lipgloss.SetColorProfile(prev)

	peaks := []float32{1, 1, 1, 1, 1, 1, 1, 1}
	selected := []bool{false, true, true, false}
	top, _ := waveformLines(peaks, video.WaveformReady, 4, 2, selected)

	var got []string
	for _, m := range regexp.MustCompile("\x1b\\[38;5;(\\d+)m([^\x1b]*)").FindAllStringSubmatch(top, -1) {
		got = append(got, m[1]+":"+m[2])
	}
	want := []string{"75:⣿", "220:⣿", "136:⣿", "240:⣿"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("segments = %v, want %v", got, want)
	}
}
