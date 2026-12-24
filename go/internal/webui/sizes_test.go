package webui

import (
	"reflect"
	"testing"
)

func TestSizeGroups(t *testing.T) {
	got := sizeGroups([]string{"1024x1024", "704x448", "448x704", "512x512", "1600x900", "640x480"})
	want := []sizeGroup{{"Square", []string{"512x512", "1024x1024"}}, {"Landscape", []string{"640x480", "704x448", "1600x900"}}, {"Portrait", []string{"448x704"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	if got := sizeGroups([]string{"512x512"}); len(got) != 1 {
		t.Errorf("empty groups: %v", got)
	}
}
