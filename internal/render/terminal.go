// Package render transforma um audit.Result em saída: relatório ANSI no terminal ou badge SVG.
package render

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
)

// Códigos ANSI escritos à mão — zero dependências.
const (
	reset  = "\x1b[0m"
	bold   = "\x1b[1m"
	red    = "\x1b[31m"
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	gray   = "\x1b[90m"
)

// scoreANSI é a cor de cada faixa de score.
var scoreANSI = map[string]string{
	audit.ColorGreen:  green,
	audit.ColorYellow: yellow,
	audit.ColorRed:    red,
}

// IsTerminal informa se f é um terminal (dispositivo de caracteres), não um pipe ou arquivo.
func IsTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// Terminal escreve relatórios em w. Com color=false nenhuma sequência ANSI é emitida
// (o chamador decide olhando NO_COLOR e se a saída é terminal).
type Terminal struct {
	w     io.Writer
	color bool
}

// NewTerminal cria o relator.
func NewTerminal(w io.Writer, color bool) *Terminal {
	return &Terminal{w: w, color: color}
}

// Report imprime o diagnóstico: score, cada critério, maiores ganhos e avisos.
func (t *Terminal) Report(res audit.Result) error {
	ew := &errWriter{w: t.w}
	p := t.paint

	// Tudo que vem do repositório passa por Clean(); os códigos ANSI são só os nossos.
	ew.printf("%s\n\n", p(bold, "repo-doctor · "+Clean(res.Repo)))
	ew.printf("Score %s  %s\n\n",
		p(bold+scoreANSI[res.Color], fmt.Sprintf("%d/100", res.Score)), bar(res.Score, 20))

	for _, c := range res.Checks {
		sym, col := "✓", green
		switch {
		case !c.Audited:
			sym, col = "?", gray
		case c.Points < c.Max:
			sym, col = "✗", yellow
		}
		ew.printf("  %s %s %s  %s\n",
			p(col, sym), pad(Clean(c.Label), 24), fmt.Sprintf("%2d/%-2d", c.Points, c.Max), Clean(c.Detail))
	}

	if len(res.Gains) > 0 {
		ew.printf("\n%s\n", p(bold, "Maiores ganhos (por impacto)"))
		for _, g := range res.Gains {
			ew.printf("  +%d  %s — %s\n", g.Points, Clean(g.Label), Clean(g.Hint))
		}
	}

	if len(res.Warnings) > 0 {
		ew.printf("\n%s\n", p(yellow, "Avisos"))
		for _, w := range res.Warnings {
			ew.printf("  ! %s\n", Clean(w))
		}
	}
	return ew.err
}

func (t *Terminal) paint(code, s string) string {
	if !t.color {
		return s
	}
	return code + s + reset
}

// errWriter guarda o primeiro erro de escrita para o Report devolver.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) printf(format string, args ...any) {
	if e.err == nil {
		_, e.err = fmt.Fprintf(e.w, format, args...)
	}
}

// pad alinha por runes (labels têm acentos; %-22s contaria bytes).
func pad(s string, width int) string {
	n := utf8.RuneCountInString(s)
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}

// bar é a barra do score: `filled` células cheias em `width`. Score fora de [0, 100] é
// limitado — Report aceita qualquer Result e não pode entrar em pânico por isso.
func bar(score, width int) string {
	filled := min(max(score, 0), 100) * width / 100
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", width-filled) + "]"
}

// Clean neutraliza texto que vem de uma fonte não confiável (o repositório auditado) antes de
// ir ao terminal: runa de controle (ESC, CR, LF, BEL…) e separador de linha Unicode viram
// espaço; caractere de formato (bidi, largura zero) some. Um repo malicioso não pode desenhar
// no terminal de quem audita nem forjar uma linha do relatório.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.Is(unicode.Zl, r), unicode.Is(unicode.Zp, r):
			return ' '
		case unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
}
