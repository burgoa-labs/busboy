package storage

import (
	"encoding/xml"
	"errors"
	"strconv"
	"strings"
)

// ParsePlist decodes an XML property list (what "diskutil -plist" prints)
// into maps, slices, strings, int64, float64 and bools.
func ParsePlist(s string) (any, error) {
	d := xml.NewDecoder(strings.NewReader(s))
	d.Strict = false
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local != "plist" {
			return plistValue(d, se)
		}
	}
}

func plistValue(d *xml.Decoder, se xml.StartElement) (any, error) {
	switch se.Name.Local {
	case "dict":
		m := map[string]any{}
		key := ""
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "key" {
					var k string
					if err := d.DecodeElement(&k, &t); err != nil {
						return nil, err
					}
					key = k
					continue
				}
				v, err := plistValue(d, t)
				if err != nil {
					return nil, err
				}
				m[key] = v
			case xml.EndElement:
				return m, nil
			}
		}
	case "array":
		var a []any
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				v, err := plistValue(d, t)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			case xml.EndElement:
				return a, nil
			}
		}
	case "true", "false":
		_ = d.Skip()
		return se.Name.Local == "true", nil
	default:
		var txt string
		if err := d.DecodeElement(&txt, &se); err != nil {
			return nil, err
		}
		switch se.Name.Local {
		case "integer":
			n, err := strconv.ParseInt(strings.TrimSpace(txt), 10, 64)
			return n, err
		case "real":
			f, err := strconv.ParseFloat(strings.TrimSpace(txt), 64)
			return f, err
		case "string", "date", "data":
			return txt, nil
		}
		return nil, errors.New("plist: unknown element " + se.Name.Local)
	}
}
