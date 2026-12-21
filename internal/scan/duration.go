package scan

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	mp4 "github.com/abema/go-mp4"
)

// ProbeDuration returns a video's duration in milliseconds. MP4-family files
// are parsed natively; other containers use ffprobe when it is installed.
func ProbeDuration(path string) (int64, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v", ".mov":
		d, err := mp4Duration(path)
		if err == nil && d > 0 {
			return d, nil
		}
		if fd, ferr := ffprobeDuration(path); ferr == nil {
			return fd, nil
		}
		if err == nil {
			err = errors.New("no duration in mvhd box")
		}
		return 0, err
	default:
		return ffprobeDuration(path)
	}
}

func mp4Duration(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	boxes, err := mp4.ExtractBoxWithPayload(f, nil, mp4.BoxPath{mp4.BoxTypeMoov(), mp4.BoxTypeMvhd()})
	if err != nil {
		return 0, err
	}
	if len(boxes) == 0 {
		return 0, errors.New("no moov/mvhd box")
	}
	mvhd, ok := boxes[0].Payload.(*mp4.Mvhd)
	if !ok || mvhd.Timescale == 0 {
		return 0, errors.New("invalid mvhd box")
	}
	return int64(mvhd.GetDuration() * 1000 / uint64(mvhd.Timescale)), nil
}

func ffprobeDuration(path string) (int64, error) {
	bin, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0, fmt.Errorf("unsupported container and ffprobe not installed")
	}
	out, err := exec.Command(bin, "-v", "error", "-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1", path).Output()
	if err != nil {
		return 0, fmt.Errorf("ffprobe: %w", err)
	}
	secs, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		return 0, fmt.Errorf("ffprobe output %q: %w", out, err)
	}
	return int64(secs * 1000), nil
}
