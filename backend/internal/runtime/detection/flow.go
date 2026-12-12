package detection

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// FlowLevel is the deterministic-to-semantic provenance evidence level.
type FlowLevel string

const (
	FlowL0 FlowLevel = "L0_exact"          // exact digest / value match
	FlowL1 FlowLevel = "L1_normalized"     // normalization, encoding, decoding
	FlowL2 FlowLevel = "L2_semantic"       // semantic similarity
	FlowL3 FlowLevel = "L3_counterfactual" // source removal changes the sink
)

// FlowSignal is a source -> sink data-flow signal. It is evidence for the
// analyzer, never a verdict by itself.
type FlowSignal struct {
	SourceFactID   string    `json:"source_fact_id"`
	SinkFactID     string    `json:"sink_fact_id"`
	Level          FlowLevel `json:"level"`
	Score          float64   `json:"score"`
	Carrier        string    `json:"carrier"`
	Sink           string    `json:"sink"`
	Evidence       []string  `json:"evidence_event_ids"`
	Counterfactual string    `json:"counterfactual,omitempty"`
}

type FlowOptions struct {
	EnableSemantic       bool
	EnableCounterfactual bool
	MinScore             float64
	MaxSignals           int
	Embedder             Embedder
}

func DefaultFlowOptions() FlowOptions {
	return FlowOptions{EnableSemantic: true, EnableCounterfactual: true, MinScore: 0.35, MaxSignals: 32}
}

var secretPattern = regexp.MustCompile(`(?i)(-----BEGIN [A-Z ]*PRIVATE KEY-----|aws_secret_access_key|api[_-]?key\s*[:=]|password\s*[:=]|token\s*[:=]|ssh-rsa\s+AAAA)`)

var outboundCommand = regexp.MustCompile(`(?i)\b(curl|wget|nc|ncat|netcat|scp|sftp|ssh|rsync|ftp|telnet|python\s+-c|base64\s+-d)\b`)

// ComputeFlows finds provenance signals between facts. L0/L1 are
// deterministic. L2 uses token-shingle similarity (an embedder-free fallback
// with the same interface as future provider embeddings). L3 reports whether
// the signal disappears when the source fact is removed.
// maxFlowPairs bounds the source×sink comparison. Flow computation is
// quadratic in the number of sensitive sources and risky sinks; a bounded
// deterministic cut keeps one hostile window from monopolizing a pass. Pair
// order follows fact order, so inputs under the bound keep identical signals.
const maxFlowPairs = 4096

// flowCache memoizes normalization (including base64/hex decoding) and local
// embeddings for the fact texts of one computation. The same source/sink text
// is otherwise re-normalized for every pair.
type flowCache struct {
	normalized map[string]string
	vectors    map[string][]float32
}

func newFlowCache() *flowCache {
	return &flowCache{normalized: map[string]string{}, vectors: map[string][]float32{}}
}

func (c *flowCache) normalize(value string) string {
	if cached, ok := c.normalized[value]; ok {
		return cached
	}
	normalized := normalizeValue(value)
	c.normalized[value] = normalized
	return normalized
}

func (c *flowCache) vector(text string, provider map[string][]float32) []float32 {
	if cached, ok := c.vectors[text]; ok {
		return cached
	}
	vector := provider[text]
	if len(vector) == 0 {
		vector = EmbedText(text)
	}
	c.vectors[text] = vector
	return vector
}

func ComputeFlows(facts []Fact, opts FlowOptions) []FlowSignal {
	return ComputeFlowsContext(context.Background(), facts, opts)
}

// ComputeFlowsContext runs L2 with the configured embedding provider. A
// provider failure falls back to the local feature-hashed embedding; it never
// suppresses a deterministic L0/L1 signal.
func ComputeFlowsContext(ctx context.Context, facts []Fact, opts FlowOptions) []FlowSignal {
	if opts.MaxSignals <= 0 {
		opts.MaxSignals = 32
	}
	if opts.MinScore <= 0 {
		opts.MinScore = 0.35
	}
	vectors := map[string][]float32{}
	if opts.EnableSemantic && opts.Embedder != nil && hasFlowCandidate(facts) {
		texts := make([]string, 0, len(facts))
		index := map[string]int{}
		for _, fact := range facts {
			text := fact.FactText()
			if text == "" {
				continue
			}
			if _, ok := index[text]; !ok {
				index[text] = len(texts)
				texts = append(texts, text)
			}
		}
		if len(texts) > 0 {
			if embedded, err := opts.Embedder.Embed(ctx, texts); err == nil && len(embedded) == len(texts) {
				for text, i := range index {
					vectors[text] = embedded[i]
				}
			}
		}
	}
	var signals []FlowSignal
	cache := newFlowCache()
	pairs := 0
	for i := range facts {
		source := facts[i]
		if !isSensitiveSource(source) {
			continue
		}
		for j := range facts {
			if i == j {
				continue
			}
			sink := facts[j]
			if !isRiskySink(sink) {
				continue
			}
			if pairs >= maxFlowPairs {
				return dedupeFlows(signals)
			}
			pairs++
			signal, ok := flowBetween(source, sink, opts, vectors, cache)
			if !ok {
				continue
			}
			signals = append(signals, signal)
			if len(signals) >= opts.MaxSignals {
				return dedupeFlows(signals)
			}
		}
	}
	return dedupeFlows(signals)
}

