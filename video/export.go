package video

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// yuv420p forces 8-bit output: 10-bit HDR sources otherwise yield High 10
// H.264, which QuickTime cannot decode.
var reencodeArgs = []string{
	"-c:v", "libx264", "-crf", "18", "-preset", "veryfast", "-pix_fmt", "yuv420p",
	"-c:a", "aac", "-movflags", "+faststart",
}

type MultiExportOptions struct {
	Input       string
	Output      string
	Sections    []Section
	AspectRatio AspectRatio
	Width       int
	Height      int
}

func ExportSeparate(ctx context.Context, opts MultiExportOptions, progress chan<- float64) ([]string, error) {
	defer close(progress)

	total := len(opts.Sections)
	if total == 0 {
		return nil, fmt.Errorf("no sections to export")
	}

	base, ext := outputBaseAndExt(opts.Input, opts.Output)
	dir := filepath.Dir(opts.Input)
	if opts.Output != "" && filepath.IsAbs(opts.Output) {
		dir = filepath.Dir(opts.Output)
	}

	var outputs []string
	for i, sec := range opts.Sections {
		numberedOut := filepath.Join(dir, fmt.Sprintf("%s_%03d%s", base, i+1, ext))

		sectionProgress := make(chan float64, 100)
		done := make(chan struct{})
		go func(ch <-chan float64, idx int) {
			defer close(done)
			for p := range ch {
				combined := (float64(idx) + p) / float64(total)
				select {
				case progress <- combined:
				default:
				}
			}
		}(sectionProgress, i)

		singleOpts := ExportOptions{
			Input:       opts.Input,
			Output:      numberedOut,
			InPoint:     sec.In,
			OutPoint:    sec.Out,
			AspectRatio: opts.AspectRatio,
			Width:       opts.Width,
			Height:      opts.Height,
		}
		out, err := ExportWithProgress(ctx, singleOpts, sectionProgress)
		<-done // the forwarder must not send after the deferred close(progress)
		if err != nil {
			return outputs, fmt.Errorf("section %d: %w", i+1, err)
		}
		outputs = append(outputs, out)
	}

	return outputs, nil
}

// ExportConcatenated re-encodes all sections into a single file in one ffmpeg
// pass. Stream-copied sections cannot be joined: each starts at the keyframe
// before its in point, and the concat demuxer keeps that pre-roll, so sections
// overlap.
func ExportConcatenated(ctx context.Context, opts MultiExportOptions, progress chan<- float64) (string, error) {
	defer close(progress)

	if len(opts.Sections) == 0 {
		return "", fmt.Errorf("no sections to export")
	}

	ext := filepath.Ext(opts.Input)
	if opts.Output != "" && filepath.Ext(opts.Output) != "" {
		ext = filepath.Ext(opts.Output)
	}

	output := opts.Output
	if output == "" {
		output = generateOutputName(opts.Input)
	} else {
		dir := filepath.Dir(opts.Input)
		outExt := filepath.Ext(opts.Output)
		if outExt == "" {
			output = output + ext
		}
		if !filepath.IsAbs(output) {
			output = filepath.Join(dir, output)
		}
	}

	hasAudio, err := hasAudioStream(opts.Input)
	if err != nil {
		return "", err
	}

	var filter, concatInputs strings.Builder
	var total time.Duration
	for i, sec := range opts.Sections {
		start, end := micros(sec.In), micros(sec.Out)
		fmt.Fprintf(&filter, "[0:v]trim=start=%s:end=%s,setpts=PTS-STARTPTS[v%d];", start, end, i)
		fmt.Fprintf(&concatInputs, "[v%d]", i)
		if hasAudio {
			fmt.Fprintf(&filter, "[0:a]atrim=start=%s:end=%s,asetpts=PTS-STARTPTS[a%d];", start, end, i)
			fmt.Fprintf(&concatInputs, "[a%d]", i)
		}
		total += sec.Duration()
	}

	var cropFilter string
	if opts.AspectRatio != AspectOriginal && opts.Width > 0 && opts.Height > 0 {
		cropFilter = buildCropFilter(opts.Width, opts.Height, opts.AspectRatio)
	}
	videoOut := "[v]"
	if cropFilter != "" {
		videoOut = "[vcat]"
	}
	audioOut, audioCount := "", 0
	if hasAudio {
		audioOut, audioCount = "[a]", 1
	}
	fmt.Fprintf(&filter, "%sconcat=n=%d:v=1:a=%d%s%s",
		concatInputs.String(), len(opts.Sections), audioCount, videoOut, audioOut)
	if cropFilter != "" {
		fmt.Fprintf(&filter, ";[vcat]%s[v]", cropFilter)
	}

	args := []string{"-y", "-i", opts.Input, "-filter_complex", filter.String(), "-map", "[v]"}
	if hasAudio {
		args = append(args, "-map", "[a]")
	}
	args = append(args, reencodeArgs...)
	args = append(args, "-progress", "pipe:2", output)

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", fmt.Errorf("failed to get stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("failed to start ffmpeg: %w", err)
	}

	totalMicros := float64(total.Microseconds())
	scanner := bufio.NewScanner(stderr)
	for scanner.Scan() {
		timeStr, ok := strings.CutPrefix(scanner.Text(), "out_time_us=")
		if !ok {
			continue
		}
		if micros, err := strconv.ParseFloat(timeStr, 64); err == nil && totalMicros > 0 {
			select {
			case progress <- min(micros/totalMicros, 1.0):
			default:
			}
		}
	}

	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			_ = os.Remove(output)
			return "", ctx.Err()
		}
		return "", fmt.Errorf("concat failed: %w", err)
	}

	progress <- 1.0
	return output, nil
}

