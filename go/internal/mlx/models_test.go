package mlx

import "testing"

func TestOf(t *testing.T) {
	info := Info{Models: []Model{{"big", KindImage, 9}, {"unsized", KindImage, 0}, {"talk", KindChat, 1}, {"b", KindImage, 2}, {"a", "", 2}, {"film", KindOther, 1}}}
	got := ""
	for _, m := range info.Of(KindImage) {
		got += m.ID + " "
	}
	if got != "a b big unsized " {
		t.Error(got)
	}
}
