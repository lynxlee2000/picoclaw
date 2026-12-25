package fileutil

import "testing"

func TestValidateStaticSVG(t *testing.T) {
	valid := []struct {
		name string
		svg  string
	}{
		{
			name: "standard_xmlns",
			svg:  `<?xml version="1.0" encoding="UTF-8"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><defs><linearGradient id="g"><stop offset="0%" stop-color="#fff"/></linearGradient></defs><path fill="url(#g)" d="M0 0h24v24H0z"/></svg>`,
		},
		{
			name: "xlink_local_fragment",
			svg:  `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><defs><circle id="c" r="5"/></defs><use xlink:href="#c"/></svg>`,
		},
		{
			name: "inline_style_local_url",
			svg:  `<svg xmlns="http://www.w3.org/2000/svg"><style>.a { fill: url(#g); }</style><path class="a" d="M0 0h10v10z"/></svg>`,
		},
	}
	for _, tc := range valid {
		if err := ValidateStaticSVG([]byte(tc.svg)); err != nil {
			t.Errorf("%s: expected valid, got error: %v", tc.name, err)
		}
	}

	invalid := []struct {
		name string
		svg  string
	}{
		{"script", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`},
		{"event_with_space", `<svg xmlns="http://www.w3.org/2000/svg" onload = "alert(1)"></svg>`},
		{"onmouseover", `<svg xmlns="http://www.w3.org/2000/svg"><rect onmouseover="alert(1)"/></svg>`},
		{"foreignObject", `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><div>hi</div></foreignObject></svg>`},
		{"animate", `<svg xmlns="http://www.w3.org/2000/svg"><animate attributeName="href" to="javascript:alert(1)"/></svg>`},
		{"external_href", `<svg xmlns="http://www.w3.org/2000/svg"><a href="https://evil.example/x"><rect/></a></svg>`},
		{"protocol_relative_href", `<svg xmlns="http://www.w3.org/2000/svg"><use href="//evil.example/sprite.svg#a"/></svg>`},
		{"external_css_url", `<svg xmlns="http://www.w3.org/2000/svg"><style>.a{background:url(https://evil.example/a.png)}</style></svg>`},
		{"css_import", `<svg xmlns="http://www.w3.org/2000/svg"><style>@import url("https://evil.example/a.css");</style></svg>`},
		{"doctype_entity", `<!DOCTYPE svg [<!ENTITY x "y">]><svg xmlns="http://www.w3.org/2000/svg"/>`},
		{"xml_stylesheet_pi", `<?xml-stylesheet type="text/xsl" href="evil.xsl"?><svg xmlns="http://www.w3.org/2000/svg"/>`},
		{"image_element", `<svg xmlns="http://www.w3.org/2000/svg"><image href="data:image/png;base64,AA=="/></svg>`},
		{"not_svg_root", `<html><body><svg/></body></html>`},
		{"entity_encoded_js", `<svg xmlns="http://www.w3.org/2000/svg"><a href="&#x6a;avascript:alert(1)"/></svg>`},
	}
	for _, tc := range invalid {
		if err := ValidateStaticSVG([]byte(tc.svg)); err == nil {
			t.Errorf("%s: expected error for unsafe SVG", tc.name)
		}
	}
}
