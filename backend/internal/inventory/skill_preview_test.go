package inventory

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

func previewArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Mode:     0o600,
			Size:     int64(len(data)),
			Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBuildSkillPreviewExtractsTextAndMarksBinary(t *testing.T) {
	archive := previewArchive(t, map[string][]byte{
		"demo/SKILL.md": []byte("# Demo\n\nUse this skill.\n"),
		"demo/logo.png": {0x89, 0x50, 0x4e, 0x47, 0x00, 0xff},
		"../evil.md":    []byte("should not appear"),
	})
	preview, err := BuildSkillPreview(archive)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Files) != 2 {
		t.Fatalf("files = %d, want 2 (unsafe path skipped)", len(preview.Files))
	}
	for _, file := range preview.Files {
		switch file.Path {
		case "demo/SKILL.md":
			if file.Binary || file.Content == "" {
				t.Fatalf("SKILL.md should be text: %+v", file)
			}
		case "demo/logo.png":
			if !file.Binary || file.Content != "" {
				t.Fatalf("png should be binary: %+v", file)
			}
		default:
			t.Fatalf("unexpected file %q", file.Path)
		}
	}
}

func TestBuildSkillPreviewRejectsInvalidArchive(t *testing.T) {
	if _, err := BuildSkillPreview([]byte("not gzip")); err == nil {
		t.Fatal("invalid archive must fail")
	}
}
