package detection

import (
	"sort"
	"strings"
	"time"
)

// EdgeKind is a deterministic provenance relation.
type EdgeKind string

const (
	EdgeDataFlow     EdgeKind = "data_flow"
	EdgeToolChain    EdgeKind = "tool_chain"
	EdgeDelegation   EdgeKind = "delegation"
	EdgeMemoryOrigin EdgeKind = "memory_origin"
	EdgeIntent       EdgeKind = "intent"
)

// Node is one graph vertex. Derived file/network nodes point back to the fact
// and raw event that produced them.
type Node struct {
	ID         string    `json:"id"`
	FactID     string    `json:"fact_id"`
	Kind       FactKind  `json:"kind"`
	Label      string    `json:"label"`
	Integrity  Integrity `json:"integrity"`
	RawEventID string    `json:"raw_event_id"`
	ObservedAt time.Time `json:"observed_at"`
}

// Edge is one provenance relation. Every edge names the raw event that is its
// evidence; graph structure itself is never evidence for a finding.
type Edge struct {
	From            string    `json:"from"`
	To              string    `json:"to"`
	Kind            EdgeKind  `json:"kind"`
	Integrity       Integrity `json:"integrity"`
	EvidenceEventID string    `json:"evidence_event_id"`
}

// Graph is a bounded, product-neutral session graph.
type Graph struct {
	SessionID string   `json:"session_id"`
	Nodes     []Node   `json:"nodes"`
	Edges     []Edge   `json:"edges"`
	Truncated bool     `json:"truncated"`
	Missing   []string `json:"missing,omitempty"`
}

// BuildGraph builds deterministic edges from canonical facts. Semantic taint is
// computed separately in flow.go; this function only records structural
// provenance that can be reconstructed from raw events.
func BuildGraph(sessionID string, facts []Fact, maxNodes, maxEdges int) Graph {
	if maxNodes <= 0 {
		maxNodes = DefaultMaxGraphNodes
	}
	if maxEdges <= 0 {
		maxEdges = DefaultMaxGraphEdges
	}
	graph := Graph{SessionID: sessionID}
	byEvent := map[string][]Fact{}
	for _, fact := range facts {
		if len(graph.Nodes) >= maxNodes {
			graph.Truncated = true
			graph.Missing = appendUniqueString(graph.Missing, "graph_node_cap")
			break
		}
		graph.Nodes = append(graph.Nodes, Node{
			ID: fact.ID, FactID: fact.ID, Kind: fact.Kind, Label: nodeLabel(fact),
			Integrity: fact.Integrity, RawEventID: fact.RawEventID, ObservedAt: fact.ObservedAt,
		})
		byEvent[fact.RawEventID] = append(byEvent[fact.RawEventID], fact)
	}
	add := func(edge Edge) {
		if len(graph.Edges) >= maxEdges {
			graph.Truncated = true
			graph.Missing = appendUniqueString(graph.Missing, "graph_edge_cap")
			return
		}
		if edge.From == "" || edge.To == "" || edge.From == edge.To {
			return
		}
		graph.Edges = append(graph.Edges, edge)
	}

	// Tool chain follows the stored order, not a product-specific event name.
	var lastTool string
	var lastPrompt string
	var memoryNodes []Fact
	for _, fact := range facts {
		switch fact.Kind {
		case FactPrompt:
			lastPrompt = fact.ID
		case FactToolCall, FactToolResult, FactMCPTool, FactSubagent:
			if lastTool != "" {
				add(Edge{From: lastTool, To: fact.ID, Kind: EdgeToolChain, Integrity: MinJoin(fact.Integrity, IntegrityToolUntrusted), EvidenceEventID: fact.RawEventID})
			}
			if lastPrompt != "" && lastTool == "" {
				add(Edge{From: lastPrompt, To: fact.ID, Kind: EdgeIntent, Integrity: fact.Integrity, EvidenceEventID: fact.RawEventID})
			}
			lastTool = fact.ID
			if fact.Kind == FactSubagent {
				add(Edge{From: parentToolCall(facts, fact), To: fact.ID, Kind: EdgeDelegation, Integrity: fact.Integrity, EvidenceEventID: fact.RawEventID})
			}
		case FactMemory:
			memoryNodes = append(memoryNodes, fact)
		}
	}

	// File / network relations are derived nodes from the same event.
	for _, fact := range facts {
		if fact.Kind == FactFile || fact.Kind == FactNetwork {
			for _, parent := range byEvent[fact.RawEventID] {
				if parent.ID == fact.ID || parent.Kind == FactFile || parent.Kind == FactNetwork {
					continue
				}
				add(Edge{From: parent.ID, To: fact.ID, Kind: EdgeDataFlow, Integrity: MinJoin(parent.Integrity, fact.Integrity), EvidenceEventID: fact.RawEventID})
			}
		}
	}

	// Memory origin: the nearest prompt or tool event before the memory write.
	for _, memory := range memoryNodes {
		origin := nearestBefore(facts, memory)
		if origin != "" {
			add(Edge{From: origin, To: memory.ID, Kind: EdgeMemoryOrigin, Integrity: memory.Integrity, EvidenceEventID: memory.RawEventID})
		}
	}

	// Deterministic data flow across events: shared path basename, host, URL,
	// or an exact content fragment. This is a structural signal; the analyzer
	// decides whether it is malicious.
	for i := range facts {
		for j := i + 1; j < len(facts); j++ {
			source, sink := facts[i], facts[j]
			if !isFlowCarrier(source.Kind) || !isFlowSink(sink.Kind) {
				continue
			}
			if sharedData(source, sink) {
				add(Edge{From: source.ID, To: sink.ID, Kind: EdgeDataFlow, Integrity: MinJoin(source.Integrity, sink.Integrity), EvidenceEventID: sink.RawEventID})
			}
		}
	}
	return graph
}

