package store

import "testing"

func jobIDs(js []Job) []int64 {
	var out []int64
	for _, j := range js {
		out = append(out, j.ID)
	}
	return out
}

func eqIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestJobQueue(t *testing.T) {
	st := openTest(t)
	f, _ := st.MakeFolderPath("F")
	p, _, _ := st.CreatePrompt(f.ID, "x", "edit")
	bg, err := st.Enqueue(LaneBackground, []NewJob{{PromptID: p.ID, Params: map[string]int{"seed": 1}}, {PromptID: p.ID, Params: map[string]int{"seed": 2}}})
	if err != nil {
		t.Fatal(err)
	}
	pr, _ := st.Enqueue(LanePriority, []NewJob{{PromptID: p.ID, Params: map[string]int{"seed": 3}}})
	j, _ := st.Job(bg[1])
	if j.GroupID != bg[0] || string(j.Params) != `{"seed":2}` {
		t.Errorf("job %+v", j)
	}
	q, _ := st.QueuedJobs()
	if !eqIDs(jobIDs(q), []int64{pr[0], bg[0], bg[1]}) {
		t.Errorf("order %v", jobIDs(q))
	}
	// Move the last background job to the front of priority.
	if err := st.MoveJob(bg[1], LanePriority, true); err != nil {
		t.Fatal(err)
	}
	q, _ = st.QueuedJobs()
	if !eqIDs(jobIDs(q), []int64{bg[1], pr[0], bg[0]}) {
		t.Errorf("after move %v", jobIDs(q))
	}
	// Start, recover after a "crash", finish.
	if ok, _ := st.StartJob(bg[1]); !ok {
		t.Fatal("start")
	}
	if ok, _ := st.StartJob(bg[1]); ok {
		t.Error("started twice")
	}
	if n, _ := st.RecoverJobs(); n != 1 {
		t.Errorf("recovered %d", n)
	}
	q, _ = st.QueuedJobs()
	if q[0].ID != bg[1] || q[0].Attempts != 1 {
		t.Errorf("recovered job not first: %+v", q[0])
	}
	st.StartJob(bg[1])
	if err := st.FinishJob(bg[1], nil); err != nil {
		t.Fatal(err)
	}
	// Cancel, retry, fail.
	if err := st.CancelJob(pr[0]); err != nil {
		t.Fatal(err)
	}
	if err := st.CancelJob(pr[0]); err == nil {
		t.Error("cancelled twice")
	}
	if err := st.RetryJob(pr[0]); err != nil {
		t.Fatal(err)
	}
	st.StartJob(pr[0])
	st.FinishJob(pr[0], errString("503 busy"))
	recent, _ := st.RecentJobs(10)
	if recent[0].ID != pr[0] || recent[0].State != JobFailed || recent[0].Error != "503 busy" {
		t.Errorf("recent %+v", recent[0])
	}
	pj, _ := st.PromptJobs(p.ID)
	if !eqIDs(jobIDs(pj), []int64{bg[0]}) {
		t.Errorf("prompt jobs %v", jobIDs(pj))
	}
	// Too many interruptions fail the job.
	for i := 0; i < MaxAttempts; i++ {
		st.StartJob(bg[0])
		st.RecoverJobs()
	}
	if j, _ := st.Job(bg[0]); j.State != JobFailed {
		t.Errorf("after %d interruptions: %+v", MaxAttempts, j)
	}
	if n, _ := st.CancelQueued(""); n != 0 {
		t.Errorf("cancelled %d", n)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestBatchPrompts(t *testing.T) {
	st := openTest(t)
	a, _ := st.MakeFolderPath("A")
	b, _ := st.MakeFolderPath("A/B")
	p1, _, _ := st.CreatePrompt(a.ID, "one", "edit")
	p2, _, _ := st.CreatePrompt(b.ID, "two", "edit")
	st.CreateEmptyPrompt(b.ID)
	st.UpdatePrompt(p2.ID, "", true)
	all, _ := st.BatchPrompts(a.ID, true, false)
	if len(all) != 2 || all[0].ID != p1.ID {
		t.Errorf("all %v", all)
	}
	nw, _ := st.BatchPrompts(a.ID, true, true)
	if len(nw) != 1 || nw[0].ID != p2.ID {
		t.Errorf("needs work %v", nw)
	}
	top, _ := st.BatchPrompts(a.ID, false, false)
	if len(top) != 1 {
		t.Errorf("not recursive %v", top)
	}
}

func TestPromptsTellTheirQueue(t *testing.T) {
	st := openTest(t)
	f, _ := st.MakeFolderPath("F")
	a, _, _ := st.CreatePrompt(f.ID, "a", "edit")
	b, _, _ := st.CreatePrompt(f.ID, "b", "edit")
	job := func(id int64) NewJob { return NewJob{PromptID: id, Params: map[string]any{}} }
	ids, err := st.Enqueue("priority", []NewJob{job(a.ID), job(a.ID), job(a.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Enqueue("background", []NewJob{job(a.ID)}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Enqueue("chat", []NewJob{job(b.ID)}); err != nil { // no image
		t.Fatal(err)
	}
	check := func(waiting int, making bool) {
		t.Helper()
		ps, err := st.Prompts(f.ID)
		if err != nil || len(ps) != 2 {
			t.Fatal(ps, err)
		}
		if ps[0].Waiting != waiting || ps[0].Making != making || ps[1].Waiting != 0 || ps[1].Making {
			t.Errorf("%d %v, %d %v", ps[0].Waiting, ps[0].Making, ps[1].Waiting, ps[1].Making)
		}
	}
	check(4, false)
	st.StartJob(ids[0])
	check(3, true)
	st.FinishJob(ids[0], nil)
	st.CancelJob(ids[1])
	check(2, false)
}

func TestPromptsTellTheirAI(t *testing.T) {
	st := openTest(t)
	f, _ := st.MakeFolderPath("F")
	a, _, _ := st.CreatePrompt(f.ID, "a", "edit")
	ids, err := st.Enqueue("chat", []NewJob{{PromptID: a.ID, Params: map[string]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	ps, _ := st.Prompts(f.ID)
	if !ps[0].Asking || ps[0].Waiting != 0 || ps[0].Making {
		t.Errorf("%+v", ps[0])
	}
	st.StartJob(ids[0])
	st.FinishJob(ids[0], nil)
	if ps, _ = st.Prompts(f.ID); ps[0].Asking {
		t.Error("still asking")
	}
}
