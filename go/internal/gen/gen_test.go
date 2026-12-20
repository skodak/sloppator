package gen

import (
	"slices"
	"testing"
)

func TestUpscaleSizes(t *testing.T) {
	list := []string{"1024x1024", "768x768", "512x512", "832x1248", "1248x832", "1344x768", "768x1344"}
	for size, want := range map[string][]string{
		"512x512":   {"768x768", "1024x1024"},
		"256x256":   {"384x384", "512x512", "768x768", "1024x1024"},
		"1024x1024": {"1536x1536", "2048x2048"},
		"416x624":   {"624x944", "832x1248"},
		"768x1344":  {"1152x2016", "1536x2688"},
		"5000x5000": {"7504x7504"},
		"bad":       nil,
	} {
		if got := UpscaleSizes(list, size); !slices.Equal(got, want) {
			t.Errorf("UpscaleSizes(%s) = %v, want %v", size, got, want)
		}
	}
}

func TestParseSeeds(t *testing.T) {
	got, err := ParseSeeds(" 7, 1234\n5 ")
	if err != nil || !slices.Equal(got, []int64{7, 1234, 5}) {
		t.Errorf("%v %v", got, err)
	}
	if s, _ := ParseSeeds(""); s != nil {
		t.Error("empty")
	}
	for _, bad := range []string{"x", "-1", "1.5"} {
		if _, err := ParseSeeds(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestVariationSizes(t *testing.T) {
	for size, want := range map[string][]string{
		"1024x1024": {"1024x1024", "1056x1056", "1088x1088", "1120x1120"},
		"832x1248":  {"832x1248", "864x1312", "896x1344", "928x1408"},
		"1248x832":  {"1248x832", "1312x864", "1344x896", "1408x928"},
		"1000x1000": {"1000x1000", "1024x1024", "1056x1056", "1088x1088"},
		"1984x1984": {"1984x1984", "2016x2016", "2048x2048", "1952x1952"}, // no room to grow
		"2048x2048": {"2048x2048", "2016x2016", "1984x1984", "1952x1952"},
		"3072x3072": {"3072x3072", "3104x3104", "3136x3136", "3168x3168"},
		"32x32":     {"32x32", "64x64", "96x96", "128x128"},
		"bad":       nil,
	} {
		if got := VariationSizes(size, 4, 32); !slices.Equal(got, want) {
			t.Errorf("VariationSizes(%s) = %v, want %v", size, got, want)
		}
	}
	if got, want := VariationSizes("1024x1024", 3, 16), []string{"1024x1024", "1040x1040", "1056x1056"}; !slices.Equal(got, want) {
		t.Errorf("step 16: %v", got)
	}
}

func TestSizeLike(t *testing.T) {
	for in, want := range map[string]string{"768x768": "768x768", "1000x700": "992x672", "4000x3000": "2048x1536", "20x4096": "32x2048", "": ""} {
		if got := SizeLike(in); got != want {
			t.Errorf("SizeLike(%q) = %q, want %q", in, got, want)
		}
	}
}
