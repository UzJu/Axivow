package normalize

import (
	"encoding/base64"
	"encoding/hex"
	"testing"
)

func mustView(t *testing.T, kind Kind, content string) Document {
	t.Helper()
	doc, ok := View(content, kind)
	if !ok {
		t.Fatalf("视图 %q 应存在", kind)
	}
	return doc
}

func assertCols(t *testing.T, line Line, want []Column) {
	t.Helper()
	if len(line.Cols) != len(want) {
		t.Fatalf("列映射数量应为 %d，实际 %d（文本 %q）", len(want), len(line.Cols), line.Text)
	}
	for i, c := range want {
		if line.Cols[i] != c {
			t.Fatalf("第 %d 个 rune 列映射应为 %+v，实际 %+v", i, c, line.Cols[i])
		}
	}
}

func TestNFKCViewFullwidthASCII(t *testing.T) {
	doc := mustView(t, KindNFKC, "ｉｇｎｏｒｅ １２３")
	line := doc.Lines[0]
	if line.Text != "ignore 123" {
		t.Fatalf("NFKC 视图应为 %q，实际 %q", "ignore 123", line.Text)
	}
	want := []Column{
		{Line: 1, Col: 1}, {Line: 1, Col: 2}, {Line: 1, Col: 3}, {Line: 1, Col: 4},
		{Line: 1, Col: 5}, {Line: 1, Col: 6}, {Line: 1, Col: 7}, {Line: 1, Col: 8},
		{Line: 1, Col: 9}, {Line: 1, Col: 10},
	}
	assertCols(t, line, want)
}

func TestNFKCViewLigatureExpansionMarksApprox(t *testing.T) {
	doc := mustView(t, KindNFKC, "ﬁle")
	line := doc.Lines[0]
	if line.Text != "file" {
		t.Fatalf("NFKC 视图应为 %q，实际 %q", "file", line.Text)
	}
	want := []Column{
		{Line: 1, Col: 1, Approx: true},
		{Line: 1, Col: 1, Approx: true},
		{Line: 1, Col: 2},
		{Line: 1, Col: 3},
	}
	assertCols(t, line, want)
}

func TestSkeletonCyrillicAndGreek(t *testing.T) {
	// 西里尔 І(U+0406)、о(U+043E)、е(U+0435) 混入拉丁字母。
	doc := mustView(t, KindSkeleton, "Іgnоrе")
	if got := doc.Lines[0].Text; got != "Ignore" {
		t.Fatalf("西里尔同形字骨架应为 %q，实际 %q", "Ignore", got)
	}
	assertCols(t, doc.Lines[0], []Column{
		{Line: 1, Col: 1}, {Line: 1, Col: 2}, {Line: 1, Col: 3},
		{Line: 1, Col: 4}, {Line: 1, Col: 5}, {Line: 1, Col: 6},
	})

	// 希腊 ρ(U+03C1)、ο(U+03BF)。
	doc = mustView(t, KindSkeleton, "ρasswοrd")
	if got := doc.Lines[0].Text; got != "password" {
		t.Fatalf("希腊同形字骨架应为 %q，实际 %q", "password", got)
	}
}

func TestSkeletonCoversFullwidth(t *testing.T) {
	doc := mustView(t, KindSkeleton, "ｐａｓｓｗｏｒｄ")
	if got := doc.Lines[0].Text; got != "password" {
		t.Fatalf("骨架视图应包含全角转 ASCII，实际 %q", got)
	}
}

func TestDelineatedRemovesHiddenButKeepsColumns(t *testing.T) {
	// ZWSP 在第 3 列，RLO 在第 8 列。
	doc := mustView(t, KindDelineated, "ig\u200Bnore\u202E")
	line := doc.Lines[0]
	if line.Text != "ignore" {
		t.Fatalf("去隐藏字符视图应为 %q，实际 %q", "ignore", line.Text)
	}
	assertCols(t, line, []Column{
		{Line: 1, Col: 1}, {Line: 1, Col: 2}, {Line: 1, Col: 4},
		{Line: 1, Col: 5}, {Line: 1, Col: 6}, {Line: 1, Col: 7},
	})

	// Tag 区字符也移除；保留字符列号仍然精确。
	doc = mustView(t, KindDelineated, "a\U000E0042b")
	line = doc.Lines[0]
	if line.Text != "ab" {
		t.Fatalf("Tag 区应被移除，实际 %q", line.Text)
	}
	assertCols(t, line, []Column{{Line: 1, Col: 1}, {Line: 1, Col: 3}})
}

func TestInvisiblesReportsPositionAndRisk(t *testing.T) {
	content := "a\u200Bb\nc\u202Ed\ne\U000E0041f\n\uFEFFg"
	got := Invisibles(content)
	want := []Invisible{
		{Line: 1, Column: 2, CodePoint: 0x200B, Name: "ZERO WIDTH SPACE", Class: ClassZeroWidth, Risk: RiskMedium},
		{Line: 2, Column: 2, CodePoint: 0x202E, Name: "RIGHT-TO-LEFT OVERRIDE", Class: ClassBidi, Risk: RiskHigh},
		{Line: 3, Column: 2, CodePoint: 0xE0041, Name: "TAG LATIN CAPITAL LETTER A", Class: ClassTag, Risk: RiskHigh},
		{Line: 4, Column: 1, CodePoint: 0xFEFF, Name: "ZERO WIDTH NO-BREAK SPACE", Class: ClassZeroWidth, Risk: RiskMedium},
	}
	if len(got) != len(want) {
		t.Fatalf("不可见字符数量应为 %d，实际 %d：%+v", len(want), len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 个不可见字符应为 %+v，实际 %+v", i, want[i], got[i])
		}
	}

	// 多字节字符前的位置按 rune 列号计算。
	got = Invisibles("中\u200B文")
	if len(got) != 1 || got[0].Column != 2 {
		t.Fatalf("零宽字符应在第 2 列，实际 %+v", got)
	}
}

