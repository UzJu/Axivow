package metrics

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type sample struct {
	name   string
	typ    string
	labels string
	value  float64
}

// Registry 输出 Prometheus 文本格式，不引入第三方依赖。计数器在重复
// 写入时累加，仪表盘覆盖当前值。
type Registry struct {
	mu     sync.Mutex
	series map[string]sample
}

func NewRegistry() *Registry { return &Registry{series: make(map[string]sample)} }

func (r *Registry) Gauge(name string, value float64, labels ...string) {
	r.add("gauge", name, value, labels, false)
}

func (r *Registry) Counter(name string, value float64, labels ...string) {
	r.add("counter", name, value, labels, true)
}

// SetCounter 用绝对累计值覆盖计数器，适合抓取时从原子计数快照导出，
// 避免每次抓取重复累加。
func (r *Registry) SetCounter(name string, value float64, labels ...string) {
	r.add("counter", name, value, labels, false)
}

func (r *Registry) add(typ, name string, value float64, labels []string, cumulative bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := formatLabels(labels)
	key := name + "{" + l + "}"
	if cumulative {
		value += r.series[key].value
	}
	r.series[key] = sample{name: name, typ: typ, labels: l, value: value}
}

func (r *Registry) Text() string {
	r.mu.Lock()
	items := make([]sample, 0, len(r.series))
	for _, s := range r.series {
		items = append(items, s)
	}
	r.mu.Unlock()
	sort.Slice(items, func(i, j int) bool {
		if items[i].name != items[j].name {
			return items[i].name < items[j].name
		}
		return items[i].labels < items[j].labels
	})
	var b strings.Builder
	last := ""
	for _, s := range items {
		if s.name != last {
			fmt.Fprintf(&b, "# TYPE %s %s\n", s.name, s.typ)
			last = s.name
		}
		if s.labels == "" {
			fmt.Fprintf(&b, "%s %s\n", s.name, strconv.FormatFloat(s.value, 'g', -1, 64))
		} else {
			fmt.Fprintf(&b, "%s{%s} %s\n", s.name, s.labels, strconv.FormatFloat(s.value, 'g', -1, 64))
		}
	}
	return b.String()
}

func formatLabels(labels []string) string {
	if len(labels) < 2 {
		return ""
	}
	parts := make([]string, 0, len(labels)/2)
	for i := 0; i+1 < len(labels); i += 2 {
		parts = append(parts, fmt.Sprintf(`%s="%s"`, labels[i], escape(labels[i+1])))
	}
	return strings.Join(parts, ",")
}

func escape(v string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
}
