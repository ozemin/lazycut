package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"
)

const frameBufferSize = 15

const prerollTimeout = 500 * time.Millisecond

// Without backoff, a run that never yields a frame respawns ffmpeg as fast as it can fail.
const (
	maxRenderFailures  = 8
	renderBackoffStart = 50 * time.Millisecond
	renderBackoffMax   = 2 * time.Second
)

var ErrNoVideoStream = errors.New("file has no video stream")

type bufferedFrame struct {
	frame string
	pos   time.Duration
}

// session owns a single playback run. Play and Seek install a fresh one and
// cancel the previous, and the render/display goroutines only ever touch the
// session they were handed — so a retired run can never observe or close the
// live run's channel.
type session struct {
	ctx    context.Context
	cancel context.CancelFunc
	frames chan bufferedFrame
	clock  *sessionClock
}

func newSession(start time.Duration) *session {
	ctx, cancel := context.WithCancel(context.Background())
	return &session{
		ctx:    ctx,
		cancel: cancel,
		frames: make(chan bufferedFrame, frameBufferSize),
		clock:  &sessionClock{at: start},
	}
}

// late reports whether the clock has passed the frame at pos.
func (s *session) late(pos, frameInterval time.Duration) bool {
	return s.clock.Now() >= pos+frameInterval
}

type frameRequest struct {
	gen           uint64
	pos           time.Duration
	width, height int
}

type Section struct {
	In  time.Duration
	Out time.Duration
}

func (s Section) Duration() time.Duration {
	return s.Out - s.In
}

type TrimState struct {
	InPoint  *time.Duration
	OutPoint *time.Duration
}

func (t *TrimState) SetIn(pos time.Duration) {
	if t.OutPoint != nil && pos > *t.OutPoint {
		t.OutPoint = nil
	}
	t.InPoint = &pos
}

func (t *TrimState) SetOut(pos time.Duration) {
	if t.InPoint != nil && pos < *t.InPoint {
		t.InPoint = nil
	}
	t.OutPoint = &pos
}

func (t *TrimState) Clear() {
	t.InPoint = nil
	t.OutPoint = nil
}

func (t *TrimState) IsComplete() bool {
	return t.InPoint != nil && t.OutPoint != nil
}

func (t *TrimState) Duration() time.Duration {
	if !t.IsComplete() {
		return 0
	}
	return *t.OutPoint - *t.InPoint
}

type Player struct {
	path       string
	duration   time.Duration
	position   time.Duration
	playing    bool
	fps        float64
	width      int
	height     int
	properties *VideoProperties

	previewFPS int

	mu            sync.Mutex
	currentFrame  string
	session       *session
	frameInterval time.Duration

	// Scoped to the Player's lifetime, not to any caller: Close cancels it.
	ctx             context.Context
	cancel          context.CancelFunc
	pendingFrame    *frameRequest
	frameGen        uint64
	shownGen        uint64
	frameWorkerBusy bool
	frameWorker     sync.WaitGroup

	cache *FrameCache

	audioPlayer *AudioPlayer

	waveform       []float32
	waveformState  WaveformState
	waveformCancel context.CancelFunc

	Trim     TrimState
	Sections []Section
}

func (p *Player) AddSection(in, out time.Duration) {
	p.Sections = append(p.Sections, Section{In: in, Out: out})
}

func (p *Player) RemoveLastSection() {
	if len(p.Sections) > 0 {
		p.Sections = p.Sections[:len(p.Sections)-1]
	}
}

func (p *Player) ClearSections() {
	p.Sections = nil
}

func NewPlayer(path string, previewFPS int) (*Player, error) {
	props, err := GetVideoProperties(path)
	if err != nil {
		return nil, fmt.Errorf("failed to get video info: %w", err)
	}

	if props.Duration <= 0 {
		return nil, fmt.Errorf("could not determine the duration of %s", path)
	}

	if previewFPS <= 0 {
		previewFPS = 24
	}

	ctx, cancel := context.WithCancel(context.Background())
	return &Player{
		ctx:         ctx,
		cancel:      cancel,
		path:        path,
		duration:    props.Duration,
		position:    0,
		playing:     false,
		fps:         props.FPS,
		properties:  props,
		previewFPS:  previewFPS,
		cache:       NewFrameCache(DefaultCacheCapacity, props.FPS),
		audioPlayer: NewAudioPlayer(path),
	}, nil
}

