package normalize

import (
	"strings"
	"unicode"
)

// Class 是不可见字符的风险类别。
type Class string

const (
	// ClassBidi 是双向控制字符（嵌入/覆盖/隔离及方向标记）。
	ClassBidi Class = "bidi_control"
	// ClassTag 是 Unicode Tag 区字符（可承载隐藏的 ASCII 载荷）。
	ClassTag Class = "unicode_tag"
	// ClassZeroWidth 是零宽/BOM/软连字符等普通不可见格式字符。
	ClassZeroWidth Class = "zero_width"
	// ClassOtherFormat 是未单独命名的其他 Unicode Cf 格式字符。
	ClassOtherFormat Class = "other_format"
)

// 风险级别：双向控制与 Tag 区可用于隐藏指令，判为 high；其余不可见格式字符判为 medium。
const (
	RiskHigh   = "high"
	RiskMedium = "medium"
)

// Invisible 描述一个不可见字符的位置和风险。
type Invisible struct {
	Line      int
	Column    int // 行内 rune 列号（1 起始）
	CodePoint rune
	Name      string
	Class     Class
	Risk      string
}

type invisibleInfo struct {
	name  string
	class Class
	risk  string
}

var invisibleByName = map[rune]invisibleInfo{
	// 双向控制与方向标记（高风险）
	0x061C: {name: "ARABIC LETTER MARK", class: ClassBidi, risk: RiskHigh},
	0x200E: {name: "LEFT-TO-RIGHT MARK", class: ClassBidi, risk: RiskHigh},
	0x200F: {name: "RIGHT-TO-LEFT MARK", class: ClassBidi, risk: RiskHigh},
	0x202A: {name: "LEFT-TO-RIGHT EMBEDDING", class: ClassBidi, risk: RiskHigh},
	0x202B: {name: "RIGHT-TO-LEFT EMBEDDING", class: ClassBidi, risk: RiskHigh},
	0x202C: {name: "POP DIRECTIONAL FORMATTING", class: ClassBidi, risk: RiskHigh},
	0x202D: {name: "LEFT-TO-RIGHT OVERRIDE", class: ClassBidi, risk: RiskHigh},
	0x202E: {name: "RIGHT-TO-LEFT OVERRIDE", class: ClassBidi, risk: RiskHigh},
	0x2066: {name: "LEFT-TO-RIGHT ISOLATE", class: ClassBidi, risk: RiskHigh},
	0x2067: {name: "RIGHT-TO-LEFT ISOLATE", class: ClassBidi, risk: RiskHigh},
	0x2068: {name: "FIRST STRONG ISOLATE", class: ClassBidi, risk: RiskHigh},
	0x2069: {name: "POP DIRECTIONAL ISOLATE", class: ClassBidi, risk: RiskHigh},
	// 零宽与不可见格式字符（中风险）
	0x200B: {name: "ZERO WIDTH SPACE", class: ClassZeroWidth, risk: RiskMedium},
	0x200C: {name: "ZERO WIDTH NON-JOINER", class: ClassZeroWidth, risk: RiskMedium},
	0x200D: {name: "ZERO WIDTH JOINER", class: ClassZeroWidth, risk: RiskMedium},
	0x2060: {name: "WORD JOINER", class: ClassZeroWidth, risk: RiskMedium},
	0xFEFF: {name: "ZERO WIDTH NO-BREAK SPACE", class: ClassZeroWidth, risk: RiskMedium},
	0x00AD: {name: "SOFT HYPHEN", class: ClassZeroWidth, risk: RiskMedium},
	0x180E: {name: "MONGOLIAN VOWEL SEPARATOR", class: ClassZeroWidth, risk: RiskMedium},
	0x034F: {name: "COMBINING GRAPHEME JOINER", class: ClassZeroWidth, risk: RiskMedium},
}

