package fileutil

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

var allowedSVGNamespaces = map[string]bool{
	"http://www.w3.org/2000/svg":          true,
	"https://www.w3.org/2000/svg":         true,
	"http://www.w3.org/1999/xlink":        true,
	"https://www.w3.org/1999/xlink":       true,
	"http://www.w3.org/XML/1998/namespace": true,
	"http://www.w3.org/2000/xmlns/":       true,
}

var forbiddenSVGElements = map[string]bool{
	"script":        true,
	"foreignobject": true,
	"animate":       true,
	"animatemotion": true,
	"animatetransform": true,
	"set":           true,
	"iframe":        true,
	"object":        true,
	"embed":         true,
	"audio":         true,
	"video":         true,
	"image":         true,
}

// ValidateStaticSVG parses data as XML and verifies that it is a static,
// self-contained SVG document free of active content, event handlers,
// directives, processing instructions (other than standard <?xml?>), and
// external resource references.
func ValidateStaticSVG(data []byte) error {
	if len(data) == 0 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return errors.New("invalid SVG encoding")
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	dec.Entity = map[string]string{}

	sawRoot := false
	inStyle := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return errors.New("invalid SVG XML")
		}
		switch t := tok.(type) {
		case xml.Directive:
			return errors.New("SVG directives are not allowed")
		case xml.ProcInst:
			if !strings.EqualFold(t.Target, "xml") {
				return errors.New("SVG processing instructions are not allowed")
			}
		case xml.StartElement:
			local := strings.ToLower(strings.TrimSpace(t.Name.Local))
			if !sawRoot {
				if local != "svg" {
					return errors.New("SVG root element must be <svg>")
				}
				sawRoot = true
			}
			if forbiddenSVGElements[local] {
				return errors.New("forbidden SVG element")
			}
			if local == "style" {
				inStyle = true
			}
			for _, attr := range t.Attr {
				if err := validateSVGAttr(attr); err != nil {
					return err
				}
			}
		case xml.EndElement:
			if strings.EqualFold(t.Name.Local, "style") {
				inStyle = false
			}
		case xml.CharData:
			if inStyle && containsUnsafeCSSValue(string(t)) {
				return errors.New("unsafe CSS in SVG style")
			}
		}
	}
	if !sawRoot {
		return errors.New("missing <svg> root element")
	}
	return nil
}

func validateSVGAttr(attr xml.Attr) error {
	name := strings.ToLower(strings.TrimSpace(attr.Name.Local))
	space := strings.ToLower(strings.TrimSpace(attr.Name.Space))
	val := strings.TrimSpace(attr.Value)
	lowerVal := strings.ToLower(val)

	// Allow standard W3C namespace declarations strictly on xmlns / xmlns:*.
	if name == "xmlns" || space == "xmlns" {
		if val == "" || allowedSVGNamespaces[val] {
			return nil
		}
		// Reject unexpected external namespace URIs in SVG attributes only if they carry active schemes.
		if strings.HasPrefix(lowerVal, "javascript:") || strings.HasPrefix(lowerVal, "data:") {
			return errors.New("forbidden SVG namespace")
		}
		return nil
	}

	// Reject all DOM / SMIL event handler attributes (onload, onclick, onbegin, ...).
	if strings.HasPrefix(name, "on") {
		return errors.New("SVG event handlers are not allowed")
	}

	// href / xlink:href / src / action may only reference local in-document fragments (#id).
	switch name {
	case "href", "src", "action", "formaction":
		if val != "" && !strings.HasPrefix(val, "#") {
			return errors.New("external SVG href is not allowed")
		}
		return nil
	}

	if name == "style" && containsUnsafeCSSValue(val) {
		return errors.New("unsafe CSS in SVG style attribute")
	}

	// Reject javascript:, vbscript:, data:, external http(s)://, or protocol-relative // in non-xmlns attrs.
	if containsUnsafeAttrRef(lowerVal) {
		return errors.New("unsafe SVG attribute value")
	}
	return nil
}

func containsUnsafeCSSValue(css string) bool {
	lower := strings.ToLower(css)
	if strings.Contains(lower, "@import") || strings.Contains(lower, "expression(") || strings.Contains(lower, "javascript:") {
		return true
	}
	return hasExternalCSSURL(lower)
}

func containsUnsafeAttrRef(lowerVal string) bool {
	if strings.Contains(lowerVal, "javascript:") ||
		strings.Contains(lowerVal, "vbscript:") ||
		strings.Contains(lowerVal, "data:") ||
		strings.Contains(lowerVal, "http://") ||
		strings.Contains(lowerVal, "https://") ||
		strings.Contains(lowerVal, "//") {
		return true
	}
	return hasExternalCSSURL(lowerVal)
}

// hasExternalCSSURL allows local fragment url(#grad) while rejecting any other url(...).
func hasExternalCSSURL(lower string) bool {
	rest := lower
	for {
		idx := strings.Index(rest, "url(")
		if idx < 0 {
			return false
		}
		rest = rest[idx+4:]
		arg := strings.TrimSpace(rest)
		arg = strings.TrimLeft(arg, "\"'")
		arg = strings.TrimSpace(arg)
		if !strings.HasPrefix(arg, "#") {
			return true
		}
	}
}
