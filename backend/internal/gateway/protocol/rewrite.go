package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

type Edit struct {
	FieldPath   string
	Start, End  int
	Replacement string
}

func ApplyEdits(body []byte, edits []Edit) ([]byte, error) {
	if len(edits) == 0 {
		return body, nil
	}
	sorted := append([]Edit(nil), edits...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Start < sorted[j].Start })
	last := 0
	var out bytes.Buffer
	for _, e := range sorted {
		if e.Start < last || e.End < e.Start || e.End > len(body) {
			return nil, fmt.Errorf("edit 区间无效或重叠: %s [%d,%d)", e.FieldPath, e.Start, e.End)
		}
		out.Write(body[last:e.Start])
		out.Write(quoteNoHTML(e.Replacement))
		last = e.End
	}
	out.Write(body[last:])
	return out.Bytes(), nil
}

// ApplyFieldReplacements replaces whole JSON string fields by path.
func ApplyFieldReplacements(body []byte, replacements map[string]string) ([]byte, error) {
	if len(replacements) == 0 {
		return body, nil
	}
	var edits []Edit
	err := WalkStrings(body, func(path string, start, end int, value string) error {
		if rep, ok := replacements[path]; ok {
			edits = append(edits, Edit{FieldPath: path, Start: start, End: end, Replacement: rep})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ApplyEdits(body, edits)
}

// quoteNoHTML encodes a JSON string without escaping <, > or &.
func quoteNoHTML(s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimRight(buf.Bytes(), "\n")
}
