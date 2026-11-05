package external

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/test/runtimeeval"
)

// LoadDir imports every normalized *.jsonl file in dir as one external corpus.
// Files are read in lexical order, rows are normalized/validated by Append, and
// the same ID+content dedupe/conflict rules apply across files. No data is
// synthesized: an empty directory is an error.
func LoadDir(dir string, opts AppendOptions) ([]runtimeeval.Case, AppendReport, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, AppendReport{}, err
	}
	var files []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".jsonl") {
			continue
		}
		files = append(files, entry.Name())
	}
	if len(files) == 0 {
		return nil, AppendReport{}, fmt.Errorf("no *.jsonl files in %s", dir)
	}
	sort.Strings(files)
	var rows []ExternalRow
	for _, name := range files {
		fileRows, err := LoadRows(filepath.Join(dir, name))
		if err != nil {
			return nil, AppendReport{}, fmt.Errorf("%s: %w", name, err)
		}
		rows = append(rows, fileRows...)
	}
	if len(rows) == 0 {
		return nil, AppendReport{}, fmt.Errorf("external corpus %s has no rows", dir)
	}
	cases, report, err := Append(nil, rows, opts)
	if err != nil {
		return nil, report, err
	}
	return cases, report, nil
}
