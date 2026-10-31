package app

import (
	"encoding/json"

	"google.golang.org/protobuf/types/known/structpb"
)

// metadataStruct converts arbitrary scrubbed asset metadata to a protobuf
// Struct. structpb.NewStruct only accepts exact Go types (map[string]any,
// []any, primitives); Go-typed values such as []string or map[string]bool are
// rejected and previously caused the whole metadata object to be dropped.
// Round-tripping through JSON normalizes nested values first.
func metadataStruct(metadata map[string]any) *structpb.Struct {
	if len(metadata) == 0 {
		return nil
	}
	data, err := json.Marshal(metadata)
	if err != nil {
		return nil
	}
	var generic map[string]any
	if err := json.Unmarshal(data, &generic); err != nil {
		return nil
	}
	value, err := structpb.NewStruct(generic)
	if err != nil {
		return nil
	}
	return value
}
