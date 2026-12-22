package mlx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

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

func TestPlace(t *testing.T) {
	for in, want := range map[string]string{
		"http://127.0.0.1:11234": ThisComputer, "http://localhost:8080": ThisComputer, "http://[::1]:1": ThisComputer,
		"http://10.161.0.1:11234": LocalNetwork, "http://192.168.1.5": LocalNetwork, "http://172.20.0.2": LocalNetwork,
		"http://mac-mini:11234": LocalNetwork, "http://studio.local:11234": LocalNetwork, "http://[fd00::5]:1": LocalNetwork,
		"https://api.openai.com": Internet, "http://8.8.8.8": Internet, "nonsense": Internet,
	} {
		if got := Place(in); got != want {
			t.Errorf("Place(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoadProgress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/load-progress" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"loading":[{"id":"q","path":"/m/q","progress":{"phase":"reading_weights","done":12300000000,"total":20100000000,"compiling":false,"elapsed_s":30,"eta_s":40}},
			{"id":"img","path":"","progress":{"phase":"starting","done":0,"total":0,"compiling":false,"elapsed_s":2,"eta_s":null}}]}`))
	}))
	defer srv.Close()
	ls, err := (&Client{Endpoint: srv.URL}).LoadProgress(context.Background())
	if err != nil || len(ls) != 2 {
		t.Fatalf("%+v %v", ls, err)
	}
	if got := ls[0].Words(); got != "Loading the model, 12.3 of 20.1 GB, about 40 s left" || ls[0].Percent() != 61 {
		t.Errorf("%q %d", got, ls[0].Percent())
	}
	if got := ls[1].Words(); got != "Loading the model" || ls[1].Percent() != -1 {
		t.Errorf("%q %d", got, ls[1].Percent())
	}
	five := 300
	if got := (Loading{Phase: "warming_up", ETA: &five}).Words(); got != "Warming up the model, about 5 min left" {
		t.Errorf("%q", got)
	}
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	if _, err := (&Client{Endpoint: old.URL}).LoadProgress(context.Background()); !errors.Is(err, ErrNoLoadProgress) {
		t.Errorf("an old server: %v", err)
	}
}

func TestLoRAs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/loras" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"object":"list","data":[
			{"id":"qwen/fast-8step","object":"lora","models":["q/Qwen-Image-8bit"],"steps":8},
			{"id":"flux/watercolor","object":"lora","models":["f/FLUX"],"scale":0.8,"scale_range":[0.6,1],"trigger_words":["wtrclr"]},
			{"id":"fake/fits-nothing","object":"lora","models":[]},
			{"id":"krea/film-grain","object":"lora"}]}`))
	}))
	defer srv.Close()
	ls, err := (&Client{Endpoint: srv.URL}).LoRAs(context.Background())
	if err != nil || len(ls) != 4 {
		t.Fatalf("%+v %v", ls, err)
	}
	if ls[0].ID != "fake/fits-nothing" || ls[3].ID != "qwen/fast-8step" {
		t.Errorf("not sorted: %+v", ls)
	}
	if fits, ok := ls[0].Fits("f/FLUX"); fits || !ok {
		t.Error("[] fits something")
	}
	w := ls[1]
	if fits, ok := w.Fits("f/FLUX"); !fits || !ok || *w.Scale != 0.8 || w.Range[0] != 0.6 || w.Triggers[0] != "wtrclr" {
		t.Errorf("%+v", w)
	}
	if _, ok := ls[2].Fits("x"); ok {
		t.Error("no models is not known")
	}
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	if _, err := (&Client{Endpoint: old.URL}).LoRAs(context.Background()); !errors.Is(err, ErrNoLoRAs) {
		t.Errorf("404: %v", err)
	}
}