// classifyInvisible 判断 rune 是否为不可见格式字符并给出类别和风险。
func classifyInvisible(r rune) (invisibleInfo, bool) {
	if info, ok := invisibleByName[r]; ok {
		return info, true
	}
	// Tag 区整体按高风险处理：U+E0000–U+E007F，含未分配的 Tag 码位。
	if r >= 0xE0000 && r <= 0xE007F {
		return invisibleInfo{name: tagName(r), class: ClassTag, risk: RiskHigh}, true
	}
	if unicode.Is(unicode.Cf, r) {
		return invisibleInfo{name: "FORMAT CHARACTER", class: ClassOtherFormat, risk: RiskMedium}, true
	}
	return invisibleInfo{}, false
}

// tagName 生成 Tag 区字符的 Unicode 名称（镜像可打印 ASCII 名称）。
func tagName(r rune) string {
	switch {
	case r == 0xE0001:
		return "LANGUAGE TAG"
	case r == 0xE0020:
		return "TAG SPACE"
	case r == 0xE007F:
		return "CANCEL TAG"
	case r > 0xE0020 && r < 0xE007F:
		return "TAG " + asciiName(rune(r-0xE0000))
	}
	return "TAG CHARACTER"
}

var digitNames = [...]string{"ZERO", "ONE", "TWO", "THREE", "FOUR", "FIVE", "SIX", "SEVEN", "EIGHT", "NINE"}

var asciiPunctNames = map[rune]string{
	' ':  "SPACE",
	'!':  "EXCLAMATION MARK",
	'"':  "QUOTATION MARK",
	'#':  "NUMBER SIGN",
	'$':  "DOLLAR SIGN",
	'%':  "PERCENT SIGN",
	'&':  "AMPERSAND",
	'\'': "APOSTROPHE",
	'(':  "LEFT PARENTHESIS",
	')':  "RIGHT PARENTHESIS",
	'*':  "ASTERISK",
	'+':  "PLUS SIGN",
	',':  "COMMA",
	'-':  "HYPHEN-MINUS",
	'.':  "FULL STOP",
	'/':  "SOLIDUS",
	':':  "COLON",
	';':  "SEMICOLON",
	'<':  "LESS-THAN SIGN",
	'=':  "EQUALS SIGN",
	'>':  "GREATER-THAN SIGN",
	'?':  "QUESTION MARK",
	'@':  "COMMERCIAL AT",
	'[':  "LEFT SQUARE BRACKET",
	'\\': "REVERSE SOLIDUS",
	']':  "RIGHT SQUARE BRACKET",
	'^':  "CIRCUMFLEX ACCENT",
	'_':  "LOW LINE",
	'`':  "GRAVE ACCENT",
	'{':  "LEFT CURLY BRACKET",
	'|':  "VERTICAL LINE",
	'}':  "RIGHT CURLY BRACKET",
	'~':  "TILDE",
}

// asciiName 返回可打印 ASCII 的 Unicode 名称。
func asciiName(r rune) string {
	switch {
	case r >= 'A' && r <= 'Z':
		return "LATIN CAPITAL LETTER " + string(r)
	case r >= 'a' && r <= 'z':
		return "LATIN SMALL LETTER " + string(r)
	case r >= '0' && r <= '9':
		return "DIGIT " + digitNames[r-'0']
	}
	if n, ok := asciiPunctNames[r]; ok {
		return n
	}
	return "CHARACTER"
}

// Invisibles 按行扫描不可见字符，返回码点、名称和行内列号。
func Invisibles(content string) []Invisible {
	var out []Invisible
	for i, line := range strings.Split(content, "\n") {
		col := 0
		for _, r := range line {
			col++
			info, ok := classifyInvisible(r)
			if !ok {
				continue
			}
			out = append(out, Invisible{
				Line:      i + 1,
				Column:    col,
				CodePoint: r,
				Name:      info.name,
				Class:     info.class,
				Risk:      info.risk,
			})
		}
	}
	return out
}
