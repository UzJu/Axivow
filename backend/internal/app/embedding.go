package app

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// modelEmbedder adapts the provider batch result to the detection embedder
// contract without exposing token usage to the analyzer.
type modelEmbedder struct{ service *modelprovider.Service }

func (m modelEmbedder) Embed(ctx context.Context, profileID string, texts []string) ([][]float32, error) {
	result, err := m.service.Embed(ctx, profileID, texts)
	if err != nil {
		return nil, err
	}
	return result.Vectors, nil
}

func embeddingSource(manager *modelprovider.Manager) judgment.EmbeddingSource {
	return func() (judgment.EmbeddingModel, error) {
		service, err := manager.Current()
		if err != nil {
			return nil, err
		}
		return modelEmbedder{service: service}, nil
	}
}
