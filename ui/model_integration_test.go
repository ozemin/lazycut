//go:build integration

package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ozemin/lazycut/video"
)

func synth(t testing.TB, name string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	out := filepath.Join(t.TempDir(), name)
	full := append([]string{"-y", "-v", "error"}, args...)
	full = append(full, out)
	if b, err := exec.Command("ffmpeg", full...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, b)
	}
	return out
}

func TestModelSize(t *testing.T) {
	t.Logf("unsafe.Sizeof(Model{}) = %d bytes", unsafe.Sizeof(Model{}))
}

// fps==0 (audio-only or unparsable r_frame_rate) => integer division by zero in Update.
func TestUpdateWithZeroFPS(t *testing.T) {
	path := synth(t, "audio.m4a", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "2", "-c:a", "aac")
	player, err := video.NewPlayer(path, 24)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	defer player.Close()
	t.Logf("FPS()=%.2f", player.FPS())
	m := NewModel(player)
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("Update panicked on first keypress: %v", r)
		}
	}()
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
}

func TestExportModalKeysCancelExport(t *testing.T) {
	path := synth(t, "v.mp4", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=30", "-t", "2", "-c:v", "libx264", "-preset", "ultrafast")
	player, err := video.NewPlayer(path, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	for _, key := range []tea.KeyType{tea.KeyEsc, tea.KeyCtrlC} {
		t.Run(key.String(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m := NewModel(player)
			m.showExportModal = true
			m.exporting = true
			m.exportCancel = cancel
			m.Update(tea.KeyMsg{Type: key})
			if ctx.Err() == nil {
				t.Error("export was not cancelled")
			}
		})
	}
}

func TestOpeningExportModalPausesPlayback(t *testing.T) {
	path := synth(t, "v.mp4", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=30", "-t", "3", "-c:v", "libx264", "-preset", "ultrafast")
	player, err := video.NewPlayer(path, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	player.ToggleMute()
	player.SetSize(80, 24)
	player.AddSection(0, time.Second)
	if err := player.Play(); err != nil {
		t.Fatal(err)
	}

	m := NewModel(player)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if player.IsPlaying() {
		t.Error("playback continued behind the export modal")
	}
}

func TestPreviewStopsOnSectionOut(t *testing.T) {
	path := synth(t, "v.mp4", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=30", "-t", "3", "-c:v", "libx264", "-preset", "ultrafast")
	player, err := video.NewPlayer(path, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	player.ToggleMute()
	player.SetSize(80, 24)
	out := 1520 * time.Millisecond
	player.AddSection(time.Second, out)

	var m tea.Model = NewModel(player)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	deadline := time.Now().Add(5 * time.Second)
	for player.IsPlaying() && time.Now().Before(deadline) {
		time.Sleep(time.Second / tickFPS)
		m, _ = m.Update(TickMsg(time.Now()))
	}

	if player.IsPlaying() {
		t.Fatal("preview did not stop")
	}
	if got := player.Position(); got != out {
		t.Errorf("preview stopped at %v, want the section's Out %v", got, out)
	}
}

func BenchmarkView(b *testing.B) {
	path := synth(b, "v.mp4", "-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=30", "-t", "2", "-c:v", "libx264", "-preset", "ultrafast")
	player, err := video.NewPlayer(path, 24)
	if err != nil {
		b.Fatal(err)
	}
	defer player.Close()
	for _, sz := range []struct{ w, h int }{{200, 50}, {300, 80}} {
		m := NewModel(player)
		m.splashDone = true
		m.width, m.height = sz.w, sz.h
		dims := CalculatePanelDimensions(sz.w, sz.h)
		player.SetSize(dims.PreviewContentWidth, dims.PreviewContentHeight)
		before := player.CurrentFrame()
		deadline := time.Now().Add(5 * time.Second)
		for player.CurrentFrame() == before && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if player.CurrentFrame() == "" {
			b.Fatal("no frame rendered")
		}
		b.Run(fmt.Sprintf("term%dx%d", sz.w, sz.h), func(b *testing.B) {
			b.ReportAllocs()
			var n int
			for b.Loop() {
				n = len(m.View())
			}
			b.ReportMetric(float64(n), "view-bytes")
		})
	}
	_ = os.Stderr
}