func (p *Player) SetSize(width, height int) {
	p.mu.Lock()
	oldWidth, oldHeight := p.width, p.height
	p.width = width
	p.height = height
	pos := p.position
	playing := p.playing
	p.mu.Unlock()

	if !playing && width > 0 && height > 0 && (width != oldWidth || height != oldHeight) {
		p.requestFrame(pos, width, height)
	}
}

func (p *Player) Play() error {
	p.mu.Lock()
	if p.playing {
		p.mu.Unlock()
		return nil
	}
	p.playing = true
	p.pendingFrame = nil
	p.shownGen = p.frameGen
	p.frameInterval = time.Second / time.Duration(p.previewFPS)
	prev := p.session
	s := newSession(p.position)
	p.session = s
	p.mu.Unlock()

	if prev != nil {
		prev.cancel()
	}

	go p.renderLoop(s)
	go p.displayLoop(s)
	return nil
}

func (p *Player) Pause() {
	p.mu.Lock()
	if !p.playing {
		p.mu.Unlock()
		return
	}
	p.playing = false
	s := p.session
	pos := p.position
	width, height := p.width, p.height
	p.mu.Unlock()

	if s != nil {
		s.cancel()
	}

	p.audioPlayer.Stop()

	if width > 0 && height > 0 {
		p.requestFrame(pos, width, height)
	}
}

func (p *Player) Toggle() error {
	p.mu.Lock()
	playing := p.playing
	p.mu.Unlock()

	if playing {
		p.Pause()
		return nil
	}
	return p.Play()
}

func (p *Player) IsPlaying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.playing
}

func (p *Player) Position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.position
}

func (p *Player) Seek(position time.Duration) {
	p.mu.Lock()
	position = max(position, 0)
	position = min(position, p.duration)
	p.position = position
	width, height := p.width, p.height
	playing := p.playing
	var prev, s *session
	if playing {
		prev, s = p.session, newSession(position)
		p.session = s
	}
	p.mu.Unlock()

	if prev != nil {
		prev.cancel()
	}

	p.audioPlayer.Stop()

	// s is non-nil only when playback was running, so it doubles as that check.
	if s != nil {
		go p.renderLoop(s)
		go p.displayLoop(s)
		return
	}

	if width > 0 && height > 0 {
		p.requestFrame(position, width, height)
	}
}

func (p *Player) FPS() float64 {
	return p.fps
}

func (p *Player) Validate() error {
	if p.properties.Width <= 0 || p.properties.Height <= 0 {
		return ErrNoVideoStream
	}
	return nil
}

func (p *Player) Path() string {
	return p.path
}

func (p *Player) Duration() time.Duration {
	return p.duration
}

func (p *Player) Properties() *VideoProperties {
	return p.properties
}

func (p *Player) CurrentFrame() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.currentFrame
}

func (p *Player) Close() {
	// Cancel before Pause, or Pause would queue a still frame nobody will see.
	p.cancel()
	p.Pause()
	p.mu.Lock()
	s := p.session
	p.session = nil
	cancelWaveform := p.waveformCancel
	p.mu.Unlock()
	if s != nil {
		s.cancel()
	}
	if cancelWaveform != nil {
		cancelWaveform()
	}
	p.audioPlayer.Stop()
	p.frameWorker.Wait()
}

func (p *Player) ToggleMute() {
	p.audioPlayer.ToggleMute()
}

func (p *Player) IsMuted() bool {
	return p.audioPlayer.IsMuted()
}

