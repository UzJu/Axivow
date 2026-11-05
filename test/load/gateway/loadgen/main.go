package main

import (
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type result struct {
	Count      int              `json:"count"`
	Errors     int64            `json:"errors"`
	Statuses   map[string]int64 `json:"statuses"`
	FirstError string           `json:"first_error,omitempty"`
	Reused     int64            `json:"reused"`
	P50MS      float64          `json:"p50_ms"`
	P95MS      float64          `json:"p95_ms"`
	P99MS      float64          `json:"p99_ms"`
	TTFTP50    float64          `json:"ttft_p50_ms"`
	TTFTP99    float64          `json:"ttft_p99_ms"`
}

func main() {
	url := flag.String("url", "http://127.0.0.1:9080/v1/chat/completions", "target URL")
	rate := flag.Int("rate", 200, "requests per second")
	duration := flag.Duration("duration", 30*time.Second, "test duration")
	concurrency := flag.Int("concurrency", 200, "max in-flight requests")
	host := flag.String("host", "", "Host header override")
	auth := flag.String("auth", "", "Authorization header value")
	body := flag.String("body", "", "request body")
	flag.Parse()

	client := &http.Client{Transport: &http.Transport{
		MaxIdleConns:        1024,
		MaxIdleConnsPerHost: 128,
		MaxConnsPerHost:     256,
	}}
	var (
		latencies  []float64
		ttfts      []float64
		statuses   = map[string]int64{}
		firstError string
		mu         sync.Mutex
		errs       atomic.Int64
		reused     atomic.Int64
		sem        = make(chan struct{}, *concurrency)
		wg         sync.WaitGroup
	)
	deadline := time.Now().Add(*duration)
	ticker := time.NewTicker(time.Second / time.Duration(*rate))
	defer ticker.Stop()
	for now := range ticker.C {
		if now.After(deadline) {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			start := time.Now()
			var firstByte time.Time
			trace := &httptrace.ClientTrace{
				GotConn: func(info httptrace.GotConnInfo) {
					if info.Reused {
						reused.Add(1)
					}
				},
				GotFirstResponseByte: func() { firstByte = time.Now() },
			}
			var reader io.Reader
			if *body != "" {
				reader = strings.NewReader(*body)
			}
			req, err := http.NewRequest(http.MethodPost, *url, reader)
			if err != nil {
				errs.Add(1)
				return
			}
			if *auth != "" {
				req.Header.Set("Authorization", *auth)
			}
			if *body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			if *host != "" {
				req.Host = *host
			}
			req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
			resp, err := client.Do(req)
			if err != nil {
				errs.Add(1)
				return
			}
			sample, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			ok := resp.StatusCode >= 200 && resp.StatusCode < 300
			if !ok {
				errs.Add(1)
			}
			total := time.Since(start)
			mu.Lock()
			statuses[strconv.Itoa(resp.StatusCode)]++
			if !ok && firstError == "" {
				firstError = strings.TrimSpace(string(sample))
			}
			latencies = append(latencies, float64(total)/float64(time.Millisecond))
			if !firstByte.IsZero() {
				ttfts = append(ttfts, float64(firstByte.Sub(start))/float64(time.Millisecond))
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	res := result{Count: len(latencies), Errors: errs.Load(), Statuses: statuses, FirstError: firstError, Reused: reused.Load()}
	res.P50MS, res.P95MS, res.P99MS = percentiles(latencies)
	res.TTFTP50, res.TTFTP99 = percentile(ttfts, 50), percentile(ttfts, 99)
	_ = json.NewEncoder(os.Stdout).Encode(res)
}

func percentiles(v []float64) (float64, float64, float64) {
	return percentile(v, 50), percentile(v, 95), percentile(v, 99)
}

func percentile(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	idx := int(float64(len(s)-1) * p / 100)
	return s[idx]
}
