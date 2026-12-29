package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
)

// Lanes, run in this order.
const (
	LaneChat       = "chat"
	LanePriority   = "priority"
	LaneBackground = "background"
)

const (
	JobQueued    = "queued"
	JobRunning   = "running"
	JobDone      = "done"
	JobFailed    = "failed"
	JobCancelled = "cancelled"
)

// MaxAttempts is how many times a job interrupted by a restart is retried.
const MaxAttempts = 3

// Job is one queue entry; Params is lane-specific JSON (gen.Spec for image
// jobs).
type Job struct {
	ID       int64
	GroupID  int64
	Lane     string
	State    string
	Position float64
	PromptID sql.NullInt64
	Params   json.RawMessage
	Error    string
	Attempts int
	Created  string
	Started  string
	Finished string
}

const jobCols = `id, group_id, lane, state, position, prompt_id, params, ifnull(error, ''), attempts,
	created_at, ifnull(started_at, ''), ifnull(finished_at, '')`

func scanJob(r interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var params string
	err := r.Scan(&j.ID, &j.GroupID, &j.Lane, &j.State, &j.Position, &j.PromptID, &params, &j.Error,
		&j.Attempts, &j.Created, &j.Started, &j.Finished)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	j.Params = json.RawMessage(params)
	return j, err
}

func (s *Store) jobs(query string, args ...any) ([]Job, error) { return jobsOf(s.DB, query, args...) }

