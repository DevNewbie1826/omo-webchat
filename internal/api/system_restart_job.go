package api

import (
	"context"
	"net/http"
	"sync"
	"time"
)

const maxConcurrentEngineRestarts = 4

type restartJob struct {
	ID      string             `json:"jobId"`
	Status  string             `json:"status"`
	Engines []restartJobEngine `json:"engines"`
	done    chan struct{}
}

type restartJobEngine struct {
	UserID string `json:"userId"`
	Status string `json:"status"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (s *Server) startRestartJob(w http.ResponseWriter) {
	if !s.updateMu.TryLock() {
		writeError(w, http.StatusConflict, "engine restart already running")
		return
	}
	id, err := newID("restart-")
	if err != nil {
		s.updateMu.Unlock()
		writeError(w, http.StatusInternalServerError, "could not create restart job")
		return
	}
	users := s.runningEngineUsers()
	job := &restartJob{ID: id, Status: "running", Engines: make([]restartJobEngine, len(users)), done: make(chan struct{})}
	for i, userID := range users {
		job.Engines[i] = restartJobEngine{UserID: userID, Status: "pending"}
	}
	s.restartJobMu.Lock()
	if s.restartJobs == nil {
		s.restartJobs = make(map[string]*restartJob)
	}
	s.restartJobs[id] = job
	s.restartJobMu.Unlock()
	go func() {
		defer s.updateMu.Unlock()
		s.runRestartJob(job)
	}()
	writeJSON(w, http.StatusAccepted, struct {
		JobID string `json:"jobId"`
	}{JobID: id})
}

func (s *Server) runRestartJob(job *restartJob) {
	budget := s.restartBudget
	if budget <= 0 {
		budget = engineRestartTimeout
	}
	rounds := (len(job.Engines) + maxConcurrentEngineRestarts - 1) / maxConcurrentEngineRestarts
	ctx, cancel := context.WithTimeout(s.ctx, time.Duration(rounds)*budget)
	defer cancel()
	work := make(chan int)
	var workers sync.WaitGroup
	for range min(maxConcurrentEngineRestarts, len(job.Engines)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range work {
				s.restartJobMu.Lock()
				job.Engines[index].Status = "running"
				s.restartJobMu.Unlock()
				engineCtx, engineCancel := context.WithTimeout(ctx, budget)
				before, after, err := s.restartUserEngine(engineCtx, job.Engines[index].UserID)
				engineCancel()
				s.restartJobMu.Lock()
				result := &job.Engines[index]
				result.Before, result.After = before, after
				if err != nil {
					result.Status, result.Error = "failed", err.Error()
				} else {
					result.Status = "succeeded"
				}
				s.restartJobMu.Unlock()
			}
		}()
	}
	for i := range job.Engines {
		work <- i
	}
	close(work)
	workers.Wait()
	s.restartJobMu.Lock()
	job.Status = "completed"
	for _, result := range job.Engines {
		if result.Status == "failed" {
			job.Status = "completed_with_errors"
			break
		}
	}
	close(job.done)
	s.restartJobMu.Unlock()
}

func (s *Server) handleGetRestartJob(w http.ResponseWriter, r *http.Request) {
	s.restartJobMu.Lock()
	defer s.restartJobMu.Unlock()
	job := s.restartJobs[r.PathValue("jobId")]
	if job == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	copy := *job
	copy.Engines = append([]restartJobEngine(nil), job.Engines...)
	writeJSON(w, http.StatusOK, copy)
}
