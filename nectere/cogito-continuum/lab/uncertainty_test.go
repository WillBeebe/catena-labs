package main

import (
	"encoding/binary"
	"slices"
	"testing"
)

func TestReviewReasonsText(t *testing.T) {
	for _, tc := range []struct {
		preview, final string
		want           []string
	}{
		{"", "Where are my keys?", nil},
		{"hello", "Hello!", nil},
		{"mike", "My keys are in the bag.", nil},
		{"my keys are in the green ba", "My keys are in the green bag.", nil},
		{"it’s in a back pack", "It's in a backpack.", nil},
		{"isn't it café 2", "Isn’t it CAFÉ #2?", nil},
		{"the keys", "...", []string{"No words recognized"}},
		{"", "", []string{"No words recognized"}},
		{"ivan", "I'm in.", []string{"First word changed"}},
		{"three", "Seven.", []string{"First word changed"}},
		{"keys are in the bag", "My keys are in the bag.", []string{"First word changed"}},
		{"hold release", "Cancel release.", []string{"First word changed"}},
		{"the green bag", "The red bag.", []string{"Preview and final words differ"}},
		{"my keys are not there", "My keys are there", []string{"Preview and final words differ"}},
		{"add scan after release", "Add scan after.", []string{"Preview and final words differ"}},
	} {
		got := reviewReasons(nil, true, tc.preview, tc.final)
		if !slices.Equal(got, tc.want) {
			t.Errorf("preview %q, final %q: got %v, want %v", tc.preview, tc.final, got, tc.want)
		}
	}
}

func TestReviewReasonsAudio(t *testing.T) {
	pcm := make([]byte, 640*200)
	if got := reviewReasons(pcm, false, "", ""); !slices.Equal(got, []string{"No speech detected"}) {
		t.Fatal(got)
	}
	put := func(i int, v int16) { binary.LittleEndian.PutUint16(pcm[2*i:], uint16(v)) }
	for i := range 320 {
		put(i, -90)
	}
	if got := reviewReasons(pcm, true, "", "Yes."); !slices.Equal(got, []string{"Very quiet audio"}) {
		t.Fatal(got)
	}
	for i := range 320 {
		put(i, -1000)
	}
	if got := reviewReasons(pcm, true, "", "Yes."); len(got) != 0 {
		t.Fatalf("long silence after normal speech: %v", got)
	}
	put(0, -32768)
	if got := reviewReasons(pcm, true, "", "Yes."); len(got) != 0 {
		t.Fatalf("one isolated peak: %v", got)
	}
	for i := range 8 {
		put(320+2*i, -32768)
		put(320+2*i+1, 32767)
	}
	if got := reviewReasons(pcm, true, "no", "Yes."); !slices.Equal(got, []string{"First word changed", "Audio may be distorted"}) {
		t.Fatal(got)
	}
}
