package qa

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"strings"
	"testing"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
	"github.com/LucasCorsii/repo-doctor/internal/render"
)

func report(t *testing.T, res audit.Result, color bool) string {
	t.Helper()
	var buf bytes.Buffer
	if err := render.NewTerminal(&buf, color).Report(res); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// isControl: qualquer rune de controle exceto a quebra de linha que o próprio relatório emite.
func isControl(r rune) bool { return r < 0x20 && r != '\n' }

// Baseline: o relatório sem cor mostra o repositório e o score (o que os testes de injeção atacam).
func TestReportPlainBaseline(t *testing.T) {
	out := report(t, audit.Run(perfectEvidence()), false)
	for _, want := range []string{"repo-doctor · o/r", "100/100", "[████████████████████]", "✓ README existe"} {
		if !strings.Contains(out, want) {
			t.Errorf("faltou %q no relatório:\n%s", want, out)
		}
	}
	if strings.IndexFunc(out, isControl) >= 0 {
		t.Errorf("relatório limpo carrega rune de controle:\n%q", out)
	}
}

// Promessa (README): "redirecionar para arquivo ou pipe nunca emite ANSI" — e um relatório sem cor
// não pode carregar sequências de controle vindas DO REPOSITÓRIO auditado (descrição, homepage,
// nome de workflow, link do README): um repo malicioso não pode desenhar no terminal de quem audita.
func TestReportPlainSanitizesUntrustedFields(t *testing.T) {
	const esc = "\x1b"
	renameWorkflow := func(e *audit.Evidence) {
		const p = ".github/workflows/ci\x1b[2J.yml"
		for i := range e.Tree.Entries {
			if e.Tree.Entries[i].Path == ".github/workflows/ci.yml" {
				e.Tree.Entries[i].Path = p
			}
		}
		e.Workflows[0].Path = p
	}
	forgeLine := func(e *audit.Evidence) { e.Repo.Description = "linha 1\r\n  ✓ README existe 5/5  forjado" }
	commitMsg := func(e *audit.Evidence) { e.Commits[0].Commit.Message = esc + "Corrige o parser de flags" }
	cases := []struct {
		name   string
		poison func(*audit.Evidence)
	}{
		{"descrição com ANSI", func(e *audit.Evidence) { e.Repo.Description = esc + "vermelho" }},
		{"homepage com OSC (título) e BEL", func(e *audit.Evidence) { e.Repo.Homepage = "https://x.dev/\x1b]0;título\x07" }},
		{"nome de workflow com ANSI", renameWorkflow},
		{"descrição com quebra de linha forjando uma linha do relatório", forgeLine},
		{"primeiro link do README com ANSI", func(e *audit.Evidence) { e.Readme.Content = "https://x.dev/" + esc }},
		{"mensagem de commit (escapada com %q: deve ser segura)", commitMsg},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := perfectEvidence()
			tc.poison(&ev)
			out := report(t, audit.Run(ev), false)
			if i := strings.IndexFunc(out, isControl); i >= 0 {
				t.Errorf("relatório sem cor carregou rune de controle vindo do repositório em %q", out[max(0, i-40):min(len(out), i+40)])
			}
		})
	}
}

// Fragilidade: Report aceita qualquer Result — Score fora da faixa não pode derrubar o programa.
func TestReportScoreOutOfRangeDoesNotPanic(t *testing.T) {
	for _, score := range []int{-1, 0, 100, 101, 105, 150} {
		noPanic(t, fmt.Sprintf("Score %d", score), func() {
			_ = render.NewTerminal(io.Discard, false).Report(audit.Result{Repo: "o/r", Score: score, Color: audit.Color(score)})
		})
	}
}

// Promessa (README): "O JSON nunca tem cor" — e encoding/json escapa os bytes de controle do repositório.
func TestJSONNeverCarriesControlBytes(t *testing.T) {
	ev := perfectEvidence()
	ev.Repo.Description = "\x1b[31mvermelho\r\nlinha"
	ev.Repo.Homepage = "https://x.dev/\x1b]0;x\x07"
	b, err := json.Marshal(audit.Run(ev))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(string(b), "\x1b\r") {
		t.Errorf("JSON carrega bytes de controle crus: %q", b)
	}
	var back audit.Result
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
}

// Promessa (SKILL): SVG "pronto para colar em README" — XML bem formado com qualquer rótulo; o
// template não reinterpreta o dado e nada escapa do <text>/atributo.
func TestBadgeAdversarialLabelsAreWellFormedXML(t *testing.T) {
	cases := []struct{ name, label string }{
		{"template no rótulo", "{{.}}"},
		{"campo do template", "{{.Label}}"},
		{"emoji", "🩺 repo-doctor"},
		{"HTML e aspas", `<b>&"'`},
		{"quebra de linha", "linha 1\nlinha 2"},
		{"tab", "\t"},
		{"gigante (10k runes)", strings.Repeat("W", 10000)},
	}
	for _, tc := range cases {
		svg, err := render.Badge(tc.label, 50)
		if err != nil {
			t.Errorf("%s: Badge: %v", tc.name, err)
			continue
		}
		if err := decodeAll(xml.NewDecoder(strings.NewReader(svg))); err != nil {
			t.Errorf("%s: SVG mal formado: %v\n%s", tc.name, err, svg)
			continue
		}
		if want := html.EscapeString(tc.label); !strings.Contains(svg, want) {
			t.Errorf("%s: rótulo escapado %q ausente no SVG", tc.name, want)
		}
		if !strings.Contains(svg, ">50/100<") {
			t.Errorf("%s: score ausente no SVG", tc.name)
		}
	}
}

func decodeAll(dec *xml.Decoder) error {
	for {
		if _, err := dec.Token(); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}