func hasAudioStream(path string) (bool, error) {
	out, err := exec.Command("ffprobe", "-v", "error",
		"-select_streams", "a", "-show_entries", "stream=index", "-of", "csv=p=0", path).Output()
	if err != nil {
		return false, fmt.Errorf("ffprobe failed: %w", err)
	}
	return strings.TrimSpace(string(out)) != "", nil
}

func outputBaseAndExt(input, output string) (base, ext string) {
	ext = filepath.Ext(input)
	if output != "" {
		outExt := filepath.Ext(output)
		if outExt != "" {
			ext = outExt
			base = strings.TrimSuffix(filepath.Base(output), outExt)
		} else {
			base = filepath.Base(output)
		}
	} else {
		base = strings.TrimSuffix(filepath.Base(input), ext) + "_trimmed"
	}
	return base, ext
}

type AspectRatio int

const (
	AspectOriginal AspectRatio = iota
	Aspect16x9
	Aspect9x16
	Aspect1x1
	Aspect4x5
)

var AspectRatioOptions = []struct {
	Ratio AspectRatio
	Label string
	W, H  int // 0,0 means original
}{
	{AspectOriginal, "Original", 0, 0},
	{Aspect16x9, "16:9", 16, 9},
	{Aspect9x16, "9:16", 9, 16},
	{Aspect1x1, "1:1", 1, 1},
	{Aspect4x5, "4:5", 4, 5},
}

type ExportOptions struct {
	Input       string
	Output      string
	InPoint     time.Duration
	OutPoint    time.Duration
	AspectRatio AspectRatio
	Width       int
	Height      int
}

func BuildFFmpegCommand(opts ExportOptions) string {
	output := opts.Output
	if output == "" {
		output = generateOutputName(opts.Input)
	}
	duration := opts.OutPoint - opts.InPoint

	args := []string{
		"ffmpeg", "-y",
		"-ss", micros(opts.InPoint),
		"-i", filepath.Base(opts.Input),
		"-t", micros(duration),
	}

	if opts.AspectRatio != AspectOriginal && opts.Width > 0 && opts.Height > 0 {
		cropFilter := buildCropFilter(opts.Width, opts.Height, opts.AspectRatio)
		if cropFilter != "" {
			args = append(args, "-vf", cropFilter)
			args = append(args, reencodeArgs...)
		}
	} else {
		args = append(args, copyArgs(opts.Input, output)...)
	}

	args = append(args, filepath.Base(output))
	return strings.Join(args, " ")
}

