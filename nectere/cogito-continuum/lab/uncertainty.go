package main

import (
	"encoding/binary"
	"strings"
	"unicode"
)

// reviewReasons prioritizes clips for human labeling. These are observable
// signals, independent of what the memory parser understood or saved.
func reviewReasons(pcm []byte, voiced bool, preview, transcript string) []string {
	reasons := []string{}
	final := reviewWords(transcript)
	switch {
	case !voiced:
		reasons = append(reasons, "No speech detected")
	case len(final) == 0:
		reasons = append(reasons, "No words recognized")
	default:
		early := reviewWords(preview)
		// A streaming prefix can end mid-word. Compare lone words only
		// against short finals, where recognizers can disagree on a split.
		if len(early) > 0 && (len(early) > 1 || len(final) <= 2) &&
			!strings.HasPrefix(strings.Join(final, ""), strings.Join(early, "")) {
			if early[0] != final[0] {
				reasons = append(reasons, "First word changed")
			} else {
				reasons = append(reasons, "Preview and final words differ")
			}
		}
	}

	// Measure the loudest 20 ms frame before automatic gain, so a long
	// pause cannot make ordinary speech look quiet. RMS 128 is about
	// -48 dBFS. Require repeated saturation to ignore isolated peaks.
	const frame = 320
	hasAudio := len(pcm) >= 2*frame
	var loudest int64
	var clipped bool
	for len(pcm) >= 2*frame {
		var energy int64
		peaks := 0
		for i := 0; i < 2*frame; i += 2 {
			v := int64(int16(binary.LittleEndian.Uint16(pcm[i:])))
			energy += v * v
			if v >= 32760 || v <= -32760 {
				peaks++
			}
		}
		loudest = max(loudest, energy)
		clipped = clipped || peaks >= 8
		pcm = pcm[2*frame:]
	}
	if clipped {
		reasons = append(reasons, "Audio may be distorted")
	} else if hasAudio && voiced && loudest < frame*128*128 {
		reasons = append(reasons, "Very quiet audio")
	}
	return reasons
}

func reviewWords(text string) []string {
	text = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
			return unicode.ToLower(r)
		case r == '\'', r == '’':
			return -1
		default:
			return ' '
		}
	}, text)
	return strings.Fields(text)
}
