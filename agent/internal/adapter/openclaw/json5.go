package openclaw

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// parseJSON5 解析 OpenClaw 常见的 JSON5 配置形态：注释、尾随逗号、单引号
// 字符串与不带引号的对象键。它只用于只读取值，不保留字节布局；真正无法解析
// 的配置仍由调用方回退到只读 `openclaw config get`。
func parseJSON5(data []byte) (any, error) {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	p := &json5Parser{data: data}
	if err := p.skipSpace(); err != nil {
		return nil, err
	}
	value, err := p.parseValue()
	if err != nil {
		return nil, err
	}
	if err := p.skipSpace(); err != nil {
		return nil, err
	}
	if p.pos != len(p.data) {
		return nil, fmt.Errorf("JSON5 第 %d 字节后存在多余内容", p.pos)
	}
	return value, nil
}

type json5Parser struct {
	data []byte
	pos  int
}

func (p *json5Parser) skipSpace() error {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\r', '\n', '\v', '\f':
			p.pos++
		case '/':
			if p.pos+1 >= len(p.data) {
				return nil
			}
			switch p.data[p.pos+1] {
			case '/':
				p.pos += 2
				for p.pos < len(p.data) && p.data[p.pos] != '\n' && p.data[p.pos] != '\r' {
					p.pos++
				}
			case '*':
				p.pos += 2
				for p.pos+1 < len(p.data) && !(p.data[p.pos] == '*' && p.data[p.pos+1] == '/') {
					p.pos++
				}
				if p.pos+1 >= len(p.data) {
					return errors.New("JSON5 多行注释未闭合")
				}
				p.pos += 2
			default:
				return nil
			}
		default:
			return nil
		}
	}
	return nil
}

func (p *json5Parser) parseValue() (any, error) {
	if err := p.skipSpace(); err != nil {
		return nil, err
	}
	if p.pos >= len(p.data) {
		return nil, errors.New("JSON5 意外结束")
	}
	switch p.data[p.pos] {
	case '{':
		return p.parseObject()
	case '[':
		return p.parseArray()
	case '"', '\'':
		return p.parseString()
	default:
		return p.parseLiteral()
	}
}

func (p *json5Parser) parseObject() (any, error) {
	p.pos++ // {
	out := map[string]any{}
	for {
		if err := p.skipSpace(); err != nil {
			return nil, err
		}
		if p.pos >= len(p.data) {
			return nil, errors.New("JSON5 对象未闭合")
		}
		if p.data[p.pos] == '}' {
			p.pos++
			return out, nil
		}
		key, err := p.parseKey()
		if err != nil {
			return nil, err
		}
		if err := p.skipSpace(); err != nil {
			return nil, err
		}
		if p.pos >= len(p.data) || p.data[p.pos] != ':' {
			return nil, fmt.Errorf("JSON5 第 %d 字节缺少冒号", p.pos)
		}
		p.pos++
		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		out[key] = value
		if err := p.skipSpace(); err != nil {
			return nil, err
		}
		if p.pos >= len(p.data) {
			return nil, errors.New("JSON5 对象未闭合")
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case '}':
			p.pos++
			return out, nil
		default:
			return nil, fmt.Errorf("JSON5 第 %d 字节缺少逗号或右花括号", p.pos)
		}
	}
}

func (p *json5Parser) parseKey() (string, error) {
	if p.data[p.pos] == '"' || p.data[p.pos] == '\'' {
		return p.parseString()
	}
	start := p.pos
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\v' || c == '\f' ||
			c == ':' || c == ',' || c == '{' || c == '}' || c == '[' || c == ']' || c == '/' {
			break
		}
		p.pos++
	}
	if p.pos == start {
		return "", fmt.Errorf("JSON5 第 %d 字节缺少对象键", p.pos)
	}
	return string(p.data[start:p.pos]), nil
}

func (p *json5Parser) parseArray() (any, error) {
	p.pos++ // [
	out := []any{}
	for {
		if err := p.skipSpace(); err != nil {
			return nil, err
		}
		if p.pos >= len(p.data) {
			return nil, errors.New("JSON5 数组未闭合")
		}
		if p.data[p.pos] == ']' {
			p.pos++
			return out, nil
		}
		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		out = append(out, value)
		if err := p.skipSpace(); err != nil {
			return nil, err
		}
		if p.pos >= len(p.data) {
			return nil, errors.New("JSON5 数组未闭合")
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return out, nil
		default:
			return nil, fmt.Errorf("JSON5 第 %d 字节缺少逗号或右方括号", p.pos)
		}
	}
}

