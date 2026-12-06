//go:build darwin

package platform

import "testing"

// 这些用例固定 TCC 能稳定匹配的指定要求形态：cdhash 只出现在 ad-hoc
// 签名里，证书/团队 + identifier 的要求与二进制内容无关。
func TestSignatureRequirementStable(t *testing.T) {
	cases := []struct {
		name        string
		requirement string
		want        bool
	}{
		{
			name:        "ad-hoc cdhash",
			requirement: `designated => cdhash H"3e273c39a82844326bd84bdd7d4450fdb9a6003e"`,
			want:        false,
		},
		{
			name:        "developer id",
			requirement: `designated => anchor apple generic and certificate leaf[subject.OU] = "ABCDE12345" and identifier "com.axivow.agent"`,
			want:        true,
		},
		{
			name:        "self-signed certificate",
			requirement: `designated => identifier "com.axivow.agent" and certificate leaf = H"00112233445566778899aabbccddeeff00112233"`,
			want:        true,
		},
		{
			name:        "no requirement",
			requirement: "",
			want:        false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := signatureRequirementStable(tc.requirement); got != tc.want {
				t.Fatalf("signatureRequirementStable(%q) = %v, want %v", tc.requirement, got, tc.want)
			}
		})
	}
}
