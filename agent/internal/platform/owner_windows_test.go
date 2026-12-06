//go:build windows

package platform

import "testing"

func TestSecureUserSDDL(t *testing.T) {
	const sid = "S-1-5-21-1004336348-1177238915-682003330-1001"
	cases := []struct {
		name string
		dir  bool
		want string
	}{
		{
			name: "directory inherits to children",
			dir:  true,
			want: "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + sid + ")",
		},
		{
			name: "file gets an explicit ace",
			dir:  false,
			want: "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + sid + ")",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := secureUserSDDL(sid, tc.dir); got != tc.want {
				t.Fatalf("secureUserSDDL = %q, want %q", got, tc.want)
			}
		})
	}
}
