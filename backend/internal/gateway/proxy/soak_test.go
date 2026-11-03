package proxy_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/proxy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/test/load/gateway/mockupstream"
)

func TestSoakProxy(t *testing.T) {
	up := httptest.NewServer(mockupstream.New(mockupstream.Config{Tokens: 5, Interval: time.Millisecond}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	rt, err := routing.New([]routing.Route{{Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	gw := httptest.NewServer(proxy.Handler(rt, func(string) (*url.URL, bool) { return u, true }, proxy.NewTransport(config.Timeouts{}, config.Limits{})))
	defer gw.Close()
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 64}}
	var mu sync.Mutex
	var lat []float64
	var errs int
	var wg sync.WaitGroup
	deadline := time.Now().Add(time.Second)
	for w := 0; w < 32; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				start := time.Now()
				resp, err := client.Get(gw.URL + "/v1/chat/completions")
				if err != nil {
					mu.Lock()
					errs++
					mu.Unlock()
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				mu.Lock()
				lat = append(lat, float64(time.Since(start))/float64(time.Millisecond))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Float64s(lat)
	if len(lat) == 0 {
		t.Fatal("no requests completed")
	}
	p50 := lat[len(lat)*50/100]
	p99 := lat[len(lat)*99/100]
	t.Logf("soak: count=%d errors=%d p50=%.2fms p99=%.2fms", len(lat), errs, p50, p99)
	if errs > 0 {
		t.Fatalf("errors = %d", errs)
	}
}
