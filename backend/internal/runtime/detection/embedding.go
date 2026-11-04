package detection

import (
	"hash/fnv"
	"math"
	"strings"
)

// EmbeddingDim is the fixed dimension of the local semantic embedding. The
// embedding is deterministic feature hashing over character n-grams and word
// tokens, so L2 works without an external embedding provider and remains
// reproducible across machines. A provider-backed embedder can implement the
// same vectors later without changing flow thresholds.
const EmbeddingDim = 256

// EmbedText returns an L2-normalized feature-hashed embedding.
func EmbedText(text string) []float32 {
	vector := make([]float32, EmbeddingDim)
	text = strings.ToLower(strings.Join(strings.Fields(text), " "))
	if text == "" {
		return vector
	}
	add := func(token string, weight float32) {
		if token == "" {
			return
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(token))
		index := int(h.Sum32() % EmbeddingDim)
		vector[index] += weight
	}
	for _, word := range strings.Fields(text) {
		add("w:"+word, 1.0)
		runes := []rune(word)
		for n := 3; n <= 5; n++ {
			for i := 0; i+n <= len(runes); i++ {
				add("c:"+string(runes[i:i+n]), 0.35)
			}
		}
	}
	var norm float64
	for _, value := range vector {
		norm += float64(value * value)
	}
	if norm == 0 {
		return vector
	}
	norm = math.Sqrt(norm)
	for i := range vector {
		vector[i] = float32(float64(vector[i]) / norm)
	}
	return vector
}

// CosineSimilarity returns the cosine of two embedding vectors.
func CosineSimilarity(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i] * b[i])
		na += float64(a[i] * a[i])
		nb += float64(b[i] * b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
