package platform

import "testing"

func TestPrettyHostnameFrom(t *testing.T) {
	cases := map[string]string{
		"PRETTY_HOSTNAME=\"张工的笔记本\"\n": "张工的笔记本",
		"PRETTY_HOSTNAME='dev box'\n":  "dev box",
		"STATIC_HOSTNAME=box\n":        "",
		"":                             "",
	}
	for in, want := range cases {
		if got := prettyHostnameFrom([]byte(in)); got != want {
			t.Fatalf("prettyHostnameFrom(%q) = %q，期望 %q", in, got, want)
		}
	}
}
