package video

import (
	"io"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/oto/v3"
)

const (
	audioSampleRate = 48000
	audioChannels   = 2
	audioFrameBytes = audioChannels * 4
)

// oto allows one context per process.
var sharedAudioContext = sync.OnceValues(func() (*oto.Context, error) {
	ctx, ready, err := oto.NewContext(&oto.NewContextOptions{
		SampleRate:      audioSampleRate,
		ChannelCount:    audioChannels,
		Format:          oto.FormatFloat32LE,
		ApplicationName: "lazycut",
	})
	if err != nil {
		return nil, err
	}
	<-ready
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ctx, nil
})

type AudioPlayer struct {
	path    string
	context func() (*oto.Context, error)

	mu     sync.Mutex
	muted  bool
	cmd    *exec.Cmd
	player *oto.Player
}

func NewAudioPlayer(path string) *AudioPlayer {
	return &AudioPlayer{path: path, context: sharedAudioContext}
}

func audioCommand(path string, position time.Duration) *exec.Cmd {
	return exec.Command("ffmpeg",
		"-v", "error",
		"-ss", micros(position),
		"-i", path,
		"-map", "0:a:0",
		"-ac", strconv.Itoa(audioChannels),
		"-ar", strconv.Itoa(audioSampleRate),
		"-f", "f32le",
		"-",
	)
}

// Start plays the audio from position and returns the clock the picture follows: the audio
// device's, or the wall clock when there is no device to play on.
func (a *AudioPlayer) Start(position time.Duration) clock {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopLocked()

	ctx, err := a.context()
	if err != nil {
		return newWallClock(position)
	}
	cmd := audioCommand(a.path, position)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return newWallClock(position)
	}
	if err := cmd.Start(); err != nil {
		return newWallClock(position)
	}
	src := &pcmSource{r: stdout}
	player := ctx.NewPlayer(src)
	player.SetVolume(volume(a.muted))
	player.Play()
	a.cmd, a.player = cmd, player

	return newAudioClock(position, func() time.Duration {
		frames := (src.read.Load() - int64(player.BufferedSize())) / audioFrameBytes
		return time.Duration(frames) * time.Second / audioSampleRate
	}, time.Now, func() { a.stopPlayer(player) })
}

func (a *AudioPlayer) Stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopLocked()
}

// A stalled device loses its sound: if it recovered, it would play out of step with the picture.
func (a *AudioPlayer) stopPlayer(player *oto.Player) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.player == player {
		a.stopLocked()
	}
}

// Killing ffmpeg first ends the pipe read the player may be blocked in, so
// PauseAndStopReading does not wait on it.
func (a *AudioPlayer) stopLocked() {
	if a.cmd != nil {
		_ = a.cmd.Process.Kill()
		_ = a.cmd.Wait()
		a.cmd = nil
	}
	if a.player != nil {
		a.player.PauseAndStopReading()
		a.player = nil
	}
}

// Muting keeps the audio running silently, so the clock keeps following the device.
func (a *AudioPlayer) ToggleMute() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.muted = !a.muted
	if a.player != nil {
		a.player.SetVolume(volume(a.muted))
	}
}

func (a *AudioPlayer) IsMuted() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.muted
}

func volume(muted bool) float64 {
	if muted {
		return 0
	}
	return 1
}

// pcmSource feeds the device the decoded audio and then silence, so the device, and the
// clock with it, keeps running when the picture outlasts the sound.
type pcmSource struct {
	r    io.Reader
	done bool
	read atomic.Int64
}

func (s *pcmSource) Read(p []byte) (int, error) {
	n := 0
	if !s.done {
		var err error
		n, err = s.r.Read(p)
		s.done = err != nil
	}
	if s.done && n == 0 {
		n = len(p) - len(p)%audioFrameBytes
		clear(p[:n])
	}
	s.read.Add(int64(n))
	return n, nil
}
