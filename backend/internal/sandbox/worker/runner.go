package worker

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func NewAssessmentRunner(evaluator Evaluator) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST "+sandbox.RunnerTaskPath, func(w http.ResponseWriter, r *http.Request) {
		var task sandbox.RunnerTask
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 72<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&task); err != nil || task.OrganizationID == "" || task.TaskID == "" || task.Attempt < 1 {
			http.Error(w, "invalid assessment task", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			http.Error(w, "invalid assessment task", http.StatusBadRequest)
			return
		}
		// A retry gets a fresh container name, even if Docker is still cleaning up an earlier attempt.
		key := sha256.Sum256([]byte(task.OrganizationID + "/" + task.TaskID + "/" + strconv.Itoa(task.Attempt)))
		obs, err := evaluator.EvaluateInSandbox(r.Context(), "skill-"+hex.EncodeToString(key[:16]), protocol.AssessmentTask{
			OrganizationID: task.OrganizationID, TaskID: task.TaskID, Attempt: task.Attempt,
			ContentHash: task.ContentHash, Archive: task.Archive,
		})
		switch {
		case errors.Is(err, ErrBusy):
			http.Error(w, "assessment runner busy", http.StatusTooManyRequests)
		case errors.Is(err, ErrInvalidRequest):
			http.Error(w, "invalid assessment task", http.StatusBadRequest)
		case r.Context().Err() != nil:
			return
		case err != nil && obs.TerminationReason == "":
			http.Error(w, "assessment unavailable", http.StatusServiceUnavailable)
		default:
			writeJSON(w, http.StatusOK, obs)
		}
	})
	return mux
}
