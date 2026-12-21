package api

import (
	"net/http"

	"github.com/croutoncreations/redline/internal/config"
)

func (s *Server) setScheduling(w http.ResponseWriter, r *http.Request) {
	enabled := r.URL.Path == "/v1/scheduler/enable"
	s.schedulerMu.Lock()
	defer s.schedulerMu.Unlock()
	current := s.scheduler.Status()
	if current.Enabled == enabled {
		if r.URL.Query().Has("only_task_id") {
			writeJSON(w, http.StatusConflict, problem{Error: "Scheduling already changed. Review the current queue."})
			return
		}
		writeJSON(w, http.StatusOK, current)
		return
	}
	// First-job consent applies only to this queue. Another client may have
	// added a task between the wizard opening and the user clicking Save.
	if r.URL.Query().Has("only_task_id") {
		id := r.URL.Query().Get("only_task_id")
		tasks, err := s.store.ListTasks(r.Context())
		if err != nil {
			writeError(w, err)
			return
		}
		runs, err := s.store.ListRuns(r.Context(), 1)
		if err != nil {
			writeError(w, err)
			return
		}
		if !enabled || id == "" || len(tasks) != 1 || tasks[0].ID != id || !tasks[0].Enabled || len(runs) > 0 {
			writeJSON(w, http.StatusConflict, problem{Error: "The queue changed. Review all jobs before enabling scheduling."})
			return
		}
	}
	// A demo has synthetic state and no configuration file. Never touch the host configuration.
	if s.config.DemoScenario == "" {
		if err := config.SaveScheduling(s.config.SourcePath, current.Enabled, enabled); err != nil {
			writeJSON(w, http.StatusConflict, problem{Error: err.Error()})
			return
		}
	}
	s.scheduler.SetEnabled(enabled)
	writeJSON(w, http.StatusOK, s.scheduler.Status())
}
