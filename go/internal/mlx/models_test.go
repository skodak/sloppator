package mlx

import "testing"

func TestOf(t *testing.T) {
	info := Info{Models: []Model{{ID: "big", Kind: KindImage, Bytes: 9}, {ID: "unsized", Kind: KindImage, Bytes: 0}, {ID: "talk", Kind: KindChat, Bytes: 1}, {ID: "b", Kind: KindImage, Bytes: 2}, {ID: "a", Kind: "", Bytes: 2}, {ID: "film", Kind: KindOther, Bytes: 1}}}
	got := ""
	for _, m := range info.Of(KindImage) {
		got += m.ID + " "
	}
	if got != "a b big unsized " {
		t.Error(got)
	}
}
