package execpaths

import (
	"bytes"
	"encoding/xml"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"io"
)

// BundleVersion reads an app bundle's version from an XML property list.
func BundleVersion(path string) string {
	data, err := fsread.ReadFileLimit(path, 256<<10)
	if err != nil {
		return ""
	}
	pairs, err := PlistStrings(data)
	if err != nil {
		return ""
	}
	return pairs["CFBundleShortVersionString"]
}

// BundleExecutable reads an app bundle's CFBundleExecutable name so callers
// do not depend on the binary name staying identical across product renames.
func BundleExecutable(path string) string {
	data, err := fsread.ReadFileLimit(path, 256<<10)
	if err != nil {
		return ""
	}
	pairs, err := PlistStrings(data)
	if err != nil {
		return ""
	}
	return pairs["CFBundleExecutable"]
}

// PlistStrings reads string fields from the top-level XML plist dictionary.
func PlistStrings(data []byte) (map[string]string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	pairs := make(map[string]string)
	currentKey := ""
	depth := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch element := token.(type) {
		case xml.StartElement:
			depth++
			// plist(1) > dict(2) > key/string(3)
			if depth != 3 {
				continue
			}
			switch element.Name.Local {
			case "key":
				var value string
				if err := decoder.DecodeElement(&value, &element); err != nil {
					return nil, err
				}
				currentKey = value
				depth--
			case "string":
				var value string
				if err := decoder.DecodeElement(&value, &element); err != nil {
					return nil, err
				}
				if currentKey != "" {
					if _, seen := pairs[currentKey]; !seen {
						pairs[currentKey] = value
					}
					currentKey = ""
				}
				depth--
			}
		case xml.EndElement:
			depth--
		}
	}
	return pairs, nil
}
