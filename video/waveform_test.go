package video

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"testing"
	"testing/iotest"
)

func s16le(samples ...int16) *bytes.Reader {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, samples)
	return bytes.NewReader(buf.Bytes())
}

func TestComputePeaksBucketsAndNormalizes(t *testing.T) {
	got, err := computePeaks(s16le(100, -200, 0, 0, 50, -50, 400, 0), 8, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := []float32{0.5, 0, 0.125, 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("computePeaks = %v, want %v", got, want)
	}
}

func TestComputePeaksSurvivesSplitSamples(t *testing.T) {
	got, err := computePeaks(iotest.OneByteReader(s16le(100, -200, 0, 0, 50, -50, 400, 0)), 8, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := []float32{0.5, 0, 0.125, 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("computePeaks = %v, want %v", got, want)
	}
}

func TestComputePeaksHandlesMinInt16(t *testing.T) {
	got, err := computePeaks(s16le(-32768, 16384), 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []float32{1, 0.5}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("computePeaks = %v, want %v", got, want)
	}
}

func TestComputePeaksOverrunGoesToLastBucket(t *testing.T) {
	got, err := computePeaks(s16le(10, 10, 10, 1000), 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []float32{0.01, 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("computePeaks = %v, want %v", got, want)
	}
}

func TestComputePeaksSilenceIsFlat(t *testing.T) {
	got, err := computePeaks(s16le(0, 0, 0, 0), 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []float32{0, 0}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("computePeaks = %v, want %v", got, want)
	}
}

func TestComputePeaksEmptyInputIsError(t *testing.T) {
	if _, err := computePeaks(s16le(), 4, 2); err == nil {
		t.Error("computePeaks on empty input returned nil error")
	}
}