// renderLoop is the sole closer of s.frames, which is how displayLoop learns
// the run is over.
func (p *Player) renderLoop(s *session) {
	var currentStream *FrameStream
	var renderPos time.Duration

	defer func() {
		if currentStream != nil {
			currentStream.Close()
		}
		close(s.frames)
	}()

	// Returning here instead of waiting would look like a natural EOF to displayLoop.
	if p.Validate() != nil {
		<-s.ctx.Done()
		return
	}

	failures := 0

	for {
		select {
		case <-s.ctx.Done():
			return
		default:
		}

		p.mu.Lock()
		width := p.width
		height := p.height
		frameInterval := p.frameInterval
		p.mu.Unlock()

		if width <= 0 || height <= 0 {
			time.Sleep(10 * time.Millisecond)
			continue
		}

		previewFPS := p.previewFPS
		videoWidth := p.properties.Width
		videoHeight := p.properties.Height

		if currentStream == nil || currentStream.NeedsRestart(width, height, previewFPS, videoWidth) {
			if currentStream != nil {
				currentStream.Close()
			}
			p.mu.Lock()
			renderPos = p.position
			p.mu.Unlock()

			stream, err := NewFrameStream(s.ctx, p.path, renderPos, width, height, previewFPS, videoWidth, videoHeight)
			if err != nil {
				failures++
				if !p.retryAfterFailure(s, failures) {
					return
				}
				continue
			}
			currentStream = stream
		}

		frameBytes, err := currentStream.NextFrame()
		if err != nil {
			ended := errors.Is(err, io.EOF) && currentStream.Wait() == nil
			currentStream.Close()
			currentStream = nil
			if ended || renderPos >= p.duration-frameInterval {
				return // natural EOF
			}
			failures++
			if !p.retryAfterFailure(s, failures) {
				return
			}
			continue
		}
		failures = 0

		// chafa is the slow step: a frame the clock has already passed is not worth drawing.
		if s.late(renderPos, frameInterval) {
			renderPos += frameInterval
			continue
		}

		pixW, pixH := currentStream.PixelDimensions()
		frame, err := p.renderFrameFromPixels(s.ctx, frameBytes, pixW, pixH, width, height)
		if err != nil {
			renderPos += frameInterval
			continue
		}

		p.cache.Put(renderPos, width, height, frame)

		select {
		case s.frames <- bufferedFrame{frame: frame, pos: renderPos}:
		case <-s.ctx.Done():
			return
		}

		renderPos += frameInterval
	}
}

func (p *Player) retryAfterFailure(s *session, failures int) bool {
	if failures >= maxRenderFailures {
		p.stopPlayback(s)
		return false
	}
	select {
	case <-time.After(renderBackoff(failures)):
		return true
	case <-s.ctx.Done():
		return false
	}
}

func renderBackoff(failures int) time.Duration {
	if failures < 1 {
		return renderBackoffStart
	}
	return min(renderBackoffStart<<(failures-1), renderBackoffMax)
}

// Only the live session stops playback; a Pause or Seek already stopped a retired one.
func (p *Player) stopPlayback(s *session) {
	p.mu.Lock()
	stopped := p.session == s && p.playing
	if stopped {
		p.playing = false
	}
	p.mu.Unlock()

	if stopped {
		p.audioPlayer.Stop()
	}
}