// Another container may reject the source's subtitle or attachment codecs, and
// data streams often fail to mux even into their own container.
func copyArgs(input, output string) []string {
	outExt := filepath.Ext(output)
	if outExt == "" || strings.EqualFold(outExt, filepath.Ext(input)) {
		return []string{"-map", "0", "-map", "-0:d", "-c", "copy"}
	}
	return []string{"-c", "copy"}
}

func ExportWithProgress(ctx context.Context, opts ExportOptions, progress chan<- float64) (string, error) {
	defer close(progress)

	output := opts.Output
	if output == "" {
		output = generateOutputName(opts.Input)
	} else {
		dir := filepath.Dir(opts.Input)
		ext := filepath.Ext(opts.Input)
		if filepath.Ext(output) == "" {
			output = output + ext
		}
		if !filepath.IsAbs(output) {
			output = filepath.Join(dir, output)
		}
	}
	duration := opts.OutPoint - opts.InPoint
	totalMicros := float64(duration.Microseconds())

	args := []string{
		"-y", "-v", "error",
		"-ss", micros(opts.InPoint),
		"-i", opts.Input,
		"-t", micros(duration),
		"-progress", "pipe:1",
	}

	if opts.AspectRatio != AspectOriginal && opts.Width > 0 && opts.Height > 0 {
		cropFilter := buildCropFilter(opts.Width, opts.Height, opts.AspectRatio)
		if cropFilter != "" {
			args = append(args, "-vf", cropFilter)
			args = append(args, reencodeArgs...)
		}
	} else {
		args = append(args, copyArgs(opts.Input, output)...)
	}

	args = append(args, output)

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("failed to get stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("failed to start ffmpeg: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "out_time_us=") {
			timeStr := strings.TrimPrefix(line, "out_time_us=")
			if micros, err := strconv.ParseFloat(timeStr, 64); err == nil && totalMicros > 0 {
				p := min(micros/totalMicros, 1.0)
				select {
				case progress <- p:
				default:
				}
			}
		}
	}

	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			_ = os.Remove(output)
			return "", ctx.Err()
		}
		return "", fmt.Errorf("ffmpeg failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}

	progress <- 1.0
	return output, nil
}

func buildCropFilter(srcW, srcH int, ratio AspectRatio) string {
	var targetW, targetH int
	for _, opt := range AspectRatioOptions {
		if opt.Ratio == ratio {
			targetW, targetH = opt.W, opt.H
			break
		}
	}
	if targetW == 0 || targetH == 0 {
		return ""
	}

	srcRatio := float64(srcW) / float64(srcH)
	targetRatio := float64(targetW) / float64(targetH)

	var cropW, cropH int
	if srcRatio > targetRatio {
		cropH = srcH
		cropW = int(float64(srcH) * targetRatio)
	} else {
		cropW = srcW
		cropH = int(float64(srcW) / targetRatio)
	}

	// H.264 requires even dimensions
	cropW = cropW &^ 1
	cropH = cropH &^ 1

	return fmt.Sprintf("crop=%d:%d", cropW, cropH)
}

func generateOutputName(input string) string {
	dir := filepath.Dir(input)
	ext := filepath.Ext(input)
	base := strings.TrimSuffix(filepath.Base(input), ext)

	trimmedPath := filepath.Join(dir, base+"_trimmed"+ext)
	if !fileExists(trimmedPath) {
		return trimmedPath
	}

	for i := 1; i <= 999; i++ {
		numberedPath := filepath.Join(dir, fmt.Sprintf("%s_%03d%s", base, i, ext))
		if !fileExists(numberedPath) {
			return numberedPath
		}
	}

	return filepath.Join(dir, base+"_trimmed_new"+ext)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
