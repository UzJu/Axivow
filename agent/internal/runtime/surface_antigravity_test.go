package runtime

import "testing"

func TestProductSurfaceFromPathAntigravity(t *testing.T) {
	cases := []struct{ path, want string }{
		{"/Users/u/.local/bin/agy", "cli"},
		{"/opt/homebrew/bin/agy", "cli"},
		{"/Applications/Antigravity.app/Contents/MacOS/Antigravity", "desktop"},
		{"/Applications/Antigravity IDE.app/Contents/MacOS/Antigravity IDE", "ide"},
		{"/Applications/Antigravity IDE.app/Contents/MacOS/Electron", "ide"},
		{`C:\Users\u\AppData\Local\Programs\Antigravity IDE\Antigravity IDE.exe`, "ide"},
		{"/usr/bin/unrelated", "unknown"},
	}
	for _, tc := range cases {
		if got := ProductSurfaceFromPath("antigravity", tc.path); got != tc.want {
			t.Errorf("ProductSurfaceFromPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}
