package detection

import "context"

// Embedder is the L2 semantic provider surface. Implementations must return
// one vector per input, in order, with a consistent dimension.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// EmbeddingSource resolves the current embedding provider on each analysis so
// configuration revisions take effect without restarting the worker.
type EmbeddingSource func() (Embedder, error)
