package webui

// Generate many: images for all prompts of a folder.

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/skodak/sloppator/go/internal/gen"
	"github.com/skodak/sloppator/go/internal/store"
)

type batchDialog struct {
	FolderID int64
	Path     string
	All      int // prompts with text below
	Sizes    []string
	Error    string
}

func (s *Server) handleBatchDialog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	path, err := s.st.FolderPath(id)
	if err != nil {
		fail(w, err)
		return
	}
	all, err := s.st.BatchPrompts(id, true)
	if err != nil {
		serverError(w, err)
		return
	}
	d := batchDialog{FolderID: id, Path: path, All: len(all), Sizes: s.cfg().SizeList()}
	v := s.baseView(r)
	v.Dialog = d
	s.render(w, http.StatusOK, "batchdialog", v)
}

// handleBatch queues prompts × seeds in the background lane, each prompt
// with its own config and current version.
func (s *Server) handleBatch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	prompts, err := s.st.BatchPrompts(id, r.PostFormValue("recursive") == "1")
	if err != nil {
		serverError(w, err)
		return
	}
	if len(prompts) == 0 {
		http.Error(w, "No prompts with text match.", http.StatusBadRequest)
		return
	}
	size, err := sizeFrom(r)
	if err != nil {
		fail(w, err)
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("count")))
	if err != nil || n < 1 || n > maxBatch {
		http.Error(w, fmt.Sprintf("Images per prompt: a number from 1 to %d.", maxBatch), http.StatusBadRequest)
		return
	}
	if len(prompts)*n > maxBatch {
		http.Error(w, fmt.Sprintf("That is %d images; one batch is at most %d.", len(prompts)*n, maxBatch), http.StatusBadRequest)
		return
	}
	var jobs []store.NewJob
	for _, p := range prompts {
		cfgName, err := s.effectiveConfig(p.Prompt)
		if err != nil {
			serverError(w, err)
			return
		}
		for range n {
			seed := gen.RandomSeed()
			jobs = append(jobs, store.NewJob{PromptID: p.ID, Params: gen.Spec{VersionID: p.Latest.ID, ConfigName: cfgName, Size: size, Seed: &seed}})
		}
	}
	if _, err := s.st.Enqueue(store.LaneBackground, jobs); err != nil {
		serverError(w, err)
		return
	}
	s.queued(w, len(jobs), store.LaneBackground)
	trigger2(w, "mig:dlgclose")
	w.Header().Set("HX-Reswap", "none")
	w.WriteHeader(http.StatusNoContent)
}
