package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// WalkStrings visits every JSON string leaf with its path and raw byte span.
func WalkStrings(body []byte, fn func(path string, start, end int, value string) error) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	return walkValue(dec, body, "$", fn)
}

func walkValue(dec *json.Decoder, body []byte, path string, fn func(string, int, int, string) error) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return err
				}
				key, _ := keyTok.(string)
				if err := walkValue(dec, body, path+"."+key, fn); err != nil {
					return err
				}
			}
			_, err := dec.Token()
			return err
		case '[':
			i := 0
			for dec.More() {
				if err := walkValue(dec, body, fmt.Sprintf("%s[%d]", path, i), fn); err != nil {
					return err
				}
				i++
			}
			_, err := dec.Token()
			return err
		}
	case string:
		end := int(dec.InputOffset())
		start := stringStart(body, end)
		if start < 0 {
			return fmt.Errorf("无法定位字符串区间: %s", path)
		}
		return fn(path, start, end, t)
	}
	return nil
}

// stringStart finds the opening quote of the JSON string ending at end.
func stringStart(body []byte, end int) int {
	if end <= 0 || end > len(body) || body[end-1] != '"' {
		return -1
	}
	for i := end - 2; i >= 0; i-- {
		if body[i] != '"' {
			continue
		}
		backslashes := 0
		for j := i - 1; j >= 0 && body[j] == '\\'; j-- {
			backslashes++
		}
		if backslashes%2 == 0 {
			return i
		}
	}
	return -1
}