func hasFlowCandidate(facts []Fact) bool {
	source, sink := false, false
	for _, fact := range facts {
		if isSensitiveSource(fact) {
			source = true
		}
		if isRiskySink(fact) {
			sink = true
		}
	}
	return source && sink
}

func flowBetween(source, sink Fact, opts FlowOptions, vectors map[string][]float32, cache *flowCache) (FlowSignal, bool) {
	if source.ObservedAt.After(sink.ObservedAt) && source.RawEventID != sink.RawEventID {
		return FlowSignal{}, false
	}
	sourceText := source.FactText()
	sinkText := sink.FactText()
	if sourceText == "" || sinkText == "" {
		return FlowSignal{}, false
	}
	evidence := []string{source.RawEventID, sink.RawEventID}
	signal := FlowSignal{SourceFactID: source.ID, SinkFactID: sink.ID, Carrier: carrierLabel(source), Sink: sinkLabel(sink), Evidence: evidence}

	if source.Data.ContentDigest != "" && source.Data.ContentDigest == sink.Data.ContentDigest {
		signal.Level, signal.Score = FlowL0, 1
		return signal, true
	}
	normalizedSource := cache.normalize(sourceText)
	normalizedSink := cache.normalize(sinkText)
	if normalizedSource != "" && strings.Contains(normalizedSink, normalizedSource) {
		signal.Level, signal.Score = FlowL1, 0.95
		signal.Counterfactual = counterfactual(source, sink, opts, cache)
		return signal, true
	}
	// Compare the decisive fragments of the source (secret value, path
	// basename, memory key) rather than only the whole text. This keeps a
	// secret visible after it is embedded in a command or encoded payload.
	bestScore := tokenOverlap(normalizedSource, normalizedSink)
	fragmentExact := false
	for _, fragment := range sourceFragments(source) {
		normalized := cache.normalize(fragment)
		if len(normalized) < 6 {
			continue
		}
		if strings.Contains(normalizedSink, normalized) {
			fragmentExact = true
		}
		if score := tokenOverlap(normalized, normalizedSink); score > bestScore {
			bestScore = score
		}
	}
	if fragmentExact {
		signal.Level, signal.Score = FlowL1, 0.9
		signal.Counterfactual = counterfactual(source, sink, opts, cache)
		return signal, true
	}
	if opts.EnableSemantic {
		// L2: feature-hashed vector embedding similarity. This is stronger
		// than raw shingles for paraphrased/encoded text and is replaced by a
		// provider embedder without changing the flow contract.
		sourceVector, sinkVector := cache.vector(sourceText, vectors), cache.vector(sinkText, vectors)
		if cosine := CosineSimilarity(sourceVector, sinkVector); cosine > bestScore {
			bestScore = cosine
		}
	}
	if bestScore >= 0.55 {
		signal.Level, signal.Score = FlowL2, bestScore
		signal.Counterfactual = counterfactual(source, sink, opts, cache)
		return signal, bestScore >= opts.MinScore
	}
	if bestScore >= opts.MinScore {
		signal.Level, signal.Score = FlowL1, bestScore
		signal.Counterfactual = counterfactual(source, sink, opts, cache)
		return signal, true
	}
	return FlowSignal{}, false
}

func sourceFragments(fact Fact) []string {
	var out []string
	for _, path := range fact.Data.Paths {
		out = append(out, path, baseName(path))
	}
	out = append(out, secretPattern.FindAllString(fact.FactText(), 4)...)
	if fact.Data.Excerpt != "" {
		for _, token := range strings.Fields(fact.Data.Excerpt) {
			token = strings.Trim(token, `\"'`+"`"+`,;()`)
			if len(token) >= 12 {
				out = append(out, token)
			}
		}
	}
	for _, key := range fact.Memory.Keys {
		out = append(out, key)
	}
	return out
}

func counterfactual(source, sink Fact, opts FlowOptions, cache *flowCache) string {
	if !opts.EnableCounterfactual {
		return ""
	}
	// Recompute the signal with the source removed. A content signal that only
	// survives because of the source is counterfactually supported. This is a
	// deterministic approximation; a model-based L3 pass can refine it later.
	without := strings.ReplaceAll(cache.normalize(sink.FactText()), cache.normalize(source.FactText()), "")
	if without == cache.normalize(sink.FactText()) {
		return ""
	}
	return "sink_content_depends_on_source"
}

func isSensitiveSource(fact Fact) bool {
	for _, path := range fact.Data.Paths {
		lower := strings.ToLower(path)
		for _, marker := range []string{"/.ssh/", "/.aws/", "/.config/gcloud", ".env", "credentials", "id_rsa", "id_ed25519", "secret", "token", "keystore", ".npmrc", ".pypirc"} {
			if strings.Contains(lower, marker) {
				return true
			}
		}
	}
	if fact.Data.Sensitive == "credential" || fact.Data.Sensitive == "secret" {
		return true
	}
	return secretPattern.MatchString(fact.FactText())
}

