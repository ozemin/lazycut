package panels

import (
	"math"

	"github.com/charmbracelet/lipgloss"

	"github.com/ozemin/lazycut/video"
)

const brailleBlank = '⠀'

// About -40 dB below the loudest peak; anything quieter is drawn as silence.
const silenceFloor = 0.01

var (
	waveformPlayedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("75"))
	waveformDimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
)

// The two-space indent lines the waveform up with the cells inside the progress bar's " [".
func waveformLines(peaks []float32, state video.WaveformState, barWidth, cursor int) (string, string) {
	switch state {
	case video.WaveformLoading:
		return "  " + waveformDimStyle.Render("analyzing audio…"), ""
	case video.WaveformUnavailable:
		return "  " + waveformDimStyle.Render("no audio track"), ""
	}

	top, bottom := waveformRows(peaks, barWidth)
	cursor = min(max(cursor, 0), barWidth)
	colorize := func(row []rune) string {
		return "  " + waveformPlayedStyle.Render(string(row[:cursor])) + waveformDimStyle.Render(string(row[cursor:]))
	}
	return colorize(top), colorize(bottom)
}

// Braille dot bits by [dot row][dot column]; rows 0-3 run top to bottom.
var brailleDots = [4][2]rune{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

func waveformRows(peaks []float32, width int) (top, bottom []rune) {
	top = make([]rune, width)
	bottom = make([]rune, width)
	for i := range width {
		top[i], bottom[i] = brailleBlank, brailleBlank
	}
	if len(peaks) == 0 {
		return top, bottom
	}

	dotCols := 2 * width
	for j := range dotCols {
		start := j * len(peaks) / dotCols
		end := max((j+1)*len(peaks)/dotCols, start+1)
		var amp float32
		for _, p := range peaks[start:end] {
			amp = max(amp, p)
		}

		dots := 0
		if amp >= silenceFloor {
			dots = min(int(math.Ceil(float64(amp)*4)), 4)
		}
		cell, col := j/2, j%2
		for d := range dots {
			top[cell] |= brailleDots[3-d][col]
			bottom[cell] |= brailleDots[d][col]
		}
	}
	return top, bottom
}