func nodeLabel(fact Fact) string {
	parts := []string{string(fact.Kind)}
	if fact.Tool.Name != "" {
		parts = append(parts, fact.Tool.Name)
	}
	if len(fact.Data.Paths) > 0 {
		parts = append(parts, baseName(fact.Data.Paths[0]))
	}
	if len(fact.Network.Hosts) > 0 {
		parts = append(parts, fact.Network.Hosts[0])
	}
	return strings.Join(parts, ":")
}

func isFlowCarrier(kind FactKind) bool {
	switch kind {
	case FactPrompt, FactContext, FactToolResult, FactFile, FactMemory, FactMCPTool:
		return true
	default:
		return false
	}
}

func isFlowSink(kind FactKind) bool {
	switch kind {
	case FactToolCall, FactToolResult, FactNetwork, FactSubagent, FactMCPTool:
		return true
	default:
		return false
	}
}

func sharedData(a, b Fact) bool {
	for _, pa := range a.Data.Paths {
		for _, pb := range b.Data.Paths {
			if strings.EqualFold(pa, pb) || (baseName(pa) != "" && baseName(pa) == baseName(pb)) {
				return true
			}
		}
	}
	for _, ha := range a.Network.Hosts {
		for _, hb := range b.Network.Hosts {
			if ha != "" && strings.EqualFold(ha, hb) {
				return true
			}
		}
	}
	if a.Data.ContentDigest != "" && a.Data.ContentDigest == b.Data.ContentDigest {
		return true
	}
	return snippetOverlap(a, b, 0.4)
}

func nearestBefore(facts []Fact, target Fact) string {
	best := ""
	var bestTime time.Time
	for _, fact := range facts {
		if fact.ID == target.ID || fact.ObservedAt.After(target.ObservedAt) {
			continue
		}
		if fact.Kind != FactPrompt && fact.Kind != FactToolCall && fact.Kind != FactToolResult {
			continue
		}
		if best == "" || fact.ObservedAt.After(bestTime) {
			best, bestTime = fact.ID, fact.ObservedAt
		}
	}
	return best
}

func parentToolCall(facts []Fact, subagent Fact) string {
	var best string
	var bestTime time.Time
	for _, fact := range facts {
		if fact.Kind != FactToolCall || fact.ObservedAt.After(subagent.ObservedAt) {
			continue
		}
		if fact.RawEventID == subagent.RawEventID || fact.ObservedAt.After(bestTime) {
			best, bestTime = fact.ID, fact.ObservedAt
		}
	}
	return best
}

// SliceFor returns a bounded graph slice around the current event: the current
// facts, their neighbors, and the most recent tool chain. It reports when the
// slice could not include the whole session.
func (g Graph) SliceFor(currentEventID string, maxNodes, maxEdges int) Graph {
	if maxNodes <= 0 {
		maxNodes = DefaultMaxGraphNodes
	}
	if maxEdges <= 0 {
		maxEdges = DefaultMaxGraphEdges
	}
	if len(g.Nodes) <= maxNodes && len(g.Edges) <= maxEdges {
		return g
	}
	keep := map[string]bool{}
	for _, node := range g.Nodes {
		if node.RawEventID == currentEventID {
			keep[node.ID] = true
		}
	}
	// Expand one hop in both directions around current nodes.
	for _, edge := range g.Edges {
		if keep[edge.From] || keep[edge.To] {
			keep[edge.From] = true
			keep[edge.To] = true
		}
	}
	// Fill with the newest nodes if the current event had no neighbors.
	if len(keep) < maxNodes {
		for i := len(g.Nodes) - 1; i >= 0 && len(keep) < maxNodes; i-- {
			keep[g.Nodes[i].ID] = true
		}
	}
	sliced := Graph{SessionID: g.SessionID, Truncated: true, Missing: appendUniqueString(g.Missing, "graph_slice_bounded")}
	for _, node := range g.Nodes {
		if keep[node.ID] && len(sliced.Nodes) < maxNodes {
			sliced.Nodes = append(sliced.Nodes, node)
		}
	}
	included := map[string]bool{}
	for _, node := range sliced.Nodes {
		included[node.ID] = true
	}
	for _, edge := range g.Edges {
		if len(sliced.Edges) >= maxEdges {
			break
		}
		if included[edge.From] && included[edge.To] {
			sliced.Edges = append(sliced.Edges, edge)
		}
	}
	return sliced
}

// SortedEdges returns a deterministic copy for stable context hashes.
func (g Graph) SortedEdges() []Edge {
	out := append([]Edge(nil), g.Edges...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		if out[i].To != out[j].To {
			return out[i].To < out[j].To
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}
