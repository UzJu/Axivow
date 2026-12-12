package judgment

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// TestDetectionModelAdapterPreservesContextOverflowIdentity keeps both error
// identities: the async analyzer refits on detection.ErrContextOverflow while
// the synchronous failure mapping still classifies the provider error.
func TestDetectionModelAdapterPreservesContextOverflowIdentity(t *testing.T) {
	adapter := detectionModelAdapter{source: func() (Model, error) {
		return fakeModel{err: modelprovider.ErrContextOverflow}, nil
	}}
	_, err := adapter.Generate(context.Background(), "profile", "system", "input")
	if !errors.Is(err, detection.ErrContextOverflow) {
		t.Fatalf("detection.ErrContextOverflow 未保留: %v", err)
	}
	if !errors.Is(err, modelprovider.ErrContextOverflow) {
		t.Fatalf("modelprovider.ErrContextOverflow 未保留: %v", err)
	}
}
