package media

import (
	"reflect"
	"strings"
	"testing"
)

func TestScanProgress(t *testing.T) {
	in := "frame=1\nout_time_us=N/A\nprogress=continue\n" +
		"out_time_us=1000000\nprogress=continue\n" +
		"out_time_us=2000000\nout_time_us=2005000\nprogress=end\n"
	var got []float64
	scanProgress(strings.NewReader(in), 4, func(p float64) { got = append(got, p) })
	if want := []float64{25, 50, 100}; !reflect.DeepEqual(got, want) {
		t.Fatalf("progress = %v, want %v", got, want)
	}
}

func TestSoftwareExportEncoderExistsInBuild(t *testing.T) {
	ff := requireFFmpeg(t)
	r := &RecorderManager{ffmpegPath: ff}
	enc := r.softwareExportEncoder()
	if !strings.Contains(r.listEncoders(), " "+enc.Codec+" ") {
		t.Fatalf("software encoder %q is not in `ffmpeg -encoders`", enc.Codec)
	}
}
