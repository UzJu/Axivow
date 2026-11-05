package routing

import (
	"fmt"
	"testing"
)

// benchRoutes builds n exact-host routes plus a small set of wildcard routes,
// appended last so the linear matcher must scan every exact route before it
// can reach a matching wildcard.
func benchRoutes(n int) []Route {
	routes := make([]Route, 0, n+10)
	for i := 0; i < n; i++ {
		host := fmt.Sprintf("svc%d.example.com", i)
		routes = append(routes, Route{
			Hosts:    []string{host},
			Paths:    []string{fmt.Sprintf("/v1/svc%d", i), fmt.Sprintf("/v1/svc%d/chat", i)},
			Protocol: "openai",
			Provider: fmt.Sprintf("svc%d", i),
		})
	}
	for i := 0; i < 10; i++ {
		routes = append(routes, Route{
			Hosts:    []string{"*.partner.com"},
			Paths:    []string{fmt.Sprintf("/v1/shared/%d", i)},
			Protocol: "openai",
			Provider: fmt.Sprintf("shared%d", i),
		})
	}
	return routes
}

func BenchmarkRouterMatch(b *testing.B) {
	for _, n := range []int{100, 1000} {
		r, err := New(benchRoutes(n))
		if err != nil {
			b.Fatal(err)
		}
		cases := []struct {
			name      string
			host      string
			path      string
			wantMatch bool
		}{
			{"exact_first", "svc0.example.com", "/v1/svc0/chat", true},
			{"exact_last", fmt.Sprintf("svc%d.example.com", n-1), fmt.Sprintf("/v1/svc%d/chat", n-1), true},
			{"wildcard", "llm.partner.com", "/v1/shared/9", true},
			{"miss", "unknown.example.net", "/v1/nothing", false},
		}
		for _, c := range cases {
			b.Run(fmt.Sprintf("routes=%d/%s", n, c.name), func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					_, ok := r.Match(c.host, c.path)
					if ok != c.wantMatch {
						b.Fatalf("match=%v want %v", ok, c.wantMatch)
					}
				}
			})
		}
	}
}