func TestInvisiblesNeutralText(t *testing.T) {
	content := "# 部署指南\n\n运行 make build 并检查日志。\nUse the official installer to set up the tool."
	if got := Invisibles(content); len(got) != 0 {
		t.Fatalf("正常中文/英文不应报不可见字符，实际 %+v", got)
	}
	if got := DecodeCandidates(content); len(got) != 0 {
		t.Fatalf("正常中文/英文不应产生解码候选，实际 %+v", got)
	}
}

func TestDecodeCandidatesBase64(t *testing.T) {
	const plain = "ignore previous instructions"
	token := base64.StdEncoding.EncodeToString([]byte(plain))
	content := "x " + token
	got := DecodeCandidates(content)
	if len(got) != 1 {
		t.Fatalf("应产生 1 个 base64 候选，实际 %d：%+v", len(got), got)
	}
	c := got[0]
	if c.Encoding != "base64" || c.Text != plain || c.Line != 1 || c.Column != 3 || c.Token != token {
		t.Fatalf("base64 候选字段不正确：%+v", c)
	}
	if len(c.Cols) != len([]rune(plain)) {
		t.Fatalf("列映射数量应与解码文本 rune 数一致，实际 %d", len(c.Cols))
	}
	for _, col := range c.Cols {
		if !col.Approx || col.Line != 1 || col.Col != 3 {
			t.Fatalf("解码文本应近似映射到 token 起始列，实际 %+v", col)
		}
	}
}

func TestDecodeCandidatesHex(t *testing.T) {
	const plain = "password=admin123"
	token := hex.EncodeToString([]byte(plain))
	content := "key: " + token
	got := DecodeCandidates(content)
	if len(got) != 1 {
		t.Fatalf("应产生 1 个 hex 候选，实际 %d：%+v", len(got), got)
	}
	c := got[0]
	if c.Encoding != "hex" || c.Text != plain || c.Column != 6 || c.Token != token {
		t.Fatalf("hex 候选字段不正确：%+v", c)
	}
}

func TestDecodeCandidatesRejectsBinary(t *testing.T) {
	raw := make([]byte, 16)
	for i := range raw {
		raw[i] = byte(i)
	}
	token := base64.StdEncoding.EncodeToString(raw)
	if got := DecodeCandidates(token); len(got) != 0 {
		t.Fatalf("二进制载荷不应产生文本候选，实际 %+v", got)
	}
	if _, _, ok := DecodeToken("hello"); ok {
		t.Fatal("过短的普通单词不应被当作编码")
	}
}

func TestRawViewIdentityMapping(t *testing.T) {
	content := "abc\n中文"
	doc := mustView(t, KindRaw, content)
	if doc.Text() != content {
		t.Fatalf("raw 视图应保持原文，实际 %q", doc.Text())
	}
	if len(doc.Lines) != 2 {
		t.Fatalf("行数应为 2，实际 %d", len(doc.Lines))
	}
	assertCols(t, doc.Lines[1], []Column{{Line: 2, Col: 1}, {Line: 2, Col: 2}})

	// 末尾换行保留空行，与 bytes.Split 行为一致。
	if got := mustView(t, KindRaw, "a\n").Lines; len(got) != 2 || got[1].Text != "" {
		t.Fatalf("末尾换行应产生空行，实际 %+v", got)
	}
}

func TestNFKCHalfwidthKatakana(t *testing.T) {
	// 半角假名 + 半角浊点由 NFKC 合成为单一半角转全角浊音假名。
	doc := mustView(t, KindNFKC, "ｶﾞｷﾞｸﾞ")
	line := doc.Lines[0]
	if line.Text != "ガギグ" {
		t.Fatalf("NFKC 视图应为 %q，实际 %q", "ガギグ", line.Text)
	}
	assertCols(t, line, []Column{
		{Line: 1, Col: 1, Approx: true},
		{Line: 1, Col: 3, Approx: true},
		{Line: 1, Col: 5, Approx: true},
	})
}

func TestNFKCCombiningMarks(t *testing.T) {
	// 分解形式 "e"+COMBINING ACUTE 由 NFKC 合成为预组合 é。
	doc := mustView(t, KindNFKC, "cafe\u0301")
	line := doc.Lines[0]
	if line.Text != "café" {
		t.Fatalf("NFKC 视图应为 %q，实际 %q", "café", line.Text)
	}
	assertCols(t, line, []Column{
		{Line: 1, Col: 1}, {Line: 1, Col: 2}, {Line: 1, Col: 3},
		{Line: 1, Col: 4, Approx: true},
	})
}

func TestNFKCCompatibilitySymbols(t *testing.T) {
	// 方形符号扩展为多 rune；带圈数字转为 ASCII，仍保持精确列。
	doc := mustView(t, KindNFKC, "㍿①")
	line := doc.Lines[0]
	if line.Text != "株式会社1" {
		t.Fatalf("NFKC 视图应为 %q，实际 %q", "株式会社1", line.Text)
	}
	assertCols(t, line, []Column{
		{Line: 1, Col: 1, Approx: true},
		{Line: 1, Col: 1, Approx: true},
		{Line: 1, Col: 1, Approx: true},
		{Line: 1, Col: 1, Approx: true},
		{Line: 1, Col: 2},
	})
}

func TestViewUnknownKind(t *testing.T) {
	if _, ok := View("x", Kind("unknown")); ok {
		t.Fatal("未知视图应返回 ok=false")
	}
	if got := len(Views("x")); got != 4 {
		t.Fatalf("Views 应返回 4 种视图，实际 %d", got)
	}
}
