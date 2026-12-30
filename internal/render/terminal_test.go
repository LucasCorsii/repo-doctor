package render

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
)

func sampleResult() audit.Result {
	return audit.Result{
		Repo:  "lucas/proj",
		Score: 65,
		Color: audit.ColorYellow,
		Checks: []audit.Check{
			{ID: "ci", Group: "CI", Label: "CI", Points: 10, Max: 10, Detail: "1 workflow: ci.yml", Audited: true},
			{ID: "topics", Group: "Descrição + topics", Label: "Topics", Points: 0, Max: 5, Detail: "0 topics (mínimo 3)", Hint: "Adicione topics", Audited: true},
			{ID: "readme", Group: "README", Label: "README", Points: 0, Max: 15, Detail: "não foi possível ler o README", Audited: false},
		},
		Gains:    []audit.Gain{{Points: 5, Label: "Topics", Hint: "Adicione topics"}},
		Warnings: []string{"README não lido (rate limit) — os critérios dependentes não foram auditados e pontuam 0"},
	}
}

func report(t *testing.T, res audit.Result, color bool) string {
	t.Helper()
	var buf bytes.Buffer
	if err := NewTerminal(&buf, color).Report(res); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestReportPlainListsFindingsWithoutANSI(t *testing.T) {
	out := report(t, sampleResult(), false)
	if strings.Contains(out, "\x1b") {
		t.Error("sem cor não deveria emitir ANSI")
	}
	for _, want := range []string{
		"repo-doctor · lucas/proj", "65/100", "[█████████████░░░░░░░]",
		"✓ CI", "10/10", "1 workflow: ci.yml",
		"✗ Topics", "0/5 ", "0 topics (mínimo 3)",
		"? README", "não foi possível ler o README",
		"Maiores ganhos (por impacto)", "+5  Topics — Adicione topics",
		"Avisos", "! README não lido",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("faltou %q no relatório:\n%s", want, out)
		}
	}
}

func TestReportColorFollowsScore(t *testing.T) {
	tests := []struct {
		score int
		color string
		ansi  string
	}{
		{100, audit.ColorGreen, green},
		{80, audit.ColorGreen, green},
		{79, audit.ColorYellow, yellow},
		{49, audit.ColorRed, red},
	}
	for _, tt := range tests {
		res := sampleResult()
		res.Score, res.Color, res.Checks, res.Gains, res.Warnings = tt.score, tt.color, nil, nil, nil
		out := report(t, res, true)
		want := bold + tt.ansi + fmt.Sprintf("%d/100", tt.score) + reset
		if !strings.Contains(out, want) {
			t.Errorf("score %d: queria %q em:\n%s", tt.score, want, out)
		}
		if !strings.Contains(out, bold+"repo-doctor · lucas/proj"+reset) {
			t.Errorf("score %d: título deveria estar em negrito", tt.score)
		}
	}
}

func TestReportSymbolsAreColored(t *testing.T) {
	out := report(t, sampleResult(), true)
	for _, want := range []string{green + "✓" + reset, yellow + "✗" + reset, gray + "?" + reset} {
		if !strings.Contains(out, want) {
			t.Errorf("faltou símbolo colorido %q", want)
		}
	}
}

func TestReportEmptySectionsAreOmitted(t *testing.T) {
	res := sampleResult()
	res.Gains, res.Warnings = nil, nil
	out := report(t, res, false)
	if strings.Contains(out, "Maiores ganhos") || strings.Contains(out, "Avisos") {
		t.Error("sem ganhos nem avisos, as seções não deveriam aparecer")
	}
}

func TestPadAlignsByRunes(t *testing.T) {
	got := pad("Última mensagem", 16) // "Ú" tem 2 bytes
	if utf8.RuneCountInString(got) != 16 || len(got) != 17 {
		t.Errorf("pad = %q (%d runes, %d bytes), queria 16 runes", got, utf8.RuneCountInString(got), len(got))
	}
	if pad("já é largo demais", 4) != "já é largo demais" {
		t.Error("pad não deveria cortar")
	}
}

func TestIsTerminalOnRegularFile(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if IsTerminal(f) {
		t.Error("arquivo comum não é terminal")
	}
}

func TestReportSurfacesWriteErrors(t *testing.T) {
	err := NewTerminal(failWriter{}, false).Report(sampleResult())
	if err == nil || err != io.ErrClosedPipe {
		t.Errorf("erro de escrita deveria subir, veio %v", err)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// Dado do repositório nunca chega cru ao terminal: sem ANSI, sem quebra de linha forjada,
// sem caractere de formato (bidi, largura zero).
func TestCleanNeutralizesUntrustedText(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"texto normal intacto", "CLI de exemplo", "CLI de exemplo"},
		{"ESC vira espaço (o resto é texto inofensivo)", "verde\x1b[32m", "verde [32m"},
		{"OSC de título + BEL", "https://x.dev/\x1b]0;título\x07", "https://x.dev/ ]0;título "},
		{"quebra de linha forjada", "linha 1\r\n  ✓ README existe 5/5", "linha 1    ✓ README existe 5/5"},
		{"separador de linha Unicode (U+2028/U+2029)", "a\u2028b\u2029c", "a b c"},
		{"DEL e C1", "a\x7fb\u009bc", "a b c"},
		{"bidi RLO some", "a\u202eb", "ab"},
		{"largura zero some", "a\u200bb\u2060c", "abc"},
		{"tab vira espaço", "a\tb", "a b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Clean(tt.in); got != tt.want {
				t.Errorf("Clean = %q, queria %q", got, tt.want)
			}
		})
	}
}

func TestReportNeverEmitsControlRunes(t *testing.T) {
	res := sampleResult()
	res.Repo = "o/\x1b[2Jr"
	res.Checks[0].Detail = "1 workflow: ci\x1b[2J.yml"
	res.Warnings = []string{"README não lido\r\nlinha forjada"}
	out := report(t, res, false)
	if i := strings.IndexFunc(out, func(r rune) bool { return r < 0x20 && r != '\n' }); i >= 0 {
		t.Errorf("runa de controle no relatório perto de %q", out[max(0, i-30):min(len(out), i+30)])
	}
	colored := report(t, res, true)
	// Com cor, os únicos ESC são os do próprio relatório (sempre seguidos de '[' ou ']').
	for _, part := range strings.Split(colored, "\x1b")[1:] {
		if !strings.HasPrefix(part, "[") {
			t.Errorf("ESC fora de uma sequência do relatório: %q", "\x1b"+part[:min(len(part), 10)])
		}
	}
}

func TestBarClampsScore(t *testing.T) {
	tests := []struct{ score, filled int }{{-1, 0}, {0, 0}, {50, 10}, {100, 20}, {101, 20}, {150, 20}}
	for _, tt := range tests {
		got := bar(tt.score, 20)
		if n := strings.Count(got, "█"); n != tt.filled || len([]rune(got)) != 22 {
			t.Errorf("bar(%d) = %q, queria %d células cheias em 20", tt.score, got, tt.filled)
		}
	}
}
