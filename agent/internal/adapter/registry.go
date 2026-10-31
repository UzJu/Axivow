package adapter

import (
	"fmt"
	"sort"
	"sync"
)

type Registry struct {
	mu       sync.RWMutex
	adapters map[ProductID]Adapter
}

func NewRegistry() *Registry {
	return &Registry{adapters: make(map[ProductID]Adapter)}
}

func (r *Registry) Register(a Adapter) error {
	if a == nil {
		return fmt.Errorf("adapter 不能为空")
	}
	d := a.Descriptor()
	if d.ID == "" {
		return fmt.Errorf("adapter 产品 ID 不能为空")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.adapters[d.ID]; exists {
		return fmt.Errorf("adapter %q 已注册", d.ID)
	}
	r.adapters[d.ID] = a
	return nil
}

func (r *Registry) Get(id ProductID) (Adapter, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.adapters[id]
	return a, ok
}

func (r *Registry) List() []Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]Descriptor, 0, len(r.adapters))
	for _, a := range r.adapters {
		result = append(result, a.Descriptor())
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}
