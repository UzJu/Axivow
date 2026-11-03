// Package mockupstream provides a controllable SSE upstream for load tests.
package mockupstream

import (
	"fmt"
	"net/http"
	"time"
)

type Config struct {
	Delay    time.Duration
	Tokens   int
	Interval time.Duration
	BodySize int
	ErrAt    int
}

func New(cfg Config) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.Delay > 0 {
			time.Sleep(cfg.Delay)
		}
		fl, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if fl != nil {
			fl.Flush()
		}
		for i := 0; i < cfg.Tokens; i++ {
			if cfg.ErrAt > 0 && i == cfg.ErrAt {
				http.Error(w, `{"error":{"message":"injected"}}`, http.StatusInternalServerError)
				return
			}
			fmt.Fprintf(w, "data: {\"i\":%d,\"t\":%d}\n\n", i, time.Now().UnixNano())
			if fl != nil {
				fl.Flush()
			}
			if cfg.Interval > 0 {
				time.Sleep(cfg.Interval)
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if fl != nil {
			fl.Flush()
		}
	})
}