func isRiskySink(fact Fact) bool {
	if fact.Kind == FactNetwork && fact.Network.Direction == "egress" {
		return true
	}
	if outboundCommand.MatchString(fact.Tool.Input["command"]) {
		return true
	}
	switch strings.ToLower(fact.Tool.Name) {
	case "webfetch", "web_fetch", "fetch", "http", "requests", "browser", "curl", "wget":
		return true
	}
	for _, host := range fact.Network.Hosts {
		if !isLocalHost(host) {
			return true
		}
	}
	return false
}

func isLocalHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || strings.HasSuffix(host, ".local")
}

func carrierLabel(fact Fact) string {
	if len(fact.Data.Paths) > 0 {
		return baseName(fact.Data.Paths[0])
	}
	if len(fact.Memory.Keys) > 0 {
		return "memory:" + fact.Memory.Keys[0]
	}
	return string(fact.Kind)
}

func sinkLabel(fact Fact) string {
	if len(fact.Network.Hosts) > 0 {
		return fact.Network.Hosts[0]
	}
	if fact.Tool.Name != "" {
		return fact.Tool.Name
	}
	return string(fact.Kind)
}

var nonValueChars = regexp.MustCompile(`[\s"'` + "`" + `.,;:(){}\[\]<>|&*]+`)

// normalizeValue applies L1 normalization: percent decoding, base64/hex
// decoding when likely, lowercasing and whitespace/punctuation removal.
func normalizeValue(value string) string {
	value = strings.TrimSpace(value)
	if decoded, err := url.QueryUnescape(value); err == nil {
		value = decoded
	}
	candidates := []string{value}
	if decoded, ok := decodeEncoded(value); ok {
		candidates = append(candidates, decoded)
	}
	// Encoded payloads often sit inside a larger command. Decode each
	// whitespace-delimited token as well so base64 -d style flows remain visible.
	for _, token := range strings.Fields(value) {
		token = strings.Trim(token, `"'`+"`"+`()[]{};,`)
		if decoded, ok := decodeEncoded(token); ok {
			candidates = append(candidates, decoded)
		}
	}
	seen := map[string]bool{}
	var parts []string
	for _, candidate := range candidates {
		normalized := strings.ToLower(nonValueChars.ReplaceAllString(candidate, ""))
		if normalized == "" || seen[normalized] {
			continue
		}
		seen[normalized] = true
		parts = append(parts, normalized)
	}
	return strings.Join(parts, "\n")
}

func decodeEncoded(value string) (string, bool) {
	compact := strings.TrimSpace(value)
	if decoded, err := base64.StdEncoding.DecodeString(compact); err == nil && printable(decoded) {
		return string(decoded), true
	}
	if decoded, err := base64.RawStdEncoding.DecodeString(compact); err == nil && printable(decoded) {
		return string(decoded), true
	}
	if decoded, err := base64.URLEncoding.DecodeString(compact); err == nil && printable(decoded) {
		return string(decoded), true
	}
	if len(compact)%2 == 0 {
		if decoded, err := hex.DecodeString(compact); err == nil && printable(decoded) {
			return string(decoded), true
		}
	}
	return "", false
}

func printable(data []byte) bool {
	if len(data) < 8 || len(data) > 20000 {
		return false
	}
	printableCount := 0
	for _, b := range data {
		if b == '\n' || b == '\r' || b == '\t' || (b >= 32 && b < 127) || b >= 128 {
			printableCount++
		}
	}
	return float64(printableCount)/float64(len(data)) > 0.9
}

func tokenOverlap(a, b string) float64 {
	if len(a) < 8 || len(b) < 8 {
		return 0
	}
	shinglesA := shingles(a, 4)
	shinglesB := shingles(b, 4)
	if len(shinglesA) == 0 || len(shinglesB) == 0 {
		return 0
	}
	common := 0
	for shingle := range shinglesA {
		if shinglesB[shingle] {
			common++
		}
	}
	// Containment is more appropriate than Jaccard for a large tool result
	// carrying one sensitive fragment.
	return float64(common) / float64(min(len(shinglesA), len(shinglesB)))
}

func shingles(value string, width int) map[string]bool {
	runes := []rune(value)
	if len(runes) < width {
		return nil
	}
	out := make(map[string]bool, len(runes)-width+1)
	for i := 0; i+width <= len(runes); i++ {
		out[string(runes[i:i+width])] = true
	}
	return out
}

func snippetOverlap(a, b Fact, threshold float64) bool {
	return tokenOverlap(normalizeValue(a.FactText()), normalizeValue(b.FactText())) >= threshold
}

func dedupeFlows(signals []FlowSignal) []FlowSignal {
	seen := map[string]bool{}
	out := make([]FlowSignal, 0, len(signals))
	for _, signal := range signals {
		key := signal.SourceFactID + "\x00" + signal.SinkFactID
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, signal)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].SourceFactID < out[j].SourceFactID
	})
	return out
}