// displayLoop holds the clock and the sound until the first frame is ready
// (or prerollTimeout passes), then shows each frame when the clock reaches it.
func (p *Player) displayLoop(s *session) {
	p.mu.Lock()
	frameInterval := p.frameInterval
	p.mu.Unlock()

	// Opening the device can take ~100 ms: do it while the first frame renders, not under mu in startClock.
	_, _ = p.audioPlayer.context()

	var item bufferedFrame
	have := false
	select {
	case f, ok := <-s.frames:
		if !ok {
			p.stopPlayback(s)
			return
		}
		item, have = f, true
	case <-time.After(prerollTimeout):
	case <-s.ctx.Done():
		return
	}

	if !p.startClock(s) {
		return
	}

	for {
		if !have {
			select {
			case f, ok := <-s.frames:
				if !ok {
					p.stopPlayback(s)
					return
				}
				item = f
			case <-s.ctx.Done():
				return
			}
		}
		have = false

	catchUp:
		for s.late(item.pos, frameInterval) {
			select {
			case f, ok := <-s.frames:
				if !ok {
					break catchUp
				}
				item = f
			default:
				break catchUp
			}
		}

		if wait := item.pos - s.clock.Now(); wait > 0 {
			select {
			case <-time.After(wait):
			case <-s.ctx.Done():
				return
			}
		}

		// Cancelling does not stop a frame already taken from the channel; the
		// check under mu is what keeps a retired run from moving the position.
		p.mu.Lock()
		live := p.session == s && p.playing
		if live {
			p.currentFrame = item.frame
			p.position = item.pos
		}
		p.mu.Unlock()
		if !live {
			return
		}
	}
}

// startClock starts the sound at the current position and hands its clock to the
// session, unless a Pause or Seek retired it.
// Starting under mu means a Pause or Seek that follows will stop this sound.
func (p *Player) startClock(s *session) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.session != s || !p.playing {
		return false
	}
	s.clock.start(p.audioPlayer.Start(p.position))
	return true
}

// requestFrame keeps ffmpeg+chafa off the caller's (UI) goroutine. One worker
// renders at a time; requests that arrive meanwhile collapse into the latest.
func (p *Player) requestFrame(position time.Duration, width, height int) {
	frame, cached := p.cache.Get(position, width, height)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil {
		return
	}
	p.frameGen++
	if cached {
		p.pendingFrame = nil
		p.showStill(p.frameGen, frame)
		return
	}
	p.pendingFrame = &frameRequest{gen: p.frameGen, pos: position, width: width, height: height}
	if !p.frameWorkerBusy {
		p.frameWorkerBusy = true
		// Add under mu after the ctx check, so Close's Wait cannot miss a worker.
		p.frameWorker.Add(1)
		go p.renderPendingFrames()
	}
}

func (p *Player) renderPendingFrames() {
	defer p.frameWorker.Done()
	for {
		p.mu.Lock()
		req := p.pendingFrame
		p.pendingFrame = nil
		if req == nil {
			p.frameWorkerBusy = false
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()

		frame, err := p.renderFrame(p.ctx, req.pos, req.width, req.height)
		if err != nil {
			continue
		}
		p.cache.Put(req.pos, req.width, req.height, frame)

		p.mu.Lock()
		p.showStill(req.gen, frame)
		p.mu.Unlock()
	}
}

// Caller holds mu. Playback owns currentFrame, and Play marks every earlier
// request stale, as does a newer still already on screen.
func (p *Player) showStill(gen uint64, frame string) {
	if !p.playing && gen > p.shownGen {
		p.currentFrame = frame
		p.shownGen = gen
	}
}

func (p *Player) renderFrame(ctx context.Context, position time.Duration, width, height int) (string, error) {
	pixW, pixH := computePixelDimensions(width, height, p.properties.Width, p.properties.Height)

	ffmpegCmd := exec.CommandContext(ctx, "ffmpeg",
		"-ss", micros(position),
		"-i", p.path,
		"-vf", fmt.Sprintf("scale=%d:%d:flags=fast_bilinear", pixW, pixH),
		"-frames:v", "1",
		"-f", "rawvideo",
		"-pix_fmt", "rgba",
		"-loglevel", "error",
		"-",
	)

	var pixelData bytes.Buffer
	ffmpegCmd.Stdout = &pixelData
	if err := ffmpegCmd.Run(); err != nil {
		return "", err
	}

	return p.renderFrameFromPixels(ctx, pixelData.Bytes(), pixW, pixH, width, height)
}

func (p *Player) renderFrameFromPixels(ctx context.Context, pixels []byte, pixW, pixH, termW, termH int) (string, error) {
	return renderChafa(ctx, pixels, pixW, pixH, termW, termH)
}
