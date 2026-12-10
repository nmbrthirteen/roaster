package server

import (
	"log"
	"sync"

	"github.com/upgaming/roaster/internal/update"
)

// installJob is the one update a stand can run at a time, as the hidden menu
// sees it while it polls.
type installJob struct {
	mu    sync.Mutex
	state installState
	// logged is the last step written to the log, so a download logs once
	// rather than once a chunk.
	logged string
}

type installState struct {
	Running bool   `json:"running"`
	Version string `json:"version,omitempty"`
	update.Progress
	Message string `json:"message,omitempty"` // how it ended, when it worked
	Error   string `json:"error,omitempty"`   // how it ended, when it did not
}

func (j *installJob) busy() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.state.Running
}

// start claims the job for version, or says one is already running.
func (j *installJob) start(version string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state.Running {
		return false
	}
	j.state = installState{Running: true, Version: version, Progress: update.Progress{Step: "starting"}}
	j.logged = ""
	return true
}

func (j *installJob) report(p update.Progress) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.state.Progress = p
	if key := p.Step + " " + p.File; key != j.logged {
		j.logged = key
		log.Printf("update: %s", key)
	}
}

func (j *installJob) fail(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.state.Running = false
	j.state.Error = err.Error()
}

func (j *installJob) finish(message string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.state.Running = false
	j.state.Message = message
}

func (j *installJob) snapshot() installState {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.state
}