func (p *json5Parser) parseString() (string, error) {
	quote := p.data[p.pos]
	p.pos++
	var b strings.Builder
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		p.pos++
		switch c {
		case quote:
			return b.String(), nil
		case '\\':
			if p.pos >= len(p.data) {
				return "", errors.New("JSON5 字符串转义未结束")
			}
			escaped := p.data[p.pos]
			p.pos++
			switch escaped {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'v':
				b.WriteByte('\v')
			case '0':
				b.WriteByte(0)
			case '\n':
				// JSON5 行继续符。
			case '\r':
				if p.pos < len(p.data) && p.data[p.pos] == '\n' {
					p.pos++
				}
			case 'x':
				r, err := p.readHexRune(2)
				if err != nil {
					return "", err
				}
				b.WriteRune(r)
			case 'u':
				r, err := p.readHexRune(4)
				if err != nil {
					return "", err
				}
				if utf16.IsSurrogate(r) && strings.HasPrefix(string(p.data[p.pos:]), `\u`) {
					save := p.pos
					p.pos += 2
					low, lowErr := p.readHexRune(4)
					if lowErr == nil {
						r = utf16.DecodeRune(r, low)
					} else {
						p.pos = save
					}
				}
				b.WriteRune(r)
			default:
				if utf8.RuneStart(escaped) {
					p.pos--
					r, size := utf8.DecodeRune(p.data[p.pos:])
					if r == utf8.RuneError && size == 1 {
						return "", errors.New("JSON5 字符串包含非法 UTF-8")
					}
					p.pos += size
					b.WriteRune(r)
				} else {
					b.WriteByte(escaped)
				}
			}
		case '\n', '\r':
			return "", errors.New("JSON5 字符串包含未转义换行")
		default:
			b.WriteByte(c)
		}
	}
	return "", errors.New("JSON5 字符串未闭合")
}

func (p *json5Parser) readHexRune(digits int) (rune, error) {
	if p.pos+digits > len(p.data) {
		return 0, errors.New("JSON5 Unicode 转义不完整")
	}
	value, err := strconv.ParseUint(string(p.data[p.pos:p.pos+digits]), 16, 32)
	if err != nil {
		return 0, fmt.Errorf("JSON5 第 %d 字节有非法十六进制转义", p.pos)
	}
	p.pos += digits
	return rune(value), nil
}

func (p *json5Parser) parseLiteral() (any, error) {
	start := p.pos
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\v' || c == '\f' ||
			c == ',' || c == '}' || c == ']' || c == '/' || c == ':' || c == '{' || c == '[' {
			break
		}
		p.pos++
	}
	token := string(p.data[start:p.pos])
	switch token {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null":
		return nil, nil
	case "Infinity", "+Infinity":
		return math.Inf(1), nil
	case "-Infinity":
		return math.Inf(-1), nil
	case "NaN", "+NaN", "-NaN":
		return math.NaN(), nil
	}
	if len(token) > 2 && (strings.HasPrefix(token, "0x") || strings.HasPrefix(token, "0X") ||
		strings.HasPrefix(token, "+0x") || strings.HasPrefix(token, "-0x")) {
		sign := 1.0
		digits := token[2:]
		if token[0] == '+' {
			digits = token[3:]
		} else if token[0] == '-' {
			sign, digits = -1.0, token[3:]
		}
		value, err := strconv.ParseUint(digits, 16, 64)
		if err != nil {
			return nil, fmt.Errorf("JSON5 无效数字 %q", token)
		}
		return sign * float64(value), nil
	}
	num := token
	if strings.HasPrefix(num, "+") {
		num = num[1:]
	}
	if strings.HasPrefix(num, ".") {
		num = "0" + num
	}
	if strings.HasSuffix(num, ".") {
		num += "0"
	}
	if num == "" {
		return nil, fmt.Errorf("JSON5 第 %d 字节缺少数值", start)
	}
	value, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return nil, fmt.Errorf("JSON5 无法解析值 %q", token)
	}
	return value, nil
}
