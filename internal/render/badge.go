package render

import (
	"bytes"
	"fmt"
	"html"
	"math"
	"strings"
	"text/template"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
)

// badgeColors segue a paleta flat do shields.io.
var badgeColors = map[string]string{
	audit.ColorGreen:  "#4c1",    // brightgreen
	audit.ColorYellow: "#dfb317", // yellow
	audit.ColorRed:    "#e05d44", // red
}

// badgeTmpl é o SVG estilo shields: duas faixas, gradiente sutil e sombra no texto.
var badgeTmpl = template.Must(template.New("badge").Parse(`<svg xmlns="http://www.w3.org/2000/svg" width="{{.Width}}" height="20" role="img" aria-label="{{.Label}}: {{.Message}}">
  <title>{{.Label}}: {{.Message}}</title>
  <linearGradient id="s" x2="0" y2="100%"><stop offset="0" stop-color="#bbb" stop-opacity=".1"/><stop offset="1" stop-opacity=".1"/></linearGradient>
  <clipPath id="r"><rect width="{{.Width}}" height="20" rx="3" fill="#fff"/></clipPath>
  <g clip-path="url(#r)">
    <rect width="{{.LabelWidth}}" height="20" fill="#555"/>
    <rect x="{{.LabelWidth}}" width="{{.MessageWidth}}" height="20" fill="{{.Color}}"/>
    <rect width="{{.Width}}" height="20" fill="url(#s)"/>
  </g>
  <g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" font-size="11">
    <text x="{{.LabelX}}" y="15" fill="#010101" fill-opacity=".3">{{.Label}}</text>
    <text x="{{.LabelX}}" y="14">{{.Label}}</text>
    <text x="{{.MessageX}}" y="15" fill="#010101" fill-opacity=".3">{{.Message}}</text>
    <text x="{{.MessageX}}" y="14">{{.Message}}</text>
  </g>
</svg>
`))

type badgeData struct {
	Label, Message, Color           string
	Width, LabelWidth, MessageWidth int
	LabelX, MessageX                float64
}

// Badge gera o SVG do score, pronto para colar em README. O desenho é um template
// local — não depende do shields.io nem de nenhum serviço.
func Badge(label string, score int) (string, error) {
	score = min(max(score, 0), 100)
	message := fmt.Sprintf("%d/100", score)
	lw, mw := textWidth(label), textWidth(message)
	d := badgeData{
		Label:        html.EscapeString(label),
		Message:      message,
		Color:        badgeColors[audit.Color(score)],
		Width:        lw + mw,
		LabelWidth:   lw,
		MessageWidth: mw,
		LabelX:       float64(lw) / 2,
		MessageX:     float64(lw) + float64(mw)/2,
	}
	var buf bytes.Buffer
	if err := badgeTmpl.Execute(&buf, d); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// textWidth estima a largura de um texto em Verdana 11px (a fonte do shields), com
// 6 px de respiro de cada lado. É estimativa: serve para o texto caber centrado.
func textWidth(s string) int {
	w := 0.0
	for _, r := range s {
		switch {
		case r == ' ':
			w += 3.5
		case r >= 'A' && r <= 'Z':
			w += 7.6
		case r >= '0' && r <= '9':
			w += 7.0
		case strings.ContainsRune("-./:", r):
			w += 4.2
		default:
			w += 6.4
		}
	}
	return int(math.Ceil(w)) + 12
}
