package normalize

import (
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// minDecodeTokenLen 限制候选编码串的最小长度，降低普通单词误报。
	minDecodeTokenLen = 16
	// maxCandidatesPerLine 限制单行解码候选数量，约束处理成本。
	maxCandidatesPerLine = 4
)

// DecodedCandidate 是深度 1 解码得到的候选文本。
type DecodedCandidate struct {
	Line     int
	Column   int    // 编码 token 在原文行内的起始 rune 列号（1 起始）
	Encoding string // "base64" 或 "hex"
	Token    string
	Text     string
	// Cols 与解码文本 rune 一一对应；解码文本没有逐字符对应关系，全部为近似映射。
	Cols []Column
}

// encodedTokenRe 匹配可能的 base64（含 URL-safe）片段。
var encodedTokenRe = regexp.MustCompile(`[A-Za-z0-9+/_-]{16,}={0,2}`)

// hexTokenRe 匹配纯十六进制串。
var hexTokenRe = regexp.MustCompile(`^[0-9A-Fa-f]+$`)

var base64Encodings = []*base64.Encoding{
	base64.StdEncoding, base64.RawStdEncoding,
	base64.URLEncoding, base64.RawURLEncoding,
}

// DecodeCandidates 扫描 base64/hex 编码片段并尝试深度 1 解码。
// 只返回成功解码且可打印的 UTF-8 文本，不递归解码。
func DecodeCandidates(content string) []DecodedCandidate {
	var out []DecodedCandidate
	for i, line := range strings.Split(content, "\n") {
		lineNo := i + 1
		perLine := 0
		for _, loc := range encodedTokenRe.FindAllStringIndex(line, -1) {
			if perLine >= maxCandidatesPerLine {
				break
			}
			token := line[loc[0]:loc[1]]
			text, encoding, ok := DecodeToken(token)
			if !ok {
				continue
			}
			col := utf8.RuneCountInString(line[:loc[0]]) + 1
			out = append(out, DecodedCandidate{
				Line:     lineNo,
				Column:   col,
				Encoding: encoding,
				Token:    token,
				Text:     text,
				Cols:     approximateCols(lineNo, col, utf8.RuneCountInString(text)),
			})
			perLine++
		}
	}
	return out
}

// DecodeToken 对单个 token 尝试解码：纯十六进制且长度为偶数时优先按 hex，
// 否则依次尝试 base64 变体。ok 表示是否得到可打印的 UTF-8 文本。
func DecodeToken(token string) (text, encoding string, ok bool) {
	if len(token) >= minDecodeTokenLen && len(token)%2 == 0 && hexTokenRe.MatchString(token) {
		if b, err := hex.DecodeString(token); err == nil {
			if s, valid := printableText(b); valid {
				return s, "hex", true
			}
		}
	}
	for _, enc := range base64Encodings {
		if b, err := enc.DecodeString(token); err == nil {
			if s, valid := printableText(b); valid {
				return s, "base64", true
			}
		}
	}
	return "", "", false
}

// printableText 要求解码结果是合法 UTF-8，且可打印字符占比不低于 90%。
func printableText(b []byte) (string, bool) {
	if !utf8.Valid(b) {
		return "", false
	}
	s := string(b)
	total, printable := 0, 0
	for _, r := range s {
		total++
		if r == '\n' || r == '\r' || r == '\t' || unicode.IsPrint(r) {
			printable++
		}
	}
	if total < 4 || printable*10 < total*9 {
		return "", false
	}
	return s, true
}

func approximateCols(lineNo, col, n int) []Column {
	cols := make([]Column, n)
	for i := range cols {
		cols[i] = Column{Line: lineNo, Col: col, Approx: true}
	}
	return cols
}