func jobsOf(q querier, query string, args ...any) ([]Job, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// NewJob is one job to enqueue.
type NewJob struct {
	PromptID int64
	Params   any // marshalled to JSON
}

// Enqueue appends jobs to the end of a lane as one group (one click); it
// returns their ids.
func (s *Store) Enqueue(lane string, jobs []NewJob) ([]int64, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var pos float64
	if err := tx.QueryRow(`SELECT ifnull(max(position), 0) FROM jobs WHERE lane = ?`, lane).Scan(&pos); err != nil {
		return nil, err
	}
	t := now()
	var ids []int64
	for _, nj := range jobs {
		params, err := json.Marshal(nj.Params)
		if err != nil {
			return nil, err
		}
		pos++
		res, err := tx.Exec(`INSERT INTO jobs (group_id, lane, position, prompt_id, params, created_at)
			VALUES (0, ?, ?, ?, ?, ?)`, lane, pos, nullID(nj.PromptID), string(params), t)
		if err != nil {
			return nil, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if len(ids) > 0 {
		if _, err := tx.Exec(`UPDATE jobs SET group_id = ? WHERE id BETWEEN ? AND ?`, ids[0], ids[0], ids[len(ids)-1]); err != nil {
			return nil, err
		}
	}
	return ids, tx.Commit()
}

func (s *Store) Job(id int64) (Job, error) {
	return scanJob(s.DB.QueryRow(`SELECT `+jobCols+` FROM jobs WHERE id = ?`, id))
}

// QueuedJobs lists waiting jobs in run order: lane (chat, priority,
// background), then position.
func (s *Store) QueuedJobs() ([]Job, error) {
	return s.jobs(`SELECT ` + jobCols + ` FROM jobs WHERE state = 'queued'
		ORDER BY CASE lane WHEN 'chat' THEN 0 WHEN 'priority' THEN 1 ELSE 2 END, position, id`)
}

// RunningJobs lists jobs marked running (one image and one chat job at most).
func (s *Store) RunningJobs() ([]Job, error) {
	return s.jobs(`SELECT ` + jobCols + ` FROM jobs WHERE state = 'running' ORDER BY started_at`)
}

// RecentJobs lists finished jobs, newest first.
func (s *Store) RecentJobs(limit int) ([]Job, error) {
	return s.jobs(`SELECT `+jobCols+` FROM jobs WHERE state IN ('done', 'failed', 'cancelled')
		ORDER BY finished_at DESC, id DESC LIMIT ?`, limit)
}

// PromptJobs lists a prompt's queued and running jobs, running first.
func (s *Store) PromptJobs(promptID int64) ([]Job, error) {
	return s.jobs(`SELECT `+jobCols+` FROM jobs WHERE prompt_id = ? AND state IN ('queued', 'running')
		ORDER BY state = 'queued', CASE lane WHEN 'chat' THEN 0 WHEN 'priority' THEN 1 ELSE 2 END, position`, promptID)
}

// LastSize is the size last asked for with a prompt, not counting redraws; "" if
// none was. The images tell where "Clear history" took the jobs.
func (s *Store) LastSize(promptID int64) (size string, err error) {
	err = s.DB.QueryRow(`SELECT size FROM (
			SELECT created_at, json_extract(params, '$.size') AS size FROM jobs
				WHERE prompt_id = ?1 AND lane <> 'chat' AND ifnull(json_extract(params, '$.origin'), 'generate') = 'generate'
			UNION ALL SELECT created_at, size FROM drips WHERE prompt_id = ?1 AND origin = 'generate' AND job_id IS NULL)
		WHERE size <> '' ORDER BY created_at DESC LIMIT 1`, promptID).Scan(&size)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return size, err
}

// LastVoice is the one of these voices that was chosen last for a speech prompt, "" = none.
func (s *Store) LastVoice(promptID int64, voices []string) (voice string, err error) {
	ids, err := json.Marshal(voices)
	if err != nil {
		return "", err
	}
	err = s.DB.QueryRow(`SELECT voice FROM (
			SELECT created_at, json_extract(params, '$.voice') AS voice FROM jobs WHERE prompt_id = ?1 AND lane <> 'chat'
			UNION ALL SELECT created_at, json_extract(request, '$.voice') FROM drips WHERE prompt_id = ?1 AND job_id IS NULL)
		WHERE voice IN (SELECT value FROM json_each(?2)) ORDER BY created_at DESC LIMIT 1`, promptID, string(ids)).Scan(&voice)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return voice, err
}

// LastSeconds is the length chosen last for a video of the part, else for another part of its prompt; 0 = none yet.
func (s *Store) LastSeconds(part PartID) (n int, err error) {
	err = s.DB.QueryRow(`SELECT n FROM (
			SELECT created_at, json_extract(params, '$.seconds') AS n, json_extract(params, '$.revision_id') AS revision FROM jobs
				WHERE prompt_id = (SELECT prompt_id FROM prompt_parts WHERE id = ?1) AND lane <> 'chat'
			UNION ALL SELECT created_at, (length_ms + 500) / 1000, prompt_revision_id FROM drips
				WHERE prompt_id = (SELECT prompt_id FROM prompt_parts WHERE id = ?1) AND job_id IS NULL)
		WHERE n > 0 ORDER BY revision IN (SELECT id FROM prompt_revisions WHERE part_id = ?1) DESC, created_at DESC LIMIT 1`, part).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// StartJob marks a queued job running. ok is false if it is no longer
// queued (cancelled meanwhile).
func (s *Store) StartJob(id int64) (ok bool, err error) {
	res, err := s.DB.Exec(`UPDATE jobs SET state = 'running', started_at = ?, attempts = attempts + 1
		WHERE id = ? AND state = 'queued'`, now(), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// FinishJob ends a running job: done, or failed with jobErr.
func (s *Store) FinishJob(id int64, jobErr error) error {
	state, msg := JobDone, sql.NullString{}
	if jobErr != nil {
		state, msg = JobFailed, sql.NullString{String: jobErr.Error(), Valid: true}
	}
	_, err := s.DB.Exec(`UPDATE jobs SET state = ?, error = ?, finished_at = ? WHERE id = ? AND state = 'running'`,
		state, msg, now(), id)
	return err
}

// StoppedJob records a running job the user stopped as cancelled (the runner stops it;
// CancelJobs is for those that wait).
func (s *Store) StoppedJob(id int64) error {
	_, err := s.DB.Exec(`UPDATE jobs SET state = 'cancelled', finished_at = ? WHERE id = ? AND state = 'running'`, now(), id)
	return err
}

// CountFinished counts the finished jobs (done, failed, cancelled).
func (s *Store) CountFinished() (n int, err error) {
	err = s.DB.QueryRow(`SELECT count(*) FROM jobs WHERE state IN ('done', 'failed', 'cancelled')`).Scan(&n)
	return n, err
}

// ClearFinished deletes the finished jobs (done, failed, cancelled), the Recent of
// the queue; their params hold what Ask AI was asked, among others. It returns how many.
func (s *Store) ClearFinished() (int64, error) {
	res, err := s.DB.Exec(`DELETE FROM jobs WHERE state IN ('done', 'failed', 'cancelled')`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CancelQueued cancels every queued job in a lane ("" = all lanes).
func (s *Store) CancelQueued(lane string) (int64, error) {
	res, err := s.DB.Exec(`UPDATE jobs SET state = 'cancelled', finished_at = ?
		WHERE state = 'queued' AND (? = '' OR lane = ?)`, now(), lane, lane)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CancelJobs cancels those of ids that still wait and returns them.
func (s *Store) CancelJobs(ids []int64) ([]int64, error) {
	list, _ := json.Marshal(ids)
	rows, err := s.DB.Query(`UPDATE jobs SET state = 'cancelled', finished_at = ?
		WHERE state = 'queued' AND id IN (SELECT value FROM json_each(?)) RETURNING id`, now(), string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var done []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		done = append(done, id)
	}
	slices.Sort(done)
	return done, rows.Err()
}

// RequeueJobs undoes CancelJobs: the jobs wait again in their old places.
func (s *Store) RequeueJobs(ids []int64) (int64, error) {
	list, _ := json.Marshal(ids)
	res, err := s.DB.Exec(`UPDATE jobs SET state = 'queued', finished_at = NULL
		WHERE state = 'cancelled' AND id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// MoveJob puts a queued image job into lane (priority or background), at
// the front when first, else at the end.
func (s *Store) MoveJob(id int64, lane string, first bool) error {
	if lane != LanePriority && lane != LaneBackground {
		return errors.New("image jobs go to the priority or background lane")
	}
	agg := `max(position), 0) + 1`
	if first {
		agg = `min(position), 1) - 1`
	}
	return s.jobUpdate(`UPDATE jobs SET lane = ?1,
		position = (SELECT ifnull(`+agg+` FROM jobs WHERE lane = ?1 AND state = 'queued' AND id <> ?2)
		WHERE id = ?2 AND state = 'queued' AND lane IN ('priority', 'background')`, lane, id)
}

// RetryJob queues a failed or cancelled job again, at the end of its lane.
func (s *Store) RetryJob(id int64) error {
	return s.jobUpdate(`UPDATE jobs SET state = 'queued', error = NULL, started_at = NULL, finished_at = NULL,
		attempts = 0, position = (SELECT ifnull(max(position), 0) + 1 FROM jobs j WHERE j.lane = jobs.lane)
		WHERE id = ? AND state IN ('failed', 'cancelled')`, id)
}

func (s *Store) jobUpdate(query string, args ...any) error {
	res, err := s.DB.Exec(query, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("that job is not waiting any more")
	}
	return nil
}

// RecoverJobs runs at startup: a job left running by a stopped process is
// queued again at the front of its lane, or failed after MaxAttempts.
func (s *Store) RecoverJobs() (requeued int64, err error) {
	if _, err := s.DB.Exec(`UPDATE jobs SET state = 'failed', finished_at = ?,
		error = 'interrupted ' || attempts || ' times (sloppator stopped while it ran)'
		WHERE state = 'running' AND attempts >= ?`, now(), MaxAttempts); err != nil {
		return 0, err
	}
	res, err := s.DB.Exec(`UPDATE jobs SET state = 'queued', started_at = NULL,
		position = (SELECT ifnull(min(position), 1) - 1 FROM jobs j WHERE j.lane = jobs.lane AND j.state = 'queued')
		WHERE state = 'running'`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// QueueCounts counts waiting jobs per lane.
func (s *Store) QueueCounts() (map[string]int, error) {
	rows, err := s.DB.Query(`SELECT lane, count(*) FROM jobs WHERE state = 'queued' GROUP BY lane`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var lane string
		var n int
		if err := rows.Scan(&lane, &n); err != nil {
			return nil, err
		}
		out[lane] = n
	}
	return out, rows.Err()
}
